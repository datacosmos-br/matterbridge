package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/stretchr/testify/require"
)

// newReactionRouter builds a recording router whose protocol accepts
// reactions, as a reaction-capable bridge would.
func newReactionRouter(t *testing.T) (*Router, map[string]*recordingBridge) {
	t.Helper()

	bridgemap.ReactionSupport[recordingProtocol] = struct{}{}

	t.Cleanup(func() { delete(bridgemap.ReactionSupport, recordingProtocol) })

	return newDeleteRouter(t, "")
}

func recReaction(account, channel, parentID, reaction string) config.Message {
	return config.Message{
		Account:   account,
		Channel:   channel,
		ParentID:  parentID,
		Event:     config.EventReaction,
		Reactions: []string{reaction},
		Username:  testUser,
	}
}

// takeOne returns the single message sent to rec and fails otherwise.
func takeOne(t *testing.T, rec *recordingBridge) config.Message {
	t.Helper()

	sent := rec.take()
	require.Len(t, sent, 1)

	return sent[0]
}

func TestReactionFromDestinationReachesSourceAndOtherDestinations(t *testing.T) {
	r, recs := newReactionRouter(t)
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recReaction("rec.b", "b", idB, "👍"))

	toSource := takeOne(t, recs["rec.a"])
	require.Equal(t, config.EventReaction, toSource.Event)
	require.Equal(t, "src-1", toSource.ParentID)
	require.Equal(t, []string{"👍"}, toSource.Reactions)

	toOther := takeOne(t, recs["rec.c"])
	require.Equal(t, idC, toOther.ParentID)
	require.Equal(t, []string{"👍"}, toOther.Reactions)

	// The reacting bridge does not get its own reaction back.
	require.Empty(t, recs["rec.b"].take())
}

func TestReactionFromSourceReachesDestinations(t *testing.T) {
	r, recs := newReactionRouter(t)
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recReaction("rec.a", "a", "src-1", "🎉"))

	require.Equal(t, idB, takeOne(t, recs["rec.b"]).ParentID)
	require.Equal(t, idC, takeOne(t, recs["rec.c"]).ParentID)
	require.Empty(t, recs["rec.a"].take())
}

func TestReactionForUnknownParentIsDropped(t *testing.T) {
	r, recs := newReactionRouter(t)
	relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recReaction("rec.b", "b", "unknown", "👍"))

	for _, rec := range recs {
		require.Empty(t, rec.take())
	}
}

func TestReactionToUnsupportedBridgeIsSkipped(t *testing.T) {
	r, recs := newReactionRouter(t)
	idB, _ := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	delete(bridgemap.ReactionSupport, recordingProtocol)

	r.routeMessage(recReaction("rec.b", "b", idB, "👍"))

	for _, rec := range recs {
		require.Empty(t, rec.take())
	}
}
