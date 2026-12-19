// Package mcpserver exposes the matterbridge API bridge as MCP tools.
package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
)

// Limits of read_messages.
const (
	DefaultReadLimit = 50
	MaxReadLimit     = 500
)

// DefaultUsername is the sender name of send_message when none is given.
const DefaultUsername = "agent"

// Version is reported to MCP clients in the server implementation info.
const Version = "0.1.0"

// HealthOutput is the result of health.
type HealthOutput struct {
	Status string `json:"status" jsonschema:"body of the bridge's /api/health, OK when healthy"`
}

// GatewaysOutput is the result of list_gateways.
type GatewaysOutput struct {
	Gateways []mbapi.Gateway `json:"gateways" jsonschema:"enabled gateways of the API account"`
}

// SendInput is the input of send_message.
type SendInput struct {
	Gateway  string `json:"gateway" jsonschema:"gateway to send to, as listed by list_gateways"`
	Text     string `json:"text" jsonschema:"message text"`
	Username string `json:"username,omitempty" jsonschema:"sender name shown on the bridged channels, default agent"`
	Channel  string `json:"channel,omitempty" jsonschema:"channel of the API account, default api"`
}

// EditInput is the input of edit_message.
type EditInput struct {
	ID      string `json:"id" jsonschema:"id returned by send_message"`
	Gateway string `json:"gateway" jsonschema:"gateway the message was sent to"`
	Text    string `json:"text" jsonschema:"new message text"`
}

// DeleteInput is the input of delete_message.
type DeleteInput struct {
	ID      string `json:"id" jsonschema:"id returned by send_message"`
	Gateway string `json:"gateway" jsonschema:"gateway the message was sent to"`
}

// MessageOutput is the result of send_message, edit_message and delete_message.
type MessageOutput struct {
	ID string `json:"id" jsonschema:"id of the message on the bridge"`
}

// ReadInput is the input of read_messages.
type ReadInput struct {
	Gateway string `json:"gateway,omitempty" jsonschema:"only messages of this gateway; all gateways when empty"`
	Limit   int    `json:"limit,omitempty" jsonschema:"newest messages to return, default 50, at most 500"`
}

// ReadOutput is the result of read_messages.
type ReadOutput struct {
	Messages []mbapi.Message `json:"messages" jsonschema:"newest messages, oldest first"`
}

// New returns an MCP server whose tools act on client and read from box.
func New(client *mbapi.Client, box *inbox.Inbox) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "matterbridge-hub", Version: Version}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "health",
		Description: "Check that the matterbridge API bridge answers.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, HealthOutput, error) {
		status, err := client.Health(ctx)

		return nil, HealthOutput{Status: status}, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_gateways",
		Description: "List the gateways (and their channels) this agent can send to and read from.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, GatewaysOutput, error) {
		gateways, err := client.Gateways(ctx)

		return nil, GatewaysOutput{Gateways: gateways}, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "send_message",
		Description: "Send a message to every channel of a gateway. Returns the message id for edit_message and delete_message.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SendInput) (*mcp.CallToolResult, MessageOutput, error) {
		if err := required("gateway", in.Gateway, "text", in.Text); err != nil {
			return nil, MessageOutput{}, err
		}

		username := in.Username
		if username == "" {
			username = DefaultUsername
		}

		return post(ctx, client, mbapi.Outgoing{Text: in.Text, Username: username, Gateway: in.Gateway, Channel: in.Channel})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "edit_message",
		Description: "Replace the text of a message sent with send_message.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in EditInput) (*mcp.CallToolResult, MessageOutput, error) {
		if err := required("id", in.ID, "gateway", in.Gateway, "text", in.Text); err != nil {
			return nil, MessageOutput{}, err
		}

		return post(ctx, client, mbapi.Outgoing{ID: in.ID, Text: in.Text, Username: DefaultUsername, Gateway: in.Gateway})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "delete_message",
		Description: "Delete a message sent with send_message.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in DeleteInput) (*mcp.CallToolResult, MessageOutput, error) {
		if err := required("id", in.ID, "gateway", in.Gateway); err != nil {
			return nil, MessageOutput{}, err
		}

		return post(ctx, client, mbapi.Outgoing{ID: in.ID, Username: DefaultUsername, Gateway: in.Gateway, Event: mbapi.EventMsgDelete})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "read_messages",
		Description: "Read the newest messages relayed by the bridge since this hub started, oldest first. Reading does not consume them.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ReadInput) (*mcp.CallToolResult, ReadOutput, error) {
		limit := in.Limit
		if limit == 0 {
			limit = DefaultReadLimit
		}

		if limit < 0 || limit > MaxReadLimit {
			return nil, ReadOutput{}, fmt.Errorf("limit must be between 1 and %d, got %d", MaxReadLimit, in.Limit)
		}

		return nil, ReadOutput{Messages: box.Recent(in.Gateway, limit)}, nil
	})

	return server
}

func post(ctx context.Context, client *mbapi.Client, msg mbapi.Outgoing) (*mcp.CallToolResult, MessageOutput, error) {
	accepted, err := client.Post(ctx, msg)
	if err != nil {
		return nil, MessageOutput{}, err
	}

	return nil, MessageOutput{ID: accepted.ID}, nil
}

// required takes name/value pairs and rejects the first empty value.
func required(pairs ...string) error {
	for n := 0; n < len(pairs); n += 2 {
		if pairs[n+1] == "" {
			return errors.New(pairs[n] + " is required")
		}
	}

	return nil
}
