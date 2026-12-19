// Command matterbridge-hub is an MCP server in front of matterbridge's HTTP
// API bridge, so AI agents can list gateways, send, edit, delete and read
// bridged messages. It serves MCP over stdio by default, or over Streamable
// HTTP at /mcp with -http.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/admin"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/hubconfig"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mcpserver"
)

const defaultBuffer = 1000

// config is read once from the environment at startup.
type config struct {
	apiURL   string
	apiToken string
	buffer   int
	// adminToken enables /config and the dashboard; empty means absent.
	adminToken string
	configPath string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "matterbridge-hub:", err)
		os.Exit(1)
	}
}

func run() error {
	httpAddr := flag.String("http", "", "serve MCP over Streamable HTTP at `addr` (path /mcp) instead of stdio")
	flag.Parse()

	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	client, err := mbapi.New(cfg.apiURL, cfg.apiToken)
	if err != nil {
		return err
	}

	// store stays nil without an admin token: the admin routes are absent.
	var store *hubconfig.Store
	if cfg.adminToken != "" {
		if store, err = hubconfig.Open(cfg.configPath); err != nil {
			return fmt.Errorf("MATTERBRIDGE_HUB_CONFIG: %w", err)
		}
	}

	// stdout carries the stdio transport, so logs go to stderr.
	logger := log.New(os.Stderr, "matterbridge-hub: ", log.LstdFlags)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	box := inbox.New(cfg.buffer)
	go box.Follow(ctx, client, logger)

	server := mcpserver.New(client, box)

	if *httpAddr == "" {
		return server.Run(ctx, &mcp.StdioTransport{})
	}

	return serveHTTP(ctx, logger, *httpAddr, newMux(cfg.adminToken, store, logger, server, client, box))
}

// newMux serves MCP at /mcp and, when an admin token is configured, the
// admin routes (/, /config, /dash/*).
func newMux(adminToken string, store *hubconfig.Store, logger *log.Logger, server *mcp.Server, client *mbapi.Client, box *inbox.Inbox) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))

	if store == nil {
		logger.Print("MATTERBRIDGE_HUB_ADMIN_TOKEN is not set: config API and dashboard are disabled")

		return mux
	}

	admin.Register(mux, adminToken, store, client, box)

	return mux
}

func serveHTTP(ctx context.Context, logger *log.Logger, addr string, handler http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	served := make(chan error, 1)

	go func() { served <- srv.ListenAndServe() }()

	logger.Printf("serving MCP at http://%s/mcp", addr)

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}

		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			return err
		}

		return nil
	}
}

func loadConfig() (config, error) {
	cfg := config{
		apiURL:   strings.TrimSpace(os.Getenv("MATTERBRIDGE_API_URL")),
		apiToken: os.Getenv("MATTERBRIDGE_API_TOKEN"),
		buffer:   defaultBuffer,

		adminToken: os.Getenv("MATTERBRIDGE_HUB_ADMIN_TOKEN"),
		configPath: os.Getenv("MATTERBRIDGE_HUB_CONFIG"),
	}

	if cfg.adminToken != "" && cfg.configPath == "" {
		return config{}, errors.New("MATTERBRIDGE_HUB_CONFIG is required when MATTERBRIDGE_HUB_ADMIN_TOKEN is set (absolute path of matterbridge.toml)")
	}

	if cfg.apiURL == "" {
		return config{}, errors.New("MATTERBRIDGE_API_URL is required (for example http://127.0.0.1:4242)")
	}

	if raw, set := os.LookupEnv("MATTERBRIDGE_HUB_BUFFER"); set {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("MATTERBRIDGE_HUB_BUFFER must be a positive integer, got %q", raw)
		}

		cfg.buffer = n
	}

	return cfg, nil
}
