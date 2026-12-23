package bwhatsapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

const (
	testFileName = "private.pdf"
	newPath      = "/new"
	oldPath      = "/old"
)

// fakeMedia serves for every file its path, or the error set for that path.
type fakeMedia struct {
	calls []string
	times []time.Time
	errs  map[string]error
}

func (f *fakeMedia) source() mediaSource {
	return mediaSource{connected: func() bool { return true }, download: func(_ context.Context, file whatsmeow.DownloadableMessage) ([]byte, error) {
		path := file.GetDirectPath()
		f.calls, f.times = append(f.calls, path), append(f.times, time.Now())

		return []byte(path), f.errs[path]
	}}
}

func newMediaBridge(t *testing.T) (*Bwhatsapp, *mediaWorker) {
	t.Helper()

	b := newCaptureBridge(t)
	b.capture.media.pause = 0
	classify(t, b, testGroup, archive.ClassWork)

	return b, b.capture.media
}

func classify(t *testing.T, b *Bwhatsapp, chat types.JID, class archive.Class) {
	t.Helper()
	require.NoError(t, b.capture.archive.SetClass(t.Context(), chat.String(),
		archive.Classification{Class: class, ClassSource: archive.ClassByOperator}))
}

// document is a file whose content is its path.
func document(path string) *waE2E.DocumentMessage {
	sum := sha256.Sum256([]byte(path))

	return &waE2E.DocumentMessage{
		FileName: new(testFileName), DirectPath: &path, FileSHA256: sum[:], FileLength: new(uint64(len(path))),
	}
}

func receive(b *Bwhatsapp, chat types.JID, id string, sec int64, file *waE2E.DocumentMessage) {
	evt := liveEvent(chat, testPeer, id, &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{
		Message: &waE2E.Message{DocumentMessage: file},
	}})

	evt.Info.Timestamp = time.Unix(1700000000+sec, 0)

	b.capture.live(evt)
}

func mediaOf(t *testing.T, b *Bwhatsapp, chat types.JID, id string) archive.Media {
	t.Helper()

	all := archive.Classes{archive.ClassWork, archive.ClassPersonal, archive.ClassReview}
	media, found, err := b.capture.archive.MediaOf(t.Context(), all,
		archive.MessageKey{Chat: chat.String(), Sender: testPeer.String(), ID: id})
	require.NoError(t, err)
	require.True(t, found)

	return media
}

func TestMediaWorkerTakesWorkNewestFirst(t *testing.T) {
	b, w := newMediaBridge(t)
	w.pause = 20 * time.Millisecond

	classify(t, b, testPeer, archive.ClassPersonal)

	receive(b, testGroup, "OLD", 1, document(oldPath))
	receive(b, testGroup, "NEW", 2, document(newPath))
	receive(b, testPeer, "PERSONAL", 3, document("/personal"))
	receive(b, testAdmin, "REVIEW", 4, document("/review"))

	fake := new(fakeMedia)
	w.drain(t.Context(), fake.source())

	require.Equal(t, []string{newPath, oldPath}, fake.calls)
	assert.GreaterOrEqual(t, fake.times[1].Sub(fake.times[0]), w.pause)
	assert.Equal(t, archive.MediaStored, mediaOf(t, b, testGroup, "NEW").State)
	assert.Equal(t, archive.MediaStored, mediaOf(t, b, testGroup, "OLD").State)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testPeer, "PERSONAL").State)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testAdmin, "REVIEW").State)
}

func TestMediaWorkerRechecksTheClass(t *testing.T) {
	b, w := newMediaBridge(t)
	receive(b, testGroup, "M", 1, document("/m"))

	item, found, err := b.capture.archive.NextMedia(t.Context(), nil)
	require.NoError(t, err)
	require.True(t, found)
	classify(t, b, testGroup, archive.ClassPersonal)

	fake := new(fakeMedia)
	w.take(t.Context(), fake.source(), item)

	assert.Empty(t, fake.calls)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testGroup, "M").State)
}

