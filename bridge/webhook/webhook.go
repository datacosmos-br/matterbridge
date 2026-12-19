// Package bwebhook is an outbound bridge: it POSTs every message of its
// gateways to a URL, signed as specified by Standard Webhooks
// (https://www.standardwebhooks.com/). It never receives messages; inbound
// traffic uses the api bridge.
package bwebhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	// secretPrefix starts every Standard Webhooks secret.
	secretPrefix = "whsec_"
	// defaultTimeout bounds one delivery when Timeout is unset.
	defaultTimeout = 10 * time.Second
	// deliveryIDBytes is the random length of a webhook-id.
	deliveryIDBytes = 16
)

var (
	errNoURL     = errors.New("URL is not set")
	errBadURL    = errors.New("URL must be an absolute http or https URL with a host")
	errBadSecret = errors.New("secret must be " + secretPrefix + " followed by base64")
	errBadStatus = errors.New("webhook endpoint answered with a non-2xx status")
)

// Bwebhook delivers gateway messages to one HTTP endpoint.
type Bwebhook struct {
	*bridge.Config

	url    string
	secret []byte
	client *http.Client
}

// New creates the bridge; settings are validated in Connect.
func New(cfg *bridge.Config) bridge.Bridger {
	return &Bwebhook{Config: cfg}
}

// Connect validates URL, Secret and Timeout before the first delivery.
func (b *Bwebhook) Connect() error {
	b.url = b.GetString("URL")
	if b.url == "" {
		return errNoURL
	}

	parsed, err := url.Parse(b.url)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%w: %q", errBadURL, b.url)
	}

	secret, err := decodeSecret(b.GetString("Secret"))
	if err != nil {
		return err
	}

	b.secret = secret

	timeout := defaultTimeout
	if seconds := b.GetInt("Timeout"); seconds > 0 {
		timeout = time.Duration(seconds) * time.Second
	}

	// Keep the gateway-provided client (http_proxy support); only bound the timeout.
	b.client = &http.Client{}
	if b.HttpClient != nil {
		c := *b.HttpClient
		b.client = &c
	}

	b.client.Timeout = timeout

	b.Log.Infof("Delivering messages to %s", b.url)

	return nil
}

// decodeSecret returns the key of a "whsec_<base64>" secret; an empty
// secret means unsigned deliveries.
func decodeSecret(secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}

	encoded, ok := strings.CutPrefix(secret, secretPrefix)
	if !ok {
		return nil, errBadSecret
	}

	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) == 0 {
		return nil, errBadSecret
	}

	return key, nil
}

// Disconnect has nothing to release.
func (b *Bwebhook) Disconnect() error {
	return nil
}

// JoinChannel accepts the gateway channel: deliveries carry the channel name.
func (b *Bwebhook) JoinChannel(_ config.ChannelInfo) error {
	return nil
}

// Send POSTs msg as JSON and returns the delivery id. A failed delivery is
// returned as an error; the gateway logs it.
func (b *Bwebhook) Send(msg config.Message) (string, error) {
	body, err := json.Marshal(msg) //nolint:musttag // same field names as the api bridge JSON
	if err != nil {
		return "", fmt.Errorf("encoding message: %w", err)
	}

	id, err := newDeliveryID()
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}

	timestamp := strconv.FormatInt(time.Now().Unix(), 10)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Webhook-Id", id)
	req.Header.Set("Webhook-Timestamp", timestamp)

	if b.secret != nil {
		req.Header.Set("Webhook-Signature", sign(b.secret, id, timestamp, body))
	}

	resp, err := b.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("delivering %s: %w", id, err)
	}

	_, err = io.Copy(io.Discard, resp.Body)
	if err != nil {
		_ = resp.Body.Close()

		return "", fmt.Errorf("reading response of %s: %w", id, err)
	}

	err = resp.Body.Close()
	if err != nil {
		return "", fmt.Errorf("closing response of %s: %w", id, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("delivering %s: %w: %d", id, errBadStatus, resp.StatusCode)
	}

	return id, nil
}

// sign returns the Standard Webhooks v1 signature of one delivery.
func sign(key []byte, id, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)

	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func newDeliveryID() (string, error) {
	id := make([]byte, deliveryIDBytes)

	_, err := rand.Read(id)
	if err != nil {
		return "", fmt.Errorf("generating delivery id: %w", err)
	}

	return "msg_" + hex.EncodeToString(id), nil
}
