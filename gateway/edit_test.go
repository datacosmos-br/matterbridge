package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
)

func TestEditFromSourceReachesDestinations(t *testing.T) {
	r, recs := newDeleteRouter(t, "")
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recMsg("rec.a", "a", "src-1", config.EventMsgEdit, "edited"))

	require.Equal(t, []string{"msg_edit:" + idB}, sentIDs(recs["rec.b"].take()))
	require.Equal(t, []string{"msg_edit:" + idC}, sentIDs(recs["rec.c"].take()))
	require.Empty(t, recs["rec.a"].take())
}

func TestEditFromDestinationReachesOtherDestinationsButNotSource(t *testing.T) {
	r, recs := newDeleteRouter(t, "")
	idB, idC := relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recMsg("rec.b", "b", idB, config.EventMsgEdit, "edited"))

	// A bridge cannot edit a message another user posted on the source.
	require.Empty(t, recs["rec.a"].take())
	require.Equal(t, []string{"msg_edit:" + idC}, sentIDs(recs["rec.c"].take()))
	require.Empty(t, recs["rec.b"].take())
}

func TestEditOfUnknownMessageIsDropped(t *testing.T) {
	r, recs := newDeleteRouter(t, "")
	relayNew(t, r, recs)
	recs["rec.b"].take()
	recs["rec.c"].take()

	r.routeMessage(recMsg("rec.b", "b", "unknown", config.EventMsgEdit, "edited"))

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
