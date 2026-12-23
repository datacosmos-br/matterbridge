package bwhatsapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const (
	mediaPause    = 3 * time.Second
	mediaMaxMB    = 100
	mediaPoll     = time.Minute
	mediaRetry    = time.Minute
	mediaMaxRetry = 6 * time.Hour
	// mediaMaxPause is shorter, as it also holds the files that arrive meanwhile.
	mediaMaxPause = 30 * time.Minute
	mediaTimeout  = 10 * time.Minute
	mediaMaxTries = 10 // over about 8 hours
)

var errMediaChanged = errors.New("no longer pending in a work chat")

// mediaSource is the WhatsApp connection the worker takes the files from.
type mediaSource struct {
	connected func() bool
	download  func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error)
}

// retryState tells when a download that failed may be tried again.
type retryState struct {
	attempts int
	until    time.Time
}

// postpone returns the state after one more failure, and its delay: first, then doubled up to longest.
func (s retryState) postpone(first, longest time.Duration) (retryState, time.Duration) {
	delay := min(first<<min(s.attempts, 10), longest)

	return retryState{attempts: s.attempts + 1, until: time.Now().Add(delay)}, delay
}

// withoutURL drops the address of the file, which is in the text of a url.Error.
func withoutURL(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err
	}

	return err
}

// mediaWorker downloads the pending files of the work chats one at a time.
type mediaWorker struct {
	archive *archive.Archive
	log     *logrus.Entry
	pause   time.Duration
	poll    time.Duration
	retry   time.Duration
	maxMB   int64
	last    time.Time
	failed  map[archive.MessageKey]retryState
	// faults counts the failures that are of a file, not of the network.
	faults map[archive.MessageKey]int
	// refused tells when to go on after the server, not a file, was the problem.
	refused retryState
	// unserved holds the files it refused, which are tried again after all the others.
	unserved map[archive.MessageKey]bool
	wake     chan struct{}
	cancel   context.CancelFunc
	done     chan struct{}
}

func newMediaWorker(a *archive.Archive, log *logrus.Entry) *mediaWorker {
	return &mediaWorker{ //nolint:exhaustruct_v5
		archive: a, log: log, pause: mediaPause, poll: mediaPoll, retry: mediaRetry, maxMB: mediaMaxMB,
		failed: make(map[archive.MessageKey]retryState), faults: make(map[archive.MessageKey]int), unserved: make(map[archive.MessageKey]bool), wake: make(chan struct{}, 1),
	}
}

// notify tells the worker that a message arrived.
func (w *mediaWorker) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// start also polls, as chats are classified while the bridge runs.
func (w *mediaWorker) start(source mediaSource) {
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel, w.done = cancel, make(chan struct{})

	go func() {
		defer close(w.done)

		for {
			w.drain(ctx, source)

			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			case <-time.After(w.poll):
			}
		}
	}()
}

// stop cancels the download the worker is in and waits for it to end.
func (w *mediaWorker) stop() {
	if w.cancel == nil {
		return
	}

	w.cancel()
	<-w.done
}

// drain takes the pending files, newest first, until all that is left waits for its next try.
func (w *mediaWorker) drain(ctx context.Context, source mediaSource) {
	for ctx.Err() == nil && !w.refused.until.After(time.Now()) {
		item, found, err := w.archive.NextMedia(ctx, w.waiting())
		if err != nil && ctx.Err() == nil {
			w.log.Errorf("Failed to look for pending media: %v", err)
		}

		if err != nil || (!found && len(w.unserved) == 0) {
			return
		}

		if !found {
			clear(w.unserved)
			continue
		}

		w.take(ctx, source, item)
	}
}

// waiting lists the files whose next try is still to come.
func (w *mediaWorker) waiting() []archive.MessageKey {
	keys := slices.Collect(maps.Keys(w.unserved))

	now := time.Now()

	for key, failure := range w.failed {
		if failure.until.After(now) && !w.unserved[key] {
			keys = append(keys, key)
		}
	}

	return keys
}

// take settles one file or postpones it, so that the queue always advances.
func (w *mediaWorker) take(ctx context.Context, source mediaSource, item archive.PendingMedia) {
	err := w.fetch(ctx, source, item)
	if err == nil {
		delete(w.failed, item.MessageKey)
		delete(w.faults, item.MessageKey)

		return
	}

	if ctx.Err() != nil {
		return // stopped: the file stays pending for the next start
	}

	if isRefusal(httpStatus(err)) {
		w.unserved[item.MessageKey] = true
	}

	if httpStatus(err) == http.StatusTooManyRequests {
		return // no fault of the file, and the whole queue waits
	}

	failure, delay := w.failed[item.MessageKey].postpone(w.retry, mediaMaxRetry)
	w.failed[item.MessageKey] = failure

	w.log.Warnf("Failed to archive media of message %s, next try in %s: %v", item.ID, delay, withoutURL(err))
}