func TestMediaOutcomes(t *testing.T) {
	const (
		path    = "/m"
		expired = "server copy expired"
	)

	big, lost, lying := document(path), document(""), document(path)
	big.FileLength = new(uint64(mediaMaxMB<<20 + 1))
	lying.FileSHA256 = make([]byte, sha256.Size)

	for name, test := range map[string]struct {
		file   *waE2E.DocumentMessage
		err    error
		calls  int
		state  archive.MediaState
		reason string
	}{
		"403":           {document(path), whatsmeow.ErrMediaDownloadFailedWith403, 1, archive.MediaUnavailable, expired},
		"404":           {document(path), whatsmeow.ErrMediaDownloadFailedWith404, 1, archive.MediaUnavailable, expired},
		"410":           {document(path), whatsmeow.ErrMediaDownloadFailedWith410, 1, archive.MediaUnavailable, expired},
		"network":       {document(path), errTest, 1, archive.MediaPending, ""},
		"not connected": {document(path), whatsmeow.ErrNotConnected, 1, archive.MediaPending, ""},
		"corrupt":       {document(path), whatsmeow.ErrInvalidMediaSHA256, 1, archive.MediaUnavailable, "hash"},
		"too short":     {document(path), whatsmeow.ErrTooShortFile, 1, archive.MediaUnavailable, "short"},
		"mismatch":      {lying, nil, 1, archive.MediaUnavailable, "sha256"},
		"big":           {big, nil, 0, archive.MediaSkipped, "over the limit of 100 MB"},
		"no attachment": {lost, nil, 0, archive.MediaUnavailable, "attachment"},
	} {
		t.Run(name, func(t *testing.T) {
			b, w := newMediaBridge(t)
			receive(b, testGroup, "M", 1, test.file)

			fake := &fakeMedia{errs: map[string]error{path: test.err}}
			w.drain(t.Context(), fake.source())

			media := mediaOf(t, b, testGroup, "M")
			assert.Len(t, fake.calls, test.calls)
			assert.Equal(t, test.state, media.State)
			assert.Equal(t, test.reason == "", media.Reason == "")
			assert.Contains(t, media.Reason, test.reason)
		})
	}
}

// A file that fails waits longer each time while the others go on.
func TestMediaFailureBacksOff(t *testing.T) {
	b, w := newMediaBridge(t)

	var output bytes.Buffer

	logger := logrus.New()
	logger.SetOutput(&output)
	w.log = logrus.NewEntry(logger)

	receive(b, testGroup, "BAD", 2, document("/bad"))
	receive(b, testGroup, "GOOD", 1, document("/good"))

	fake := &fakeMedia{errs: map[string]error{"/bad": &url.Error{Op: "Get", URL: "https://host/bad", Err: errTest}}}
	bad := archive.MessageKey{Chat: testGroup.String(), Sender: testPeer.String(), ID: "BAD"}

	w.drain(t.Context(), fake.source())
	w.drain(t.Context(), fake.source())
	require.Equal(t, []string{"/bad", "/good"}, fake.calls)

	for attempts, want := range []time.Duration{mediaRetry, 2 * mediaRetry, 4 * mediaRetry} {
		failure := w.failed[bad]
		require.Equal(t, attempts+1, failure.attempts)
		assert.InDelta(t, want, time.Until(failure.until), float64(10*time.Second))

		failure.until = time.Now()
		w.failed[bad] = failure
		w.drain(t.Context(), fake.source())
	}

	assert.Contains(t, output.String(), "BAD")
	assert.Contains(t, output.String(), testGroup.String())
	assert.NotContains(t, output.String(), testFileName)
	assert.NotContains(t, output.String(), "host/bad")

	fake.errs = nil
	w.failed[bad] = retryState{attempts: 100}
	w.drain(t.Context(), fake.source())
	assert.Equal(t, archive.MediaStored, mediaOf(t, b, testGroup, "BAD").State)
	assert.Empty(t, w.failed)
}

func TestMediaOfEditedMessage(t *testing.T) {
	b, w := newMediaBridge(t)
	client := &whatsmeow.Client{Store: &store.Device{ID: &testOwn}}
	at := time.Unix(1700000000, 0)

	b.capture.sent(testOwn, testGroup, "M", at, &waE2E.Message{DocumentMessage: document("/m")})
	b.capture.sent(testOwn, testGroup, "E", at.Add(time.Minute), client.BuildEdit(testGroup, "M", textMessage("caption")))

	fake := new(fakeMedia)
	w.drain(t.Context(), fake.source())
	assert.Equal(t, []string{"/m"}, fake.calls)
}

