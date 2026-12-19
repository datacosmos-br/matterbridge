package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/stretchr/testify/require"
)

// newEditRouter builds a recording router whose protocol accepts edits, as an
// edit-capable bridge would.
func newEditRouter(t *testing.T) (*Router, map[string]*recordingBridge) {
	t.Helper()

	bridgemap.EditSupport[recordingProtocol] = struct{}{}

	t.Cleanup(func() { delete(bridgemap.EditSupport, recordingProtocol) })

	return newDeleteRouter(t, "")
}

func recEdit(account, channel, id string) config.Message {
	return recMsg(account, channel, id, config.EventMsgEdit, "edited")
}

func TestEditFromSourceReachesDestinations(t *testing.T) {
	r, recs := newEditRouter(t)
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recEdit("rec.a", "a", "src-1"))

	toB := takeOne(t, recs["rec.b"])
	require.Equal(t, config.EventMsgEdit, toB.Event)
	require.Equal(t, idB, toB.ID)
	require.Equal(t, "edited", toB.Text)

	require.Equal(t, idC, takeOne(t, recs["rec.c"]).ID)

	// The editing bridge does not get its own edit back.
	require.Empty(t, recs["rec.a"].take())
}

func TestEditFromDestinationReachesOtherDestinationsNotSource(t *testing.T) {
	r, recs := newEditRouter(t)
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recEdit("rec.b", "b", idB))

	// A bridge cannot edit a message another user posted on the source.
	require.Empty(t, recs["rec.a"].take())
	require.Equal(t, idC, takeOne(t, recs["rec.c"]).ID)
	require.Empty(t, recs["rec.b"].take())
}

func TestEditForUnknownMessageIsDropped(t *testing.T) {
	r, recs := newEditRouter(t)
	relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recEdit("rec.b", "b", "unknown"))

	for _, rec := range recs {
		require.Empty(t, rec.take())
	}

	// The unknown edit did not become a record of its own.
	for _, gw := range r.Gateways {
		canonical, err := gw.messages.findCanonical(recordingProtocol+" unknown", "brec.b")
		require.NoError(t, err)
		require.Empty(t, canonical)
	}
}

func TestEditToUnsupportedBridgeIsSkipped(t *testing.T) {
	r, recs := newEditRouter(t)
	idB, _ := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	delete(bridgemap.EditSupport, recordingProtocol)

	r.routeMessage(recEdit("rec.b", "b", idB))

	for _, rec := range recs {
		require.Empty(t, rec.take())
	}
}

func TestEditOfUnknownMessageIsNotRecorded(t *testing.T) {
	r, recs := newDeleteRouter(t, "")
	relayNew(t, r, recs)

	r.routeMessage(recMsg("rec.b", "b", "unknown", config.EventMsgEdit, "edited"))

	// An edit never creates a message: it must not become a source record.
	for _, gw := range r.Gateways {
		canonical, err := gw.messages.findCanonical("rec unknown", "brec.b")
		require.NoError(t, err)
		require.Empty(t, canonical)
	}
}
