package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/dify"
)

// Replies to the Dify commands, see docs/dify.md.
const (
	difyNoUserIDMsg  = "Cannot run the command: this bridge does not report user IDs."
	difyNoMsgIDMsg   = "Cannot run the command: this bridge does not identify messages."
	difyNotLinkedMsg = "Cannot run the command: your account is not linked to a corporate user, contact the moderators."
	difyFailedMsg    = "The workflow failed, try again later or contact the moderators."
)

// difyCommands answers the summary and triage commands through Dify (DifyURL).
type difyCommands struct {
	settings   dify.Settings
	summary    *dify.Client
	triage     *dify.Client // nil when DifyTriageAPIKey is unset
	identities *dify.IdentityStore
}

// newDifyCommands returns nil when DifyURL is unset, and fails on invalid
// Dify settings or an identity store that cannot be opened.
func newDifyCommands(general *config.Protocol) (*difyCommands, error) {
	settings, enabled, err := dify.LoadSettings(general)
	if err != nil || !enabled {
		return nil, err
	}

	identities, err := dify.OpenIdentityStore(settings.IdentityPath)
	if err != nil {
		return nil, err
	}

	commands := &difyCommands{settings: settings, summary: dify.NewClient(settings), identities: identities}
	if settings.TriageAPIKey != "" {
		commands.triage = dify.NewClientWithKey(settings, settings.TriageAPIKey)
	}

	return commands, nil
}

// commandClient returns the workflow client of command, or nil when the
// command is unknown or its workflow is not configured.
func (c *difyCommands) commandClient(command string) *dify.Client {
	switch command {
	case c.settings.SummaryCommand:
		return c.summary
	case c.settings.TriageCommand:
		return c.triage
	default:
		return nil
	}
}

// isSource reports whether msg was received on a sending channel of gw.
func (gw *Gateway) isSource(msg *config.Message) bool {
	if msg.Protocol == apiProtocol && gw.Name != msg.Gateway {
		return false
	}

	channel, ok := gw.Channels[getChannelID(msg)]

	return ok && strings.Contains(channel.Direction, "in")
}

// recordTranscript keeps msg in the transcript of gw when summaries are enabled.
func (gw *Gateway) recordTranscript(msg *config.Message) {
	if gw.transcript == nil || msg.Event != "" || msg.Text == "" || !gw.isSource(msg) {
		return
	}

	gw.transcript.Add(dify.Line{Username: msg.Username, Text: msg.Text})
}

// handleDifyCommand answers the Dify commands. It returns true when msg was a
// command, which is then not relayed.
func (r *Router) handleDifyCommand(msg *config.Message) bool {
	if r.dify == nil || msg.Event != "" {
		return false
	}

	client := r.dify.commandClient(strings.TrimSpace(msg.Text))
	if client == nil {
		return false
	}

	var gateways []*Gateway

	for _, gw := range r.Gateways {
		if gw.isSource(msg) {
			gateways = append(gateways, gw)
		}
	}

	if len(gateways) == 0 {
		return false
	}

	if msg.UserID == "" {
		r.replyCmd(msg, difyNoUserIDMsg)
		return true
	}

	key, ok := idempotencyKey(msg)
	if !ok {
		r.replyCmd(msg, difyNoMsgIDMsg)
		return true
	}

	corpUser, linked, err := r.dify.identities.Resolve(msg.Account, msg.UserID)
	if err != nil {
		r.logger.Errorf("Dify command requested by %s on %s: %s", msg.UserID, msg.Account, err)
		r.replyCmd(msg, difyFailedMsg)

		return true
	}

	if !linked {
		r.replyCmd(msg, difyNotLinkedMsg)
		return true
	}

	for _, gw := range gateways {
		req := dify.WorkflowRequest{
			Channel:        gw.Name,
			Transcript:     dify.Format(gw.transcript.Lines()),
			RequestedBy:    corpUser,
			IdempotencyKey: gw.Name + " " + key,
		}

		go r.runWorkflow(*msg, req, client)
	}

	return true
}

// runWorkflow runs the workflow and answers the requesting message with its output.
func (r *Router) runWorkflow(msg config.Message, req dify.WorkflowRequest, client *dify.Client) {
	text, err := client.Run(context.Background(), req)
	if err != nil {
		r.logger.Errorf("Dify workflow of %s requested by %s failed: %s", req.Channel, req.RequestedBy, err)
		r.replyCmd(&msg, difyFailedMsg)

		return
	}

	r.replyCmd(&msg, text)
}

// idempotencyKey identifies the requesting message: its protocol and ID, or,
// for bridges that do not report message IDs (api), a digest of its sender,
// channel and receive time.
func idempotencyKey(msg *config.Message) (string, bool) {
	if msg.ID != "" {
		return msg.Protocol + " " + msg.ID, true
	}

	if msg.Timestamp.IsZero() {
		return "", false
	}

	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s",
		msg.Account, msg.Channel, msg.UserID, msg.Timestamp.UTC().Format(time.RFC3339Nano)))

	return msg.Protocol + " " + hex.EncodeToString(sum[:]), true
}