// New messages wake the worker; chats classified later are found by polling.
func TestMediaWorkerWakesAndPolls(t *testing.T) {
	for _, poll := range []time.Duration{time.Hour, time.Millisecond} {
		b, w := newMediaBridge(t)
		w.poll = poll
		w.start(new(fakeMedia).source())

		chat := testGroup
		if poll < time.Hour {
			chat = testAdmin
		}

		time.Sleep(20 * time.Millisecond) // the worker runs dry
		receive(b, chat, "M", 1, document("/m"))

		if poll < time.Hour {
			time.Sleep(20 * time.Millisecond)
			require.Equal(t, archive.MediaPending, mediaOf(t, b, chat, "M").State)
			classify(t, b, chat, archive.ClassWork)
		}

		require.Eventually(t, func() bool { return mediaOf(t, b, chat, "M").State == archive.MediaStored },
			10*time.Second, 5*time.Millisecond)
	}
}

func TestStopCancelsTheDownload(t *testing.T) {
	b, w := newMediaBridge(t)
	receive(b, testGroup, "M", 1, document("/m"))

	started := make(chan struct{})

	w.start(mediaSource{connected: func() bool { return true }, download: func(ctx context.Context, _ whatsmeow.DownloadableMessage) ([]byte, error) {
		close(started)
		<-ctx.Done()

		return nil, ctx.Err()
	}})
	<-started
	w.stop()

	assert.Empty(t, w.failed)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testGroup, "M").State)
}

func TestMediaConfig(t *testing.T) {
	for settings, want := range map[string]mediaWorker{
		"":                                {pause: 3 * time.Second, maxMB: 100},
		"MediaPauseMS=50\nMediaMaxMB=7\n": {pause: 50 * time.Millisecond, maxMB: 7},
	} {
		b, _ := newReactionTestBridge()
		b.Config.Config = config.NewConfigFromString(b.Log.Logger,
			[]byte("[whatsapp.test]\nArchiveDir='"+t.TempDir()+"'\n"+settings))

		require.NoError(t, b.openArchive(false))
		assert.Equal(t, want.pause, b.capture.media.pause)
		assert.Equal(t, want.maxMB, b.capture.media.maxMB)
		require.NoError(t, b.capture.close())
	}
}

// refusal is what whatsmeow returns when no media server gave the file.
func refusal(status int) error {
	return fmt.Errorf("last host: %w", whatsmeow.DownloadHTTPError{Response: &http.Response{StatusCode: status}})
}

// A server that refuses gets no other request until the wait is over, longer each time.
func TestMediaServerRefusal(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		b, w := newMediaBridge(t)
		receive(b, testGroup, "OLD", 1, document(oldPath))
		receive(b, testGroup, "NEW", 2, document(newPath))

		fake := &fakeMedia{errs: map[string]error{newPath: refusal(status), oldPath: refusal(status)}}

		for tries, want := range []time.Duration{mediaRetry, 2 * mediaRetry, 4 * mediaRetry} {
			w.drain(t.Context(), fake.source())
			w.drain(t.Context(), fake.source())
			require.Len(t, fake.calls, tries+1)
			assert.InDelta(t, want, time.Until(w.refused.until), float64(10*time.Second))

			assert.Equal(t, status == http.StatusTooManyRequests, len(w.failed) == 0)

			w.refused.until, w.failed = time.Now(), map[archive.MessageKey]retryState{}
		}

		fake.errs = nil
		w.drain(t.Context(), fake.source())
		assert.Equal(t, archive.MediaStored, mediaOf(t, b, testGroup, "NEW").State)
		assert.Equal(t, archive.MediaStored, mediaOf(t, b, testGroup, "OLD").State)
		assert.Zero(t, w.refused)
	}
}

