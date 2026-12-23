package bwhatsapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
)

const (
	seedSec      = 1700000000
	firstRequest = "REQ1"
)

// fakePhone records what it is asked, at a time that only the test moves.
type fakePhone struct {
	now     time.Time
	offline bool
	err     error
	asked   []types.MessageInfo
}

func (f *fakePhone) source() backfillSource {
	return backfillSource{
		connected: func() bool { return !f.offline },
		request: func(_ context.Context, oldest *types.MessageInfo) (types.MessageID, error) {
			f.asked = append(f.asked, *oldest)

			return fmt.Sprintf("REQ%d", len(f.asked)), f.err
		},
	}
}

func (f *fakePhone) worker(b *Bwhatsapp, perHour int) *backfillWorker {
	w := newBackfillWorker(b.capture.archive, b.Log)
	w.perHour, w.now, w.jitter = perHour, func() time.Time { return f.now }, func(time.Duration) time.Duration { return 0 }
	b.capture.backfill, b.capture.history.answered = w, w.answered

	return w
}

// newBackfillBridge has a work chat with one message, SEED.
func newBackfillBridge(t *testing.T, perHour int) (*Bwhatsapp, *backfillWorker, *fakePhone) {
	t.Helper()

	b := newCaptureBridge(t)
	fake := &fakePhone{now: time.Unix(1800000000, 0)}

	seed(b, testGroup, "SEED")
	classify(t, b, testGroup, archive.ClassWork)

	return b, fake.worker(b, perHour), fake
}

func seed(b *Bwhatsapp, chat types.JID, id string) {
	evt := liveEvent(chat, testPeer, id, textMessage("hello"))
	evt.Info.Timestamp = time.Unix(seedSec, 0)
	b.capture.live(evt)
}

// older is an answer with one message sent so many seconds before the seed.
func older(chat types.JID, id string, sec uint64) *historySync {
	msg := historyMsg(id, testPeer.String(), textMessage("old"))
	msg.Message.MessageTimestamp = new(seedSec - sec)

	sync := historyOf(chat, msg)
	sync.SyncType = waHistorySync.HistorySync_ON_DEMAND.Enum()

	return sync
}

// answer takes sync through the queue of announced history.
func answer(t *testing.T, b *Bwhatsapp, session string, sync *historySync) {
	t.Helper()

	evt := announcement(testOwn)
	evt.Info.IsFromMe = true
	evt.Message.ProtocolMessage.HistorySyncNotification.PeerDataRequestSessionID = &session
	require.True(t, b.handleMessage(evt))

	b.capture.history.drain(t.Context(), historySource{
		own:      historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) { return sync, nil },
		remove:   func(context.Context, *waE2E.HistorySyncNotification) error { return nil },
	})
	require.Empty(t, filesIn(t, b.capture.history, "pending/*"))
}

func syncOf(t *testing.T, b *Bwhatsapp, chat types.JID) archive.SyncState {
	t.Helper()

	state, err := b.capture.archive.LoadSync(t.Context(), chat.String())
	require.NoError(t, err)

	return state
}

func TestBackfillAsksOnceUntilAnswered(t *testing.T) {
	b, w, fake := newBackfillBridge(t, 60)

	w.step(t.Context(), fake.source())
	require.Len(t, fake.asked, 1)
	assert.Equal(t, "SEED", fake.asked[0].ID)
	assert.Equal(t, testGroup, fake.asked[0].Chat)
	assert.Equal(t, int64(seedSec), fake.asked[0].Timestamp.Unix())

	fake.now = fake.now.Add(backfillTimeout - time.Second)
	assert.Equal(t, time.Second, w.step(t.Context(), fake.source()))
	require.Len(t, fake.asked, 1)

	answer(t, b, firstRequest, older(testGroup, "OLD", 60))
	assert.Equal(t, "OLD", syncOf(t, b, testGroup).OldestID)

	w.step(t.Context(), fake.source())
	require.Len(t, fake.asked, 2)
	assert.Equal(t, "OLD", fake.asked[1].ID)
	assert.Equal(t, 2, syncOf(t, b, testGroup).Requests)

	for _, msg := range archived(t, b.capture.archive, testGroup) {
		if msg.ID == "OLD" {
			assert.Equal(t, archive.SourceOnDemand, msg.Source)
			return
		}
	}

	t.Error("the answer is not archived")
}

func TestBackfillKeepsTheHourlyLimitAfterRestart(t *testing.T) {
	b, w, fake := newBackfillBridge(t, 2)

	w.step(t.Context(), fake.source())
	answer(t, b, firstRequest, older(testGroup, "OLD", 60))

	fake.now = fake.now.Add(10 * time.Minute)
	w = fake.worker(b, 2)
	assert.Equal(t, 20*time.Minute, w.step(t.Context(), fake.source()))
	require.Len(t, fake.asked, 1)

	fake.now = fake.now.Add(20 * time.Minute)
	w.step(t.Context(), fake.source())
	require.Len(t, fake.asked, 2)
	assert.Equal(t, "OLD", fake.asked[1].ID)
}

func TestBackfillAsksOnlyForWork(t *testing.T) {
	b, w, fake := newBackfillBridge(t, 60)
	classify(t, b, testGroup, archive.ClassPersonal)
	seed(b, testAdmin, "REVIEW")

	w.step(t.Context(), fake.source())
	assert.Empty(t, fake.asked)

	classify(t, b, testGroup, archive.ClassWork)
	w.step(t.Context(), fake.source())
	require.Len(t, fake.asked, 1)
	assert.Equal(t, testGroup, fake.asked[0].Chat)

	// A chat that leaves work is not asked for again, although its progress is saved.
	answer(t, b, firstRequest, older(testGroup, "OLD", 60))
	classify(t, b, testGroup, archive.ClassPersonal)

	fake.now = fake.now.Add(time.Minute)
	w.step(t.Context(), fake.source())
	assert.Len(t, fake.asked, 1)
}

