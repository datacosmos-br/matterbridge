package bwebhook

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// The test vector published with the Standard Webhooks specification.
const (
	specSecret    = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" //nolint:gosec // published spec test vector
	specID        = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	specTimestamp = "1614265330"
	specBody      = `{"test": 2432232314}`
	specSignature = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

func TestSignMatchesSpecVector(t *testing.T) {
	key, err := decodeSecret(specSecret)
	require.NoError(t, err)
	require.Equal(t, specSignature, sign(key, specID, specTimestamp, []byte(specBody)))
}

func TestDecodeSecretRejectsMalformedSecrets(t *testing.T) {
	for _, secret := range []string{"plain", "whsec_", "whsec_***"} {
		_, err := decodeSecret(secret)
		require.ErrorIs(t, err, errBadSecret, secret)
	}
}

func newBridgeUnconnected(t *testing.T, endpoint, secret string) *Bwebhook {
	t.Helper()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	cfg := config.NewConfigFromString(logger, []byte(`
[webhook.hub]
URL="`+endpoint+`"
Secret="`+secret+`"
`))

	br := bridge.New(&config.Bridge{Account: "webhook.hub"})
	br.Config = cfg
	br.Log = logger.WithField("prefix", "webhook")

	b, ok := New(&bridge.Config{Bridge: br}).(*Bwebhook)
	require.True(t, ok)

	return b
}

func newTestBridge(t *testing.T, endpoint, secret string) *Bwebhook {
	t.Helper()

	b := newBridgeUnconnected(t, endpoint, secret)
	require.NoError(t, b.Connect())

	return b
}

func TestSendDeliversSignedMessage(t *testing.T) {
	type delivery struct {
		header http.Header
		body   []byte
	}

	received := make(chan delivery, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- delivery{header: r.Header, body: body}
	}))
	t.Cleanup(server.Close)

	b := newTestBridge(t, server.URL, specSecret)

	id, err := b.Send(config.Message{Text: "hello", Username: "alice", Channel: "general", Gateway: "gw"})
	require.NoError(t, err)

	got := <-received
	require.Equal(t, id, got.header.Get("Webhook-Id"))

	key, err := decodeSecret(specSecret)
	require.NoError(t, err)
	require.Equal(t,
		sign(key, got.header.Get("Webhook-Id"), got.header.Get("Webhook-Timestamp"), got.body),
		got.header.Get("Webhook-Signature"))

	var payload map[string]any
	require.NoError(t, json.Unmarshal(got.body, &payload))
	require.Equal(t, "hello", payload["text"])
	require.Equal(t, "gw", payload["gateway"])
}

func TestSendReportsNon2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)

	_, err := newTestBridge(t, server.URL, "").Send(config.Message{Text: "x"})
	require.ErrorIs(t, err, errBadStatus)
}

func TestSendReusesConnection(t *testing.T) {
	var conns atomic.Int32

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)

	b := newTestBridge(t, server.URL, "")

	for range 2 {
		_, err := b.Send(config.Message{Text: "hi"})
		require.NoError(t, err)
	}

	require.EqualValues(t, 1, conns.Load())
}

func TestConnectRejectsInvalidURL(t *testing.T) {
	for _, u := range []string{"ftp://x", "not a url", "http://"} {
		b := newBridgeUnconnected(t, u, "")
		require.ErrorIs(t, b.Connect(), errBadURL, u)
	}
}

func TestConnectKeepsGatewayProxyClient(t *testing.T) {
	proxied := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		proxied <- r.Host
	}))
	t.Cleanup(proxy.Close)

	b := newBridgeUnconnected(t, "http://example.invalid/hook", "")

	proxyURL, err := url.Parse(proxy.URL)
	require.NoError(t, err)

	b.HttpClient = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	require.NoError(t, b.Connect())

	_, err = b.Send(config.Message{Text: "hi"})
	require.NoError(t, err)
	require.Equal(t, "example.invalid", <-proxied)
}
