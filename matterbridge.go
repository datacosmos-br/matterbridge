package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/google/gops/agent"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/matterbridge-org/matterbridge/gateway/dify"
	"github.com/matterbridge-org/matterbridge/version"
	prefixed "github.com/matterbridge/logrus-prefixed-formatter"
	"github.com/sirupsen/logrus"
)

var (
	flagConfig  = flag.String("conf", "matterbridge.toml", "config file")
	flagDebug   = flag.Bool("debug", false, "enable debug")
	flagVersion = flag.Bool("version", false, "show version")
	flagGops    = flag.Bool("gops", false, "enable gops agent")
	flagNoColor = flag.Bool("nocolor", false, "disable colored logs")

	flagIdentityLink = flag.String("identity-link", "",
		"link a chat user to a corporate user in IdentityStorePath and exit (account:user_id=corp_user)")
	flagIdentityUnlink = flag.String("identity-unlink", "",
		"remove a chat user link from IdentityStorePath and exit (account:user_id)")
	flagIdentityList = flag.Bool("identity-list", false,
		"list the chat user links in IdentityStorePath and exit")
)

func main() {
	flag.Parse()
	if *flagVersion {
		fmt.Printf("version: %s %s\n", version.Release, version.GitHash)
		return
	}

	rootLogger := setupLogger()
	logger := rootLogger.WithFields(logrus.Fields{"prefix": "main"})

	if *flagGops {
		if err := agent.Listen(agent.Options{}); err != nil {
			logger.Errorf("Failed to start gops agent: %#v", err)
		} else {
			defer agent.Close()
		}
	}

	logger.Printf("Running version %s %s", version.Release, version.GitHash)
	if strings.Contains(version.Release, "-dev") {
		logger.Println("WARNING: THIS IS A DEVELOPMENT VERSION. Things may break.")
	}

	cfg := config.NewConfig(rootLogger, *flagConfig)
	cfg.BridgeValues().General.Debug = *flagDebug

	if *flagIdentityLink != "" {
		err := linkIdentity(cfg.BridgeValues().General.IdentityStorePath, *flagIdentityLink)
		if err != nil {
			logger.Fatalf("Linking identity failed: %s", err)
		}

		logger.Printf("Linked identity %s", *flagIdentityLink)

		return
	}

	if *flagIdentityUnlink != "" {
		removed, err := unlinkIdentity(cfg.BridgeValues().General.IdentityStorePath, *flagIdentityUnlink)
		if err != nil {
			logger.Fatalf("Unlinking identity failed: %s", err)
		}

		logger.Printf("Unlinked identity %s (existed: %t)", *flagIdentityUnlink, removed)

		return
	}

	if *flagIdentityList {
		err := listIdentities(cfg.BridgeValues().General.IdentityStorePath, os.Stdout)
		if err != nil {
			logger.Fatalf("Listing identities failed: %s", err)
		}

		return
	}

	// if logging to a file, ensure it is closed when the program terminates
	// nolint:errcheck
	defer func() {
		if f, ok := rootLogger.Out.(*os.File); ok {
			f.Sync()
			f.Close()
		}
	}()

	r, err := gateway.NewRouter(rootLogger, cfg, bridgemap.FullMap)
	if err != nil {
		logger.Fatalf("Starting gateway failed: %s", err)
	}
	if err = r.Start(); err != nil {
		logger.Fatalf("Starting gateway failed: %s", err)
	}
	logger.Printf("Gateway(s) started successfully. Now relaying messages")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	logger.Printf("Received %s. Shutting down", <-sig)

	if err := r.Stop(); err != nil {
		logger.Errorf("Shutdown failed: %s", err)
		os.Exit(1)
	}

	logger.Printf("Shutdown complete")
}

// errNoIdentityStore reports an identity link without IdentityStorePath.
var errNoIdentityStore = errors.New("IdentityStorePath is not set in the configuration")

// linkIdentity stores the identity link spec ("account:user_id=corp_user")
// in the identity database at path.
func linkIdentity(path, spec string) error {
	if path == "" {
		return errNoIdentityStore
	}

	link, err := dify.ParseLink(spec)
	if err != nil {
		return err
	}

	store, err := dify.OpenIdentityStore(path)
	if err != nil {
		return err
	}

	return errors.Join(store.Link(link), store.Close())
}

// unlinkIdentity removes the link "account:user_id" from the identity database
// at path, reporting whether a link existed.
func unlinkIdentity(path, ref string) (bool, error) {
	if path == "" {
		return false, errNoIdentityStore
	}

	account, userID, ok := strings.Cut(ref, ":")
	if !ok || account == "" || userID == "" {
		return false, fmt.Errorf("%w %q: expected account:user_id", dify.ErrInvalidLink, ref)
	}

	store, err := dify.OpenIdentityStore(path)
	if err != nil {
		return false, err
	}

	removed, unlinkErr := store.Unlink(account, userID)

	return removed, errors.Join(unlinkErr, store.Close())
}

// listIdentities prints every identity link of the database at path to out,
// one "account:user_id=corp_user" per line.
func listIdentities(path string, out io.Writer) error {
	if path == "" {
		return errNoIdentityStore
	}

	store, err := dify.OpenIdentityStore(path)
	if err != nil {
		return err
	}

	links, listErr := store.List()

	closeErr := store.Close()
	if closeErr != nil {
		return errors.Join(listErr, closeErr)
	}

	if listErr != nil {
		return listErr
	}

	for _, l := range links {
		_, err := fmt.Fprintf(out, "%s:%s=%s\n", l.Account, l.UserID, l.CorpUser)
		if err != nil {
			return fmt.Errorf("list identities: %w", err)
		}
	}

	return nil
}

func setupLogger() *logrus.Logger {
	logger := &logrus.Logger{
		Out: os.Stdout,
		Formatter: &prefixed.TextFormatter{
			PrefixPadding: 13,
			DisableColors: *flagNoColor,
		},
		Level: logrus.InfoLevel,
	}
	if *flagDebug || os.Getenv("DEBUG") == "1" {
		logger.SetReportCaller(true)
		logger.Formatter = &prefixed.TextFormatter{
			PrefixPadding: 13,
			DisableColors: *flagNoColor,
			FullTimestamp: false,

			CallerFormatter: func(function, file string) string {
				return fmt.Sprintf(" [%s:%s]", function, file)
			},
			CallerPrettyfier: func(f *runtime.Frame) (string, string) {
				sp := strings.SplitAfter(f.File, "/matterbridge/")
				filename := f.File
				if len(sp) > 1 {
					filename = sp[1]
				}
				s := strings.Split(f.Function, ".")
				funcName := s[len(s)-1]
				return funcName, fmt.Sprintf("%s:%d", filename, f.Line)
			},
		}

		logger.Level = logrus.DebugLevel
		logger.WithFields(logrus.Fields{"prefix": "main"}).Info("Enabling debug logging.")
	}
	return logger
}