func TestBackfillFailedIndexKeepsTheCursor(t *testing.T) {
	b, w, fake := newBackfillBridge(t, 60)
	history := b.capture.history

	w.step(t.Context(), fake.source())

	path := filepath.Join(history.dir, "A"+chunkExt)
	source := historySource{
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			return older(testGroup, "OLD", 60), nil
		},
	}
	require.NoError(t, history.save(t.Context(), source, nil, path))
	require.NoError(t, writeFileAtomic(filepath.Join(history.pending, "A"+indexExt), nil))

	owner, err := os.ReadFile(ownerPath(path))
	require.NoError(t, err)
	require.NoError(t, writeFileAtomic(ownerPath(path), []byte("broken")))
	require.Error(t, history.index(t.Context(), "A"))
	assert.Equal(t, "SEED", syncOf(t, b, testGroup).OldestID)
	assert.NotNil(t, w.pending)

	require.NoError(t, writeFileAtomic(ownerPath(path), owner))
	require.NoError(t, history.index(t.Context(), "A"))
	assert.Equal(t, "OLD", syncOf(t, b, testGroup).OldestID)
	assert.Nil(t, w.pending)
}

func TestBackfillCompletes(t *testing.T) {
	typed := func(kind waHistorySync.Conversation_EndOfHistoryTransferType) *historySync {
		sync := older(testGroup, "OLD", 60)
		sync.Conversations[0].EndOfHistoryTransferType = &kind

		return sync
	}
	empty := &historySync{SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum()}

	for name, test := range map[string]struct {
		session  string
		sync     *historySync
		complete bool
	}{
		"no more":           {firstRequest, typed(waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY), true},
		"no access":         {firstRequest, typed(waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_WITH_MORE_MSG_ON_PRIMARY_BUT_NO_ACCESS), true},
		"more remain":       {firstRequest, typed(waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_BUT_MORE_MSG_REMAIN_ON_PRIMARY), false},
		"nothing older":     {firstRequest, older(testGroup, "SEED", 0), true},
		"empty":             {firstRequest, empty, true},
		"late, not older":   {"REQ0", older(testGroup, "SEED", 0), false},
		"of another, empty": {"REQ0", empty, false},
	} {
		t.Run(name, func(t *testing.T) {
			b, w, fake := newBackfillBridge(t, 60)
			w.step(t.Context(), fake.source())
			answer(t, b, test.session, test.sync)
			assert.Equal(t, test.complete, syncOf(t, b, testGroup).Complete)

			fake.now = fake.now.Add(time.Minute)
			w.step(t.Context(), fake.source())

			if test.complete {
				assert.Len(t, fake.asked, 1)
			}
		})
	}
}

func TestBackfillLeavesASilentChat(t *testing.T) {
	b, w, fake := newBackfillBridge(t, 60)
	seed(b, testPeer, "OTHER")
	classify(t, b, testPeer, archive.ClassWork)

	silent := map[types.JID]int{}

	for range 200 {
		fake.now = fake.now.Add(max(w.step(t.Context(), fake.source()), time.Second))
	}

	for i, ask := range fake.asked {
		silent[ask.Chat]++

		if i < 2*backfillTries {
			assert.Equal(t, fake.asked[i/backfillTries*backfillTries].Chat, ask.Chat, "request %d", i)
		}
	}

	assert.NotEqual(t, fake.asked[0].Chat, fake.asked[backfillTries].Chat)
	assert.Equal(t, map[types.JID]int{testGroup: backfillTries * backfillRounds, testPeer: backfillTries * backfillRounds}, silent)
}

func TestBackfillPausesWhileDisconnected(t *testing.T) {
	_, w, fake := newBackfillBridge(t, 60)
	fake.offline = true

	assert.Equal(t, backfillOffline, w.step(t.Context(), fake.source()))
	assert.Empty(t, fake.asked)

	fake.offline = false
	w.step(t.Context(), fake.source())
	require.Len(t, fake.asked, 1)

	fake.offline = true
	fake.now = fake.now.Add(backfillTimeout)
	w.step(t.Context(), fake.source())
	assert.Empty(t, w.failed)
	assert.Len(t, fake.asked, 1)
}

func TestBackfillIsOffByDefault(t *testing.T) {
	for option, want := range map[string]int{"": 0, cfgBackfillPerHour + "=7\n": 7, cfgBackfillPerHour + "=-1\n": -1} {
		b := newTestBridge()
		b.Config.Config = config.NewConfigFromString(b.Log.Logger,
			[]byte("[whatsapp.test]\n"+cfgArchiveDir+"=\""+t.TempDir()+"\"\n"+option))
		require.NoError(t, b.openArchive(true))

		w := b.capture.backfill
		assert.Equal(t, want, w.perHour)
		w.start(new(fakePhone).source())
		assert.Equal(t, want > 0, w.cancel != nil)
		require.NoError(t, b.capture.close())
	}
}

// Closing ends a request that waits for the server, before the archive closes.
func TestBackfillStopsOnClose(t *testing.T) {
	b, w, _ := newBackfillBridge(t, 60)
	asked := make(chan struct{})

	w.start(backfillSource{
		connected: func() bool { return true },
		request: func(ctx context.Context, _ *types.MessageInfo) (types.MessageID, error) {
			close(asked)
			<-ctx.Done()

			return "", ctx.Err()
		},
	})
	<-asked
	require.NoError(t, b.capture.close())
	assert.Empty(t, w.failed)
}
