package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
)

// parityConfig gives each destination bridge its own nick settings, so a
// relayed message can be checked per destination.
const parityConfig = `
[general]
%s

[rec.a]
server=""
[rec.b]
server=""
StripNick=true
RemoteNickFormat="{NICK}-b"
[rec.c]
server=""
RemoteNickFormat="{NICK}-c"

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

// TestGoldenRelayPerDestination checks the relayed message at every
// destination: per-bridge nick settings must apply to that copy only, and the
// text must arrive unchanged everywhere.
func TestGoldenRelayPerDestination(t *testing.T) {
	r, recs := newRecordingRouter(t, parityConfig, "")

	src := recMsg("rec.a", "a", "src-1", "", "hello")
	src.Username = "user.name"
	r.routeMessage(src)

	sentB := recs["rec.b"].take()
	sentC := recs["rec.c"].take()

	require.Len(t, sentB, 1)
	require.Len(t, sentC, 1)

	require.Equal(t, "username-b", sentB[0].Username)
	require.Equal(t, "user.name-c", sentC[0].Username)
	require.Equal(t, "hello", sentB[0].Text)
	require.Equal(t, "hello", sentC[0].Text)
	require.Equal(t, config.Message{}.Event, sentB[0].Event)
	require.Empty(t, recs["rec.a"].take(), "the source bridge must not receive its own message")
}
