package gateway

import (
	"io"
	"maps"
	"path/filepath"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// startRouter returns a router for cfgText receiving messages, and a function
// that stops it and closes its message maps, as a matterbridge shutdown would.
func startRouter(t *testing.T, cfgText string) (*Router, map[string]*recordingBridge, func()) {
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

	r, err := NewRouter(logger, config.NewConfigFromString(logger, []byte(cfgText)), factories)
	require.NoError(t, err)

	done := make(chan struct{})

	go func() {
		r.handleReceive()
		close(done)
	}()

	stop := func() {
		close(r.Message)
		<-done

		for _, gw := range r.Gateways {
			require.NoError(t, gw.messages.close())
		}
	}

	return r, recorders, stop
}

func persistentConfig(dir string) string {
	return "[general]\nPersistentMessageStorePath=\"" + dir + "\"\n" + deleteConfig
}

func TestPersistentMessageMapSurvivesRestart(t *testing.T) {
	cfgText := persistentConfig(t.TempDir())

	r, recs, stop := startRouter(t, cfgText)

	r.Message <- recMsg("rec.a", "a", "src-1", "")

	waitSent(t, recs["rec.b"], ":")
	waitSent(t, recs["rec.c"], ":")
	stop()

	r, recs, stop = startRouter(t, cfgText)
	t.Cleanup(stop)

	// A delete of the copy relayed before the restart still reaches the
	// source message and the other copy.
	r.Message <- recMsg("rec.b", "b", "rec.b-1", config.EventMsgDelete)

	waitSent(t, recs["rec.a"], config.EventMsgDelete+":src-1")
	waitSent(t, recs["rec.c"], config.EventMsgDelete+":rec.c-1")
}

func TestMessageMapInMemoryWithoutStorePath(t *testing.T) {
	r, _, stop := startRouter(t, deleteConfig)
	t.Cleanup(stop)

	require.IsType(t, &lruMessageMap{}, r.Gateways["gw"].messages)
}

func TestPersistentMessageMapKeepsNewestSize(t *testing.T) {
	m, err := openSQLiteMessageMap(filepath.Join(t.TempDir(), "gw.sqlite"), 2)
	require.NoError(t, err)

	t.Cleanup(func() { require.NoError(t, m.close()) })

	for _, id := range []string{"1", "2", "3"} {
		require.NoError(t, m.add("rec "+id, &RelayedMsg{
			Source: &BrMsgID{Protocol: "rec", DestName: "rec.a", ChannelID: "a", ID: "rec " + id},
			Copies: []*BrMsgID{{Protocol: "rec", DestName: "rec.b", ChannelID: "b", ID: "rec copy-" + id}},
		}))
	}

	_, found, err := m.get("rec 1")
	require.NoError(t, err)
	require.False(t, found)

	canonical, err := m.findCanonical("rec copy-1")
	require.NoError(t, err)
	require.Empty(t, canonical)

	relayed, found, err := m.get("rec 3")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "rec 3", relayed.Source.ID)

	canonical, err = m.findCanonical("rec copy-3")
	require.NoError(t, err)
	require.Equal(t, "rec 3", canonical)
}

func TestPersistentMessageStoreSizeMustBePositive(t *testing.T) {
	_, err := openSQLiteMessageMap(filepath.Join(t.TempDir(), "gw.sqlite"), -1)
	require.ErrorIs(t, err, errInvalidStoreSize)
}