// Only failures that are of the file itself use up its tries.
func TestMediaTriesAreLimited(t *testing.T) {
	for name, test := range map[string]struct {
		err       error
		offline   bool
		exhausted bool
	}{
		"unreadable":   {err: errTest, exhausted: true},
		"server error": {err: refusal(http.StatusInternalServerError)},
		"slow down":    {err: refusal(http.StatusTooManyRequests)},
		"network":      {err: &url.Error{Op: "Get", URL: "https://host/m", Err: errTest}},
		"offline":      {err: errTest, offline: true},
		"broken body":  {err: io.ErrUnexpectedEOF},
		"broken http2": {err: fmt.Errorf("stream error: %w", errTest)},
		"http2 ends":   {err: fmt.Errorf("http2: server sent GOAWAY: %w", errTest)},
		"no servers":   {err: fmt.Errorf("failed to refresh media connections: %w", errTest)},
	} {
		t.Run(name, func(t *testing.T) {
			b, w := newMediaBridge(t)
			receive(b, testGroup, "M", 1, document("/m"))

			fake := &fakeMedia{errs: map[string]error{"/m": test.err}}
			source := fake.source()
			source.connected = func() bool { return !test.offline }

			for range 2 * mediaMaxTries {
				w.drain(t.Context(), source)

				w.refused.until = time.Time{}
				for key, failure := range w.failed {
					failure.until = time.Time{}
					w.failed[key] = failure
				}
			}

			media := mediaOf(t, b, testGroup, "M")
			if !test.exhausted {
				assert.Len(t, fake.calls, 2*mediaMaxTries)
				assert.Equal(t, archive.MediaPending, media.State)

				return
			}

			assert.Len(t, fake.calls, mediaMaxTries)
			assert.Equal(t, archive.MediaUnavailable, media.State)
			assert.Contains(t, media.Reason, "10 times")
		})
	}
}

// A long time offline leaves no file at its last try, and the queue still waits for the server.
func TestMediaTriesSurviveAnOutage(t *testing.T) {
	b, w := newMediaBridge(t)
	receive(b, testGroup, "OLD", 1, document(oldPath))
	receive(b, testGroup, "NEW", 2, document(newPath))

	online := false
	fake := &fakeMedia{errs: map[string]error{newPath: errTest, oldPath: errTest}}
	source := fake.source()
	source.connected = func() bool { return online }

	for range mediaMaxTries - 1 {
		w.drain(t.Context(), source)

		for key, failure := range w.failed {
			failure.until = time.Time{}
			w.failed[key] = failure
		}
	}

	online, fake.calls = true, nil
	fake.errs = map[string]error{newPath: refusal(http.StatusServiceUnavailable), oldPath: refusal(http.StatusServiceUnavailable)}

	w.drain(t.Context(), source)

	assert.Equal(t, []string{newPath}, fake.calls)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testGroup, "NEW").State)
	assert.Equal(t, archive.MediaPending, mediaOf(t, b, testGroup, "OLD").State)
}

// Files that the server never serves go last, however often they are tried.
func TestRefusedFilesDoNotHoldTheOthers(t *testing.T) {
	b, w := newMediaBridge(t)
	w.retry = time.Millisecond

	receive(b, testGroup, "OLD", 1, document(oldPath))
	receive(b, testGroup, "NEW", 2, document(newPath))
	receive(b, testGroup, "NEWEST", 3, document("/newest"))

	fake := &fakeMedia{errs: map[string]error{
		newPath: refusal(http.StatusBadGateway), "/newest": refusal(http.StatusServiceUnavailable),
	}}

	require.Eventually(t, func() bool {
		w.drain(t.Context(), fake.source())
		return mediaOf(t, b, testGroup, "OLD").State == archive.MediaStored
	}, 5*time.Second, time.Millisecond)
	assert.Equal(t, []string{"/newest", newPath, oldPath}, fake.calls[:3])

	fake.errs = nil

	require.Eventually(t, func() bool {
		w.drain(t.Context(), fake.source())
		return mediaOf(t, b, testGroup, "NEWEST").State == archive.MediaStored && mediaOf(t, b, testGroup, "NEW").State == archive.MediaStored
	}, 5*time.Second, time.Millisecond)
}