func (w *mediaWorker) fetch(ctx context.Context, source mediaSource, item archive.PendingMedia) error {
	if w.tooBig(item.Size) {
		return w.settle(ctx, item, archive.MediaSkipped, w.tooBigReason(item.Size))
	}

	file := attachment(item.Raws)
	if file == nil {
		return w.settle(ctx, item, archive.MediaUnavailable, "no copy of the message has a downloadable attachment")
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(w.last.Add(w.pause))):
	}

	// The chat may have left work, or the message moved, since it was listed.
	media, found, err := w.archive.MediaOf(ctx, archive.Classes{archive.ClassWork}, item.MessageKey)
	if err != nil {
		return err
	}

	if !found || media.State != archive.MediaPending {
		return errMediaChanged
	}

	data, err := w.download(ctx, source, file)
	w.heed(httpStatus(err), err == nil)

	if isFault(err) && source.connected() {
		w.faults[item.MessageKey]++
	}

	return w.keep(ctx, item, data, err)
}

// keep stores what was downloaded, or settles a file that will never be.
func (w *mediaWorker) keep(ctx context.Context, item archive.PendingMedia, data []byte, err error) error {
	switch {
	case isExpired(err):
		return w.settle(ctx, item, archive.MediaUnavailable, "the server copy expired: "+err.Error())
	case isCorrupt(err):
		return w.settle(ctx, item, archive.MediaUnavailable, err.Error())
	case err != nil && w.faults[item.MessageKey] >= mediaMaxTries:
		return w.settle(ctx, item, archive.MediaUnavailable, fmt.Sprintf("failed %d times: %v", mediaMaxTries, withoutURL(err)))
	case err != nil:
		return err
	case w.tooBig(int64(len(data))):
		return w.settle(ctx, item, archive.MediaSkipped, w.tooBigReason(int64(len(data))))
	}

	// What is downloaded is kept even when the worker is stopping.
	err = w.archive.StoreMedia(context.WithoutCancel(ctx), item.MessageKey, bytes.NewReader(data))
	if errors.Is(err, archive.ErrHashMismatch) {
		return w.settle(ctx, item, archive.MediaUnavailable, archive.ErrHashMismatch.Error())
	}

	return err
}

// download has a time limit, as a stalled server would hold the queue.
func (w *mediaWorker) download(ctx context.Context, source mediaSource, file whatsmeow.DownloadableMessage) ([]byte, error) {
	defer func() { w.last = time.Now() }()

	ctx, cancel := context.WithTimeout(ctx, mediaTimeout)
	defer cancel()

	return source.download(ctx, file)
}

// settle records why a file will not be downloaded.
func (w *mediaWorker) settle(ctx context.Context, item archive.PendingMedia, state archive.MediaState, reason string) error {
	err := w.archive.SetMediaState(context.WithoutCancel(ctx), item.MessageKey, state, reason)
	if err == nil {
		w.log.Infof("Media of message %s is %s: %s", item.ID, state, reason)
	}

	return err
}

func (w *mediaWorker) tooBig(size int64) bool {
	return size > w.maxMB<<20
}

func (w *mediaWorker) tooBigReason(size int64) string {
	return fmt.Sprintf("file of %d bytes is over the limit of %d MB", size, w.maxMB)
}

func isExpired(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410)
}

// heed makes the whole queue wait, longer each time, while the server refuses to serve.
func (w *mediaWorker) heed(status int, served bool) {
	switch {
	case served:
		w.refused = retryState{}
	case isRefusal(status):
		var delay time.Duration

		w.refused, delay = w.refused.postpone(w.retry, mediaMaxPause)
		w.log.Warnf("The media server refuses downloads with status %d, next one in %s", status, delay)
	}
}

// networkFailures are in the text of the failures of the network that have no
// type: HTTP/2 ones, and looking up the media servers.
var networkFailures = []string{"stream error:", "GOAWAY", "failed to refresh media connections"}

// isFault reports whether err may be of the file itself, not of the network nor
// a refusal of the server.
func isFault(err error) bool {
	if err == nil || isRefusal(httpStatus(err)) {
		return false
	}

	_, network := errors.AsType[net.Error](err)

	return !network && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, whatsmeow.ErrIQTimedOut) &&
		!slices.ContainsFunc(networkFailures, func(text string) bool { return strings.Contains(err.Error(), text) })
}

// isRefusal reports whether the server, whatever the file, does not serve now.
func isRefusal(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// httpStatus returns the status the media server answered with, or 0.
func httpStatus(err error) int {
	refused, ok := errors.AsType[whatsmeow.DownloadHTTPError](err)
	if !ok || refused.Response == nil {
		return 0
	}

	return refused.StatusCode
}

func isCorrupt(err error) bool {
	return errors.Is(err, whatsmeow.ErrTooShortFile) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaSHA256) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaEncSHA256) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaHMAC) ||
		errors.Is(err, whatsmeow.ErrInvalidUnencryptedMediaSHA256)
}

// attachment returns the first file that can be downloaded among the copies of a message, or nil.
func attachment(raws [][]byte) whatsmeow.DownloadableMessage {
	for _, raw := range raws {
		wrapped := new(waE2E.Message)

		if proto.Unmarshal(raw, wrapped) != nil {
			continue
		}

		msg, _ := unwrap(wrapped)

		file := attachmentOf(msg)
		if file != nil && strings.HasPrefix(file.GetDirectPath(), "/") {
			return file
		}
	}

	return nil
}

func attachmentOf(msg *waE2E.Message) whatsmeow.DownloadableMessage {
	_, file := messageFile(msg)

	return file
}
