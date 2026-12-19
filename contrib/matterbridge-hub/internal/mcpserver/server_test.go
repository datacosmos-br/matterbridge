package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mcpserver"
)

const token = "s3cret"

// fakeBridge is a real HTTP server implementing the matterbridge API bridge
// endpoints the hub uses.
type fakeBridge struct {
	mu     sync.Mutex
	posted []map[string]any
	nextID int

	// streamed is written to every /api/stream client after the greeting.
	streamed []mbapi.Message
}

func (f *fakeBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+token {
		http.Error(w, "missing or malformed jwt", http.StatusUnauthorized)

		return
	}

	switch r.Method + " " + r.URL.Path {
	case "GET /api/health":
		_, _ = io.WriteString(w, "OK")
	case "GET /api/gateways":
		_ = json.NewEncoder(w).Encode([]mbapi.Gateway{{
			Name:     "gw1",
			Channels: []mbapi.Channel{{Account: "api.local", Channel: "api", Direction: "inout"}},
		}})
	case "POST /api/message":
		f.handlePost(w, r)
	case "GET /api/stream":
		f.handleStream(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeBridge) handlePost(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	f.posted = append(f.posted, body)
	id, _ := body["id"].(string)
	if id == "" {
		f.nextID++
		id = fmt.Sprintf("id-%d", f.nextID)
	}
	f.mu.Unlock()

	reply := map[string]any{"id": id}
	for k, v := range body {
		if k != "id" {
			reply[k] = v
		}
	}
	_ = json.NewEncoder(w).Encode(reply)
}

func (f *fakeBridge) handleStream(w http.ResponseWriter, r *http.Request) {
	enc := json.NewEncoder(w)
	_ = enc.Encode(mbapi.Message{Event: mbapi.EventAPIConnected})

	for _, msg := range f.streamed {
		_ = enc.Encode(msg)
	}

	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func (f *fakeBridge) lastPost(t *testing.T) map[string]any {
	t.Helper()

	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.posted) == 0 {
		t.Fatal("no POST /api/message received")
	}

	return f.posted[len(f.posted)-1]
}

// start runs the hub's MCP server against bridge and returns a connected
// client session.
func start(t *testing.T, bridge *fakeBridge) *mcp.ClientSession {
	t.Helper()

	api := httptest.NewServer(bridge)
	t.Cleanup(api.Close)

	client, err := mbapi.New(api.URL, token)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	box := inbox.New(10)
	go box.Follow(ctx, client, log.New(io.Discard, "", 0))

	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	if _, err := mcpserver.New(client, box).Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	return session
}

// call invokes tool and decodes its structured result into out.
func call(t *testing.T, session *mcp.ClientSession, tool string, args map[string]any, out any) {
	t.Helper()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}

	if res.IsError {
		t.Fatalf("%s: tool error: %v", tool, res.Content)
	}

	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s: decoding %s: %v", tool, raw, err)
	}
}

func assertBody(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("POST body = %v, want %v", got, want)
	}

	for k, v := range want {
		if got[k] != v {
			t.Fatalf("POST body = %v, want %v", got, want)
		}
	}
}

func TestSendEditDeletePostTheMessage(t *testing.T) {
	bridge := &fakeBridge{}
	session := start(t, bridge)

	var sent mcpserver.MessageOutput
	call(t, session, "send_message", map[string]any{"gateway": "gw1", "text": "hello"}, &sent)

	if sent.ID != "id-1" {
		t.Fatalf("send_message id = %q, want id-1", sent.ID)
	}

	assertBody(t, bridge.lastPost(t), map[string]any{"text": "hello", "username": "agent", "gateway": "gw1"})

	call(t, session, "send_message", map[string]any{"gateway": "gw1", "text": "hi", "username": "bot", "channel": "ops"}, &sent)
	assertBody(t, bridge.lastPost(t), map[string]any{"text": "hi", "username": "bot", "gateway": "gw1", "channel": "ops"})

	var edited mcpserver.MessageOutput
	call(t, session, "edit_message", map[string]any{"id": "id-1", "gateway": "gw1", "text": "hello again"}, &edited)

	if edited.ID != "id-1" {
		t.Fatalf("edit_message id = %q, want id-1", edited.ID)
	}

	assertBody(t, bridge.lastPost(t), map[string]any{"id": "id-1", "text": "hello again", "username": "agent", "gateway": "gw1"})

	var deleted mcpserver.MessageOutput
	call(t, session, "delete_message", map[string]any{"id": "id-1", "gateway": "gw1"}, &deleted)
	assertBody(t, bridge.lastPost(t), map[string]any{"id": "id-1", "text": "", "username": "agent", "gateway": "gw1", "event": "msg_delete"})
}

func TestReadMessagesReturnsStreamedMessagesByGateway(t *testing.T) {
	bridge := &fakeBridge{streamed: []mbapi.Message{
		{ID: "a", Text: "one", Gateway: "gw1"},
		{ID: "b", Text: "two", Gateway: "gw2"},
		{ID: "c", Text: "three", Gateway: "gw1"},
	}}
	session := start(t, bridge)

	var all mcpserver.ReadOutput

	deadline := time.Now().Add(5 * time.Second)
	for len(all.Messages) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("read_messages = %v, want 3 streamed messages", all.Messages)
		}

		time.Sleep(20 * time.Millisecond)
		call(t, session, "read_messages", map[string]any{}, &all)
	}

	var gw1 mcpserver.ReadOutput
	call(t, session, "read_messages", map[string]any{"gateway": "gw1"}, &gw1)

	if len(gw1.Messages) != 2 || gw1.Messages[0].Text != "one" || gw1.Messages[1].Text != "three" {
		t.Fatalf("read_messages gateway gw1 = %v, want one, three", gw1.Messages)
	}

	var newest mcpserver.ReadOutput
	call(t, session, "read_messages", map[string]any{"limit": 1}, &newest)

	if len(newest.Messages) != 1 || newest.Messages[0].ID != "c" {
		t.Fatalf("read_messages limit 1 = %v, want c", newest.Messages)
	}

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "read_messages", Arguments: map[string]any{"limit": mcpserver.MaxReadLimit + 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	if !res.IsError {
		t.Fatal("read_messages above the maximum limit did not fail")
	}
}

func TestHealthAndListGateways(t *testing.T) {
	session := start(t, &fakeBridge{})

	var health mcpserver.HealthOutput
	call(t, session, "health", nil, &health)

	if health.Status != "OK" {
		t.Fatalf("health = %q, want OK", health.Status)
	}

	var gateways mcpserver.GatewaysOutput
	call(t, session, "list_gateways", nil, &gateways)

	if len(gateways.Gateways) != 1 || gateways.Gateways[0].Name != "gw1" ||
		gateways.Gateways[0].Channels[0].Account != "api.local" {
		t.Fatalf("list_gateways = %+v", gateways.Gateways)
	}
}
