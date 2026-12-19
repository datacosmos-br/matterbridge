package gateway

import (
	"fmt"
	"io"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// recordingProtocol is a bridge protocol that keeps what the gateway sends to
// it and answers new messages with a fresh ID.
const recordingProtocol = "rec"

const testUser = "user"

type recordingBridge struct {
	*bridge.Config

	mu     sync.Mutex
	sent   []config.Message
	nextID int
}

func (b *recordingBridge) Send(msg config.Message) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.sent = append(b.sent, msg)

	if msg.Event == config.EventMsgDelete || msg.ID != "" {
		return msg.ID, nil
	}

	b.nextID++

	return fmt.Sprintf("%s-%d", b.Account, b.nextID), nil
}

func (b *recordingBridge) Connect() error                       { return nil }
func (b *recordingBridge) JoinChannel(config.ChannelInfo) error { return nil }
func (b *recordingBridge) Disconnect() error                    { return nil }
func (b *recordingBridge) SanitizeNick(*config.Message) error   { return nil }

// sentIDs returns the event and target ID of each message sent so far.
func (b *recordingBridge) sentIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := make([]string, 0, len(b.sent))
	for _, msg := range b.sent {
		ids = append(ids, msg.Event+":"+msg.ID)
	}

	return ids
}

const deleteConfig = `
[rec.a]
server=""
[rec.b]
server=""
[rec.c]
server=""

[[gateway]]
    name = "gw"
    enable = true

    [[gateway.inout]]
    account = "rec.a"
    channel = "a"

    [[gateway.inout]]
    account = "rec.b"
    channel = "b"

    [[gateway.inout]]
    account = "rec.c"
    channel = "c"
`

// newDeleteRouter returns a router relaying between rec.a, rec.b and rec.c,
// receiving messages until the test ends.
func newDeleteRouter(t *testing.T) (*Router, map[string]*recordingBridge) {
	t.Helper()

	recorders := make(map[string]*recordingBridge)
	factories := maps.Clone(bridgemap.FullMap)
	factories[recordingProtocol] = func(cfg *bridge.Config) bridge.Bridger {
		b := &recordingBridge{Config: cfg}
		recorders[cfg.Account] = b

		return b
	}

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	cfg := config.NewConfigFromString(logger, []byte(deleteConfig))

	r, err := NewRouter(logger, cfg, factories)
	require.NoError(t, err)

	go r.handleReceive()

	t.Cleanup(func() { close(r.Message) })

	return r, recorders
}

func recMsg(account, channel, id, event string) config.Message {
	return config.Message{Account: account, Channel: channel, ID: id, Event: event, Text: "hello", Username: testUser}
}

// waitSent waits until rec has been sent want, in order.
func waitSent(t *testing.T, rec *recordingBridge, want ...string) {
	t.Helper()

	require.Eventually(t, func() bool { return len(rec.sentIDs()) >= len(want) }, time.Second, time.Millisecond)
	require.Equal(t, want, rec.sentIDs())
}

func TestDeleteOfRelayedCopyReachesSourceAndOtherCopies(t *testing.T) {
	r, recs := newDeleteRouter(t)

	r.Message <- recMsg("rec.a", "a", "src-1", "")

	waitSent(t, recs["rec.b"], ":")
	waitSent(t, recs["rec.c"], ":")

	r.Message <- recMsg("rec.b", "b", "rec.b-1", config.EventMsgDelete)

	waitSent(t, recs["rec.a"], config.EventMsgDelete+":src-1")
	waitSent(t, recs["rec.c"], ":", config.EventMsgDelete+":rec.c-1")
	require.Equal(t, []string{":"}, recs["rec.b"].sentIDs())
}

func TestDeleteOfSourceReachesCopies(t *testing.T) {
	r, recs := newDeleteRouter(t)

	r.Message <- recMsg("rec.a", "a", "src-1", "")

	r.Message <- recMsg("rec.a", "a", "src-1", config.EventMsgDelete)

	waitSent(t, recs["rec.b"], ":", config.EventMsgDelete+":rec.b-1")
	waitSent(t, recs["rec.c"], ":", config.EventMsgDelete+":rec.c-1")
	require.Empty(t, recs["rec.a"].sentIDs())
}
