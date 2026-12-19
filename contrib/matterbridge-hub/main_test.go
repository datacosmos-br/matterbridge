package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mcpserver"
)

// runHubEnv makes the test binary run main instead of the tests, so the
// startup checks are exercised through the real process boundary.
const runHubEnv = "MATTERBRIDGE_HUB_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runHubEnv) == "1" {
		main()

		return
	}

	os.Exit(m.Run())
}

// runHub runs main with exactly env and returns its exit code and stderr.
func runHub(t *testing.T, env ...string) (int, string) {
	t.Helper()

	cmd := exec.Command(os.Args[0])
	cmd.Env = append([]string{runHubEnv + "=1"}, env...)
	cmd.Stdin = strings.NewReader("")

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()

	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}

	return cmd.ProcessState.ExitCode(), stderr.String()
}

func TestStartupFailsWithoutAPIURL(t *testing.T) {
	for _, env := range [][]string{nil, {"MATTERBRIDGE_API_URL="}, {"MATTERBRIDGE_API_URL=  "}} {
		code, stderr := runHub(t, env...)

		if code == 0 || !strings.Contains(stderr, "MATTERBRIDGE_API_URL is required") {
			t.Fatalf("env %v: exit %d, stderr %q; want failure naming MATTERBRIDGE_API_URL", env, code, stderr)
		}
	}
}

func TestStartupFailsWithInvalidBuffer(t *testing.T) {
	for _, buffer := range []string{"", "0", "-1", "many"} {
		code, stderr := runHub(t, "MATTERBRIDGE_API_URL=http://127.0.0.1:1", "MATTERBRIDGE_HUB_BUFFER="+buffer)

		if code == 0 || !strings.Contains(stderr, "MATTERBRIDGE_HUB_BUFFER must be a positive integer") {
			t.Fatalf("buffer %q: exit %d, stderr %q; want failure naming MATTERBRIDGE_HUB_BUFFER", buffer, code, stderr)
		}
	}
}

func TestStartupFailsWithNonHTTPAPIURL(t *testing.T) {
	code, stderr := runHub(t, "MATTERBRIDGE_API_URL=ftp://127.0.0.1:4242")

	if code == 0 || !strings.Contains(stderr, "must be an absolute http(s) URL") {
		t.Fatalf("exit %d, stderr %q; want failure for a non-http API URL", code, stderr)
	}
}

func TestStartupFailsWithAdminTokenAndBadConfigPath(t *testing.T) {
	for _, path := range []string{"", "relative.toml", "/nonexistent/matterbridge.toml"} {
		code, stderr := runHub(t, "MATTERBRIDGE_API_URL=http://127.0.0.1:1",
			"MATTERBRIDGE_HUB_ADMIN_TOKEN=t", "MATTERBRIDGE_HUB_CONFIG="+path)
		if code == 0 || !strings.Contains(stderr, "MATTERBRIDGE_HUB_CONFIG") {
			t.Errorf("config %q: exit %d, stderr %q", path, code, stderr)
		}
	}
}

func TestAdminRoutesAbsentWithoutAdminToken(t *testing.T) {
	client, err := mbapi.New("http://127.0.0.1:1", "")
	if err != nil {
		t.Fatal(err)
	}

	box := inbox.New(1)
	srv := httptest.NewServer(newMux("", nil, log.New(io.Discard, "", 0), mcpserver.New(client, box), client, box))
	defer srv.Close()

	for _, path := range []string{"/", "/config", "/dash/health"} {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, resp.StatusCode)
		}
	}
}
