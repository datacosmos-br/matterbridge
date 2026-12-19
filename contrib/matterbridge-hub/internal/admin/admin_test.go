package admin_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/admin"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/hubconfig"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
)

const adminToken = "admin-s3cret"

const fixture = `[general]
RemoteNickFormat = "{NICK}"
MediaServerKey = "fixture-general-key"

[api.one]
BindAddress = "127.0.0.1:4242"
Token = "fixture-api-token"

[slack.work]
Login = "bot"
Password = "fixture-slack-password"
WebhookURL = "https://hooks.example/fixture-webhook"

[slack.work.extra]
ApiKey = "fixture-nested-apikey"

[[gateway]]
name = "main"

[[gateway.inout]]
account = "api.one"
channel = "api"

[[gateway.inout]]
account = "slack.work"
channel = "general"
`

var fixtureSecrets = []string{
	"fixture-general-key", "fixture-api-token", "fixture-slack-password",
	"fixture-webhook", "fixture-nested-apikey",
}

// newHub serves the admin routes over a temp copy of fixture, with the
// matterbridge API played by a plain HTTP server.
func newHub(t *testing.T) (*httptest.Server, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "matterbridge.toml")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := hubconfig.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = io.WriteString(w, "OK")
		case "/api/gateways":
			_, _ = io.WriteString(w, `[{"name":"main","channels":[{"account":"api.one","channel":"api","direction":"inout"}]}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(bridge.Close)

	client, err := mbapi.New(bridge.URL, "")
	if err != nil {
		t.Fatal(err)
	}

	box := inbox.New(10)
	box.Add(mbapi.Message{Text: "<b>hi</b>", Username: "eve", Gateway: "main"})

	mux := http.NewServeMux()
	admin.Register(mux, adminToken, store, client, box)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv, path
}

func do(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode, string(raw)
}

func TestGetConfigMasksSecrets(t *testing.T) {
	srv, _ := newHub(t)

	status, body := do(t, srv, http.MethodGet, "/config", adminToken, "")
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}

	var got struct {
		TOML            string `json:"toml"`
		RestartRequired bool   `json:"restart_required"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}

	for _, secret := range fixtureSecrets {
		if strings.Contains(body, secret) {
			t.Errorf("GET /config leaks %q", secret)
		}
	}

	if n := strings.Count(got.TOML, hubconfig.Masked); n != len(fixtureSecrets) {
		t.Errorf("masked %d values, want %d:\n%s", n, len(fixtureSecrets), got.TOML)
	}

	if !strings.Contains(got.TOML, "127.0.0.1:4242") {
		t.Errorf("non-secret value missing:\n%s", got.TOML)
	}
}

func TestPutConfigRejectsWithoutTouchingFile(t *testing.T) {
	cases := map[string]string{
		"invalid TOML":      "[gateway\nname=",
		"masked secret":     strings.Replace(fixture, "fixture-api-token", hubconfig.Masked, 1),
		"undefined account": fixture + "\n[[gateway]]\nname = \"other\"\n[[gateway.inout]]\naccount = \"irc.nope\"\nchannel = \"#x\"\n",
		"unnamed gateway":   fixture + "\n[[gateway]]\nname = \"\"\n",
		"entry no channel":  fixture + "\n[[gateway]]\nname = \"x\"\n[[gateway.in]]\naccount = \"api.one\"\n",
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv, path := newHub(t)

			status, resp := do(t, srv, http.MethodPut, "/config", adminToken, body)
			if status != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", status, resp)
			}

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(after, []byte(fixture)) {
				t.Fatal("file changed on a rejected PUT")
			}
		})
	}
}

func TestPutConfigReportsRestart(t *testing.T) {
	cases := map[string]struct {
		body    string
		restart bool
	}{
		"non-topology value": {strings.Replace(fixture, `"{NICK}"`, `"<{NICK}>"`, 1), false},
		"added gateway":      {fixture + "\n[[gateway]]\nname = \"second\"\n[[gateway.inout]]\naccount = \"api.one\"\nchannel = \"api2\"\n", true},
		"added account":      {fixture + "\n[api.two]\nBindAddress = \"127.0.0.1:4243\"\n", true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv, path := newHub(t)

			status, resp := do(t, srv, http.MethodPut, "/config", adminToken, tc.body)
			if status != http.StatusOK {
				t.Fatalf("status %d: %s", status, resp)
			}

			var got struct {
				RestartRequired bool `json:"restart_required"`
			}
			if err := json.Unmarshal([]byte(resp), &got); err != nil {
				t.Fatal(err)
			}

			if got.RestartRequired != tc.restart {
				t.Errorf("restart_required = %v, want %v", got.RestartRequired, tc.restart)
			}

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if string(after) != tc.body {
				t.Error("file not replaced with the PUT body")
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}

			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode %v, want 0600", info.Mode().Perm())
			}
		})
	}
}

func TestAdminRoutesRequireToken(t *testing.T) {
	srv, _ := newHub(t)

	for _, path := range []string{"/", "/config", "/dash/gateways", "/dash/health", "/dash/messages"} {
		for _, token := range []string{"", "wrong"} {
			if status, _ := do(t, srv, http.MethodGet, path, token, ""); status != http.StatusUnauthorized {
				t.Errorf("GET %s with token %q: status %d, want 401", path, token, status)
			}
		}
	}

	if status, _ := do(t, srv, http.MethodPut, "/config", "wrong", fixture); status != http.StatusUnauthorized {
		t.Errorf("PUT /config with wrong token: status %d, want 401", status)
	}
}

func TestDashboard(t *testing.T) {
	srv, _ := newHub(t)

	status, page := do(t, srv, http.MethodGet, "/", adminToken, "")
	if status != http.StatusOK || !strings.Contains(page, "<html") {
		t.Fatalf("GET / status %d", status)
	}

	if strings.Contains(page, "innerHTML") {
		t.Error("dashboard uses innerHTML; message text must go through textContent")
	}

	feeds := map[string]string{
		"/dash/health":           `"status":"OK"`,
		"/dash/gateways":         `"name":"main"`,
		"/dash/messages?limit=5": `"username":"eve"`,
	}
	for path, want := range feeds {
		status, body := do(t, srv, http.MethodGet, path, adminToken, "")
		if status != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("GET %s: status %d body %s, want %s", path, status, body, want)
		}
	}
}
