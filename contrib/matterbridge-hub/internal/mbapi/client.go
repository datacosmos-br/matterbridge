// Package mbapi is a typed client for the HTTP API bridge of matterbridge
// (bridge/api): health, gateways, the message stream and posting messages.
package mbapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EventAPIConnected is the event of the greeting the bridge sends first on
// every /api/stream connection.
const EventAPIConnected = "api_connected"

// EventMsgDelete asks the bridge to delete the message with the given ID.
const EventMsgDelete = "msg_delete"

// errorBodyLimit bounds how much of a failed response body ends up in an error.
const errorBodyLimit = 512

// Channel is one channel of a gateway, as listed by GET /api/gateways.
type Channel struct {
	Account   string `json:"account"`
	Channel   string `json:"channel"`
	Direction string `json:"direction"`
}

// Gateway is an enabled gateway of the API account.
type Gateway struct {
	Name     string    `json:"name"`
	Channels []Channel `json:"channels"`
}

// Message is a message relayed by the bridge, as streamed by GET /api/stream
// and returned by POST /api/message.
type Message struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Username  string    `json:"username"`
	UserID    string    `json:"userid"`
	Account   string    `json:"account"`
	Protocol  string    `json:"protocol"`
	Gateway   string    `json:"gateway"`
	Channel   string    `json:"channel"`
	Event     string    `json:"event"`
	ParentID  string    `json:"parent_id"`
	Timestamp time.Time `json:"timestamp"`
}

// Outgoing is the body of POST /api/message. A known ID with new text edits
// that message; a known ID with Event EventMsgDelete deletes it.
type Outgoing struct {
	ID       string `json:"id,omitempty"`
	Text     string `json:"text"`
	Username string `json:"username"`
	Gateway  string `json:"gateway"`
	Channel  string `json:"channel,omitempty"`
	Event    string `json:"event,omitempty"`
}

// Client talks to one matterbridge API account.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// New returns a client for the API bridge at baseURL (scheme and host, for
// example http://127.0.0.1:4242). An empty token sends no Authorization header.
func New(baseURL, token string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parsing API URL %q: %w", baseURL, err)
	}

	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("API URL %q must be an absolute http(s) URL", baseURL)
	}

	return &Client{base: u, token: token, http: &http.Client{}}, nil
}

// Health returns the body of GET /api/health ("OK" on a healthy bridge).
func (c *Client) Health(ctx context.Context) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/health", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("reading /api/health: %w", err)
	}

	return strings.TrimSpace(string(body)), nil
}

// Gateways returns the enabled gateways of the API account.
func (c *Client) Gateways(ctx context.Context) ([]Gateway, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/gateways", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var gateways []Gateway
	if err := json.NewDecoder(resp.Body).Decode(&gateways); err != nil {
		return nil, fmt.Errorf("decoding /api/gateways: %w", err)
	}

	return gateways, nil
}

// Post sends msg with POST /api/message and returns the message the bridge
// accepted, which carries the assigned ID.
func (c *Client) Post(ctx context.Context, msg Outgoing) (Message, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return Message{}, fmt.Errorf("encoding message: %w", err)
	}

	resp, err := c.do(ctx, http.MethodPost, "/api/message", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()

	var accepted Message
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil {
		return Message{}, fmt.Errorf("decoding /api/message response: %w", err)
	}

	return accepted, nil
}

// Stream reads GET /api/stream and calls handle with every message, the
// greeting included, until the stream ends or ctx is done. A stream that the
// bridge closes returns io.EOF.
func (c *Client) Stream(ctx context.Context, handle func(Message)) error {
	resp, err := c.do(ctx, http.MethodGet, "/api/stream", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		var msg Message
		if err := json.Unmarshal(line, &msg); err != nil {
			return fmt.Errorf("decoding /api/stream line %q: %w", line, err)
		}

		handle(msg)
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading /api/stream: %w", err)
	}

	return io.EOF
}

// do sends one request and returns the response when its status is 2xx.
func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base.JoinPath(path).String(), body)
	if err != nil {
		return nil, fmt.Errorf("building %s %s: %w", method, path, err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}

	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()

		detail, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))

		return nil, fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(detail)))
	}

	return resp, nil
}
