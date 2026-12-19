// Package admin serves the hub's admin surface behind one bearer token: the
// configuration API (/config), the dashboard page (/) and its JSON feeds
// (/dash/*).
package admin

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/hubconfig"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
)

const (
	defaultMessages = 50
	maxConfigBytes  = 1 << 20
)

//go:embed index.html
var indexHTML []byte

// Register adds the admin routes to mux, each requiring token.
func Register(mux *http.ServeMux, token string, store *hubconfig.Store, client *mbapi.Client, box *inbox.Inbox) {
	guard := func(h http.HandlerFunc) http.Handler { return requireToken(token, h) }

	mux.Handle("GET /{$}", guard(func(w http.ResponseWriter, _ *http.Request) {
		writePage(w, http.StatusOK)
	}))

	mux.Handle("GET /config", guard(func(w http.ResponseWriter, _ *http.Request) {
		text, err := store.Masked()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)

			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"toml": text, "restart_required": false})
	}))

	mux.Handle("PUT /config", guard(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConfigBytes))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)

			return
		}

		restart, err := store.Replace(body)

		var bad *hubconfig.InvalidError
		if errors.As(err, &bad) {
			writeError(w, http.StatusBadRequest, err)

			return
		}

		if err != nil {
			writeError(w, http.StatusInternalServerError, err)

			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"restart_required": restart})
	}))

	mux.Handle("GET /dash/gateways", guard(func(w http.ResponseWriter, r *http.Request) {
		gateways, err := client.Gateways(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, err)

			return
		}

		writeJSON(w, http.StatusOK, gateways)
	}))

	mux.Handle("GET /dash/health", guard(func(w http.ResponseWriter, r *http.Request) {
		status, err := client.Health(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, err)

			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": status})
	}))

	mux.Handle("GET /dash/messages", guard(func(w http.ResponseWriter, r *http.Request) {
		limit := defaultMessages

		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, errors.New("limit must be a positive integer"))

				return
			}

			limit = n
		}

		writeJSON(w, http.StatusOK, box.Recent("", limit))
	}))
}

// requireToken admits requests carrying "Authorization: Bearer <token>". The
// dashboard page is static code with no data, so an unauthenticated GET / gets
// it with status 401: it is the screen that asks for the token.
func requireToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if ok && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1 {
			next.ServeHTTP(w, r)

			return
		}

		w.Header().Set("WWW-Authenticate", `Bearer realm="matterbridge-hub"`)

		if r.URL.Path == "/" {
			writePage(w, http.StatusUnauthorized)

			return
		}

		writeError(w, http.StatusUnauthorized, errors.New("missing or wrong admin token"))
	})
}

func writePage(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_, _ = w.Write(indexHTML)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
