package bwhatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	notificationExt = ".notif" // announced, its chunk is not on disk yet
	indexExt        = ".index" // its chunk is on disk, but not indexed yet
	askedExt        = ".asked" // one byte for each time the phone was asked for its chunk again
	chunkExt        = ".pb"
	ownerExt        = ".json"

	downloadAttempts = 4
	downloadPause    = 15 * time.Second
	historyRetry     = time.Minute
	historyMaxRetry  = 30 * time.Minute
	historyMaxAsks   = 3
)

type historySync = waHistorySync.HistorySync

// historyOwner is the account a history chunk belongs to, kept beside it
// because the messages it sent are only marked as its own.
type historyOwner struct {
	ID  types.JID `json:"id"`
	LID types.JID `json:"lid"`
}

// historySource is the WhatsApp connection the worker takes the history from.
type historySource struct {
	own      historyOwner
	download func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error)
	remove   func(context.Context, *waE2E.HistorySyncNotification) error
	// reupload asks the phone for a chunk whose server copy expired.
	reupload func(context.Context, types.MessageID, *waE2E.HistorySyncNotification) error
}

// historyWorker saves the announced history chunks one at a time. Each
// notification stays in pending until its chunk is on disk, as WhatsApp
// announces a chunk only once, and then as the marker of a chunk to index.
type historyWorker struct {
	dir     string
	pending string
	archive *archive.Archive
	log     *logrus.Entry
	pause   time.Duration
	retry   time.Duration
	failed  map[string]retryState
	// indexed is told that a chunk changed the archive.
	indexed func()
	// answered is told of an indexed answer to a request, with the ID of the request.
	answered func(ctx context.Context, session string, sync *historySync) error
	wake     chan struct{}
	cancel   context.CancelFunc
	done     chan struct{}
}

func newHistoryWorker(dir string, a *archive.Archive, log *logrus.Entry) (*historyWorker, error) {
	raw := filepath.Join(dir, "raw")
	pending := filepath.Join(raw, "pending")

	err := os.MkdirAll(pending, 0o700)
	if err != nil {
		return nil, fmt.Errorf("create history directory: %w", err)
	}

	return &historyWorker{ //nolint:exhaustruct_v5
		dir: raw, pending: pending, archive: a, log: log, pause: downloadPause,
		retry: historyRetry, failed: make(map[string]retryState), wake: make(chan struct{}, 1),
	}, nil
}

// enqueue saves the notification of a chunk for the worker.
func (w *historyWorker) enqueue(info types.MessageInfo, notification *waE2E.HistorySyncNotification) error {
	data, err := proto.Marshal(notification)
	if err != nil {
		return fmt.Errorf("encode history notification: %w", err)
	}

	name := fmt.Sprintf("%d-%s", info.Timestamp.Unix(), url.PathEscape(info.ID))

	err = writeFileAtomic(filepath.Join(w.pending, name+notificationExt), data)
	if err != nil {
		return err
	}

	select {
	case w.wake <- struct{}{}:
	default:
	}

	return nil
}

func (w *historyWorker) start(source historySource) {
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
			case <-w.nextTry():
			}
		}
	}()
}

// stop ends the worker after the step it is in.
func (w *historyWorker) stop() {
	if w.cancel == nil {
		return
	}

	w.cancel()
	<-w.done
}

// nextTry fires when the first chunk that failed is due; never without one.
func (w *historyWorker) nextTry() <-chan time.Time {
	if len(w.failed) == 0 {
		return nil
	}

	first := slices.MinFunc(slices.Collect(maps.Values(w.failed)), func(a, b retryState) int {
		return a.until.Compare(b.until)
	})

	return time.After(time.Until(first.until))
}

// drain takes every pending chunk that is due, oldest first. One that fails
// is postponed, so that it neither holds the others nor is forgotten.
func (w *historyWorker) drain(ctx context.Context, source historySource) {
	names, err := w.list()
	w.settle(ctx, w.pending, err)

	if err != nil {
		return
	}

	maps.DeleteFunc(w.failed, func(name string, _ retryState) bool { return !slices.Contains(names, name) })

	for _, name := range names {
		if ctx.Err() != nil {
			return
		}

		if !w.failed[name].until.After(time.Now()) {
			w.settle(ctx, name, w.take(ctx, source, name))
		}
	}
}

// list returns the names of the chunks still to be downloaded or indexed.
func (w *historyWorker) list() ([]string, error) {
	entries, err := os.ReadDir(w.pending)
	if err != nil {
		return nil, fmt.Errorf("list pending history: %w", err)
	}

	var names []string

	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if ext == notificationExt || ext == indexExt {
			names = append(names, strings.TrimSuffix(entry.Name(), ext))
		}
	}

	return slices.Compact(names), nil
}

// settle forgets the failures of a chunk that was taken, or postpones it.
func (w *historyWorker) settle(ctx context.Context, name string, err error) {
	if err == nil {
		delete(w.failed, name)
		return
	}

	if ctx.Err() != nil {
		return // stopped: the chunk stays pending for the next start
	}

	state, delay := w.failed[name].postpone(w.retry, historyMaxRetry)
	w.failed[name] = state

	w.log.Errorf("Failed to take history chunk %s, next try in %s: %v", name, delay, withoutURL(err))
}

// take brings one chunk from where it stopped to indexed.
func (w *historyWorker) take(ctx context.Context, source historySource, name string) error {
	err := w.fetch(ctx, source, name)
	if err != nil {
		return err
	}

	return w.index(ctx, name)
}

// fetch saves an announced chunk, only then deletes its server copy, and
// turns its notification into the marker of a chunk to index.
func (w *historyWorker) fetch(ctx context.Context, source historySource, name string) error {
	pending := filepath.Join(w.pending, name+notificationExt)
	chunk := filepath.Join(w.dir, name+chunkExt)

	data, err := os.ReadFile(pending) //nolint:gosec // path is listed from the archive directory
	if errors.Is(err, os.ErrNotExist) {
		return nil // already fetched
	}

	if err != nil {
		return err
	}

	notification := new(waE2E.HistorySyncNotification)

	err = proto.Unmarshal(data, notification)
	if err != nil {
		return fmt.Errorf("decode history notification: %w", err)
	}

	// The chunk is already here when the bridge stopped before the cleanup.
	_, err = os.Stat(chunk)
	if errors.Is(err, os.ErrNotExist) {
		err = w.save(ctx, source, notification, chunk)
	}

	if isExpired(err) {
		return errors.Join(err, w.askReupload(ctx, source, name, notification))
	}

	if err != nil {
		return err
	}

	err = source.remove(ctx, notification)
	if err != nil {
		w.log.Warnf("Failed to delete the server copy of history chunk %s: %v", name, withoutURL(err))
	}

	err = os.Remove(filepath.Join(w.pending, name+askedExt))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return os.Rename(pending, filepath.Join(w.pending, name+indexExt))
}

// askReupload asks the phone for a chunk by the message ID kept in its name. It
// may answer with another notification, which leaves this one without a chunk
// for good, so the times it is asked are limited and kept across restarts.
func (w *historyWorker) askReupload(ctx context.Context, source historySource, name string, notification *waE2E.HistorySyncNotification) error {
	path := filepath.Join(w.pending, name+askedExt)

	asked, err := os.ReadFile(path) //nolint:gosec // path is in the archive directory
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if len(asked) >= historyMaxAsks {
		return errHistoryAsked
	}

	// Counted first, so that the limit holds even when the disk is full.
	err = writeFileAtomic(path, append(slices.Clone(asked), '.'))
	if err != nil {
		return err
	}

	_, escaped, _ := strings.Cut(name, "-")

	id, err := url.PathUnescape(escaped)
	if err == nil {
		err = source.reupload(ctx, id, notification)
	}

	if err != nil {
		return errors.Join(fmt.Errorf("ask the phone to upload history again: %w", err), writeFileAtomic(path, asked))
	}

	return nil
}

// index stores the chunk of a marker. What a retry cannot repair is reported
// once, and does not keep the marker.
func (w *historyWorker) index(ctx context.Context, name string) error {
	// Stopping waits for the index, as a cancelled one would start over.
	ctx = context.WithoutCancel(ctx)
	marker := filepath.Join(w.pending, name+indexExt)
	sync, err := indexChunk(ctx, w.archive, filepath.Join(w.dir, name+chunkExt))

	switch {
	case errors.Is(err, errHistorySkipped):
		w.log.Errorf("Archived history chunk %s without some of its content: %v", name, err)
	case err != nil:
		return err
	default:
		w.log.Infof("Archived history chunk %s", name)
	}

	if w.indexed != nil {
		w.indexed()
	}

	if w.answered != nil && isOnDemand(sync) {
		err = w.answer(ctx, marker, sync)
		if err != nil {
			return err
		}
	}

	return os.Remove(marker)
}

// answer passes on an indexed answer. Its marker still holds the notification.
func (w *historyWorker) answer(ctx context.Context, marker string, sync *historySync) error {
	data, err := os.ReadFile(marker) //nolint:gosec // path is listed from the archive directory
	if err != nil {
		return err
	}

	notification := new(waE2E.HistorySyncNotification)

	err = proto.Unmarshal(data, notification)
	if err != nil {
		return fmt.Errorf("decode history notification: %w", err)
	}

	return w.answered(ctx, notification.GetPeerDataRequestSessionID(), sync)
}

func isOnDemand(sync *historySync) bool {
	return sync.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND
}

// save downloads a chunk into path, after its owner so that a chunk on disk is complete.
func (w *historyWorker) save(ctx context.Context, source historySource, notification *waE2E.HistorySyncNotification, path string) error {
	sync, err := w.download(ctx, source, notification)
	if err != nil {
		return err
	}

	data, err := proto.Marshal(sync)
	if err != nil {
		return fmt.Errorf("encode history: %w", err)
	}

	owner, err := json.Marshal(source.own)
	if err != nil {
		return fmt.Errorf("encode history owner: %w", err)
	}

	err = writeFileAtomic(ownerPath(path), owner)
	if err != nil {
		return err
	}

	return writeFileAtomic(path, data)
}

func (w *historyWorker) download(ctx context.Context, source historySource, notification *waE2E.HistorySyncNotification) (*historySync, error) {
	for attempt := 1; ; attempt++ {
		sync, err := downloadOnce(ctx, source, notification)
		if err == nil {
			return sync, nil
		}

		if attempt == downloadAttempts || isExpired(err) {
			return nil, fmt.Errorf("download history: %w", err)
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(w.pause * time.Duration(attempt)):
		}
	}
}

// downloadOnce has a time limit, as a stalled server would hold the queue.
func downloadOnce(ctx context.Context, source historySource, notification *waE2E.HistorySyncNotification) (*historySync, error) {
	ctx, cancel := context.WithTimeout(ctx, mediaTimeout)
	defer cancel()

	return source.download(ctx, notification)
}

func ownerPath(chunk string) string {
	return strings.TrimSuffix(chunk, chunkExt) + ownerExt
}

// writeFileAtomic replaces path by data (mode 0600), durably and never partially.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)

	tmp, err := os.CreateTemp(dir, ".tmp-*") // created with mode 0600
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}

	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	folder, err := os.Open(dir) //nolint:gosec // path is operator configuration
	if err != nil {
		return fmt.Errorf("sync %s: %w", dir, err)
	}

	return errors.Join(folder.Sync(), folder.Close())
}

// IndexHistory stores in a the history chunk saved in path, whose owner is
// beside it. It needs no connection and indexing a chunk again changes nothing.
// What fails is skipped and reported in the returned error, which is
// errHistorySkipped when indexing again would not repair any of it.
func IndexHistory(ctx context.Context, a *archive.Archive, path string) error {
	_, err := indexChunk(ctx, a, path)

	return err
}

// indexChunk is IndexHistory that also returns the chunk once it is decoded.
func indexChunk(ctx context.Context, a *archive.Archive, path string) (*historySync, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is operator configuration
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}

	owner, err := os.ReadFile(ownerPath(path))
	if err != nil {
		return nil, fmt.Errorf("read history owner: %w", err)
	}

	var own historyOwner

	err = json.Unmarshal(owner, &own)
	if err != nil {
		return nil, fmt.Errorf("decode history owner: %w", err)
	}

	sync := new(historySync)

	err = proto.Unmarshal(data, sync)
	if err != nil {
		return nil, fmt.Errorf("decode history: %w", err)
	}

	errs := new(indexErrors)
	errs.stored(linkAddresses(ctx, a, own.ID, own.LID))
	indexPeople(ctx, a, sync, errs)

	device := new(store.Device)
	device.ID, device.LID = &own.ID, own.LID

	parser := new(whatsmeow.Client)
	parser.Store = device

	source := archive.SourceHistory
	if isOnDemand(sync) {
		source = archive.SourceOnDemand
	}

	for _, conversation := range sync.GetConversations() {
		indexConversation(ctx, a, parser, conversation, source, errs)
	}

	err = errs.join()
	if err != nil {
		return sync, fmt.Errorf("index history %s: %w", path, err)
	}

	return sync, nil
}

var errHistoryAsked = errors.New("the phone was asked for this history enough times")

// errHistorySkipped marks an error made only of content that cannot be indexed.
var errHistorySkipped = errors.New("skipped content")

// indexErrors separates bad content from an archive that could not store good content.
type indexErrors struct {
	skipped, failed []error
}

// stored adds the result of storing what is known to be good.
func (e *indexErrors) stored(err error) {
	if err != nil {
		e.failed = append(e.failed, err)
	}
}

// message adds the result of one message: the archive refuses a bad one, while
// any other database error, as a full disk, may pass.
func (e *indexErrors) message(err error) {
	if err == nil {
		return
	}

	dbErr, ok := errors.AsType[*sqlite.Error](err)
	if ok && dbErr.Code()&0xff != sqlite3.SQLITE_CONSTRAINT {
		e.failed = append(e.failed, err)
		return
	}

	e.skipped = append(e.skipped, err)
}

func (e *indexErrors) join() error {
	err := errors.Join(append(e.failed, e.skipped...)...)
	if err != nil && len(e.failed) == 0 {
		return fmt.Errorf("%w: %w", errHistorySkipped, err)
	}

	return err
}

func indexPeople(ctx context.Context, a *archive.Archive, sync *historySync, errs *indexErrors) {
	for _, mapping := range sync.GetPhoneNumberToLidMappings() {
		linkStrings(ctx, a, mapping.GetPnJID(), mapping.GetLidJID(), errs)
	}

	for _, conversation := range sync.GetConversations() {
		for _, other := range []string{conversation.GetPnJID(), conversation.GetLidJID()} {
			linkStrings(ctx, a, conversation.GetID(), other, errs)
		}
	}

	for _, person := range sync.GetPushnames() {
		jid, err := types.ParseJID(person.GetID())
		// WhatsApp writes "-" for a person without a name.
		if err != nil || jid.IsEmpty() || person.GetPushname() == "" || person.GetPushname() == "-" {
			continue
		}

		errs.stored(a.UpsertPerson(ctx, archive.Person{ //nolint:exhaustruct_v5
			JID: jid.ToNonAD().String(), Name: person.GetPushname(),
		}))
	}
}

func linkStrings(ctx context.Context, a *archive.Archive, first, second string, errs *indexErrors) {
	if first == "" || second == "" {
		return
	}

	one, firstErr := types.ParseJID(first)
	other, secondErr := types.ParseJID(second)

	err := errors.Join(firstErr, secondErr)
	if err != nil {
		errs.message(fmt.Errorf("history address: %w", err))
		return
	}

	errs.stored(linkAddresses(ctx, a, one, other))
}

func indexConversation(ctx context.Context, a *archive.Archive, parser *whatsmeow.Client, conversation *waHistorySync.Conversation, source archive.Source, errs *indexErrors) {
	chat, err := types.ParseJID(conversation.GetID())
	if err != nil || chat.IsEmpty() {
		errs.message(fmt.Errorf("history chat %q has no valid address: %w", conversation.GetID(), errors.Join(err, errHistoryChat)))
		return
	}

	if !isArchivedChat(chat) {
		return
	}

	name := conversation.GetName()
	if name == "" {
		name = conversation.GetDisplayName()
	}

	errs.stored(a.UpsertChat(ctx, chat.ToNonAD().String(), name, chatKind(chat)))

	var (
		all     archive.Batch
		changes []archive.Batch
	)

	for _, item := range conversation.GetMessages() {
		change, err := historyChange(parser, chat, item.GetMessage())
		if err != nil {
			errs.message(err)
		} else {
			changes = append(changes, change)
		}

		for _, reaction := range item.GetMessage().GetReactions() {
			change, err = reactionChange(parser, chat, item.GetMessage(), reaction)
			if err != nil {
				errs.message(err)
				continue
			}

			changes = append(changes, change)
		}
	}

	for _, change := range changes {
		for i := range change.Messages {
			change.Messages[i].Source = source
		}

		all.Messages = append(all.Messages, change.Messages...)
		all.Edits = append(all.Edits, change.Edits...)
		all.Deletes = append(all.Deletes, change.Deletes...)
	}

	// One transaction is fast and leaves malformed messages out, but any other
	// error undoes it: then each goes alone.
	storeErr := a.Store(ctx, all)
	if _, skipped := errors.AsType[*archive.SkippedError](storeErr); storeErr == nil || skipped {
		errs.message(storeErr)
		return
	}

	for _, change := range changes {
		errs.message(a.Store(ctx, change))
	}
}

var errHistoryChat = errors.New("invalid history chat")

// historyChange converts a history message. One that whatsmeow can not parse, as
// its sender is unknown, keeps its content and the sender that its key names.
func historyChange(parser *whatsmeow.Client, chat types.JID, web *waWeb.WebMessageInfo) (archive.Batch, error) {
	evt, err := parser.ParseWebMessage(chat, web)
	if err == nil {
		return archiveChange(evt, archive.SourceHistory)
	}

	key := web.GetKey()

	evt = &events.Message{RawMessage: web.GetMessage(), SourceWebMsg: web} //nolint:exhaustruct_v5
	evt.Info.Chat, evt.Info.ID, evt.Info.IsFromMe = chat, key.GetID(), key.GetFromMe()
	evt.Info.PushName, evt.Info.Timestamp = web.GetPushName(), unixTimestamp(web.GetMessageTimestamp())

	sender, err := types.ParseJID(key.GetParticipant())
	if err == nil && sender.User != "" {
		evt.Info.Sender = sender
	}

	return archiveChange(evt, archive.SourceHistory)
}

// reactionChange converts a reaction attached to the history message target into
// the message it was sent as. Its key is the one of that message, not of the
// target: nothing else in it tells who reacted.
func reactionChange(parser *whatsmeow.Client, chat types.JID, target *waWeb.WebMessageInfo, reaction *waWeb.Reaction) (archive.Batch, error) {
	change, err := historyChange(parser, chat, &waWeb.WebMessageInfo{ //nolint:exhaustruct_v5
		Key:              reaction.GetKey(),
		MessageTimestamp: target.MessageTimestamp,
		Message: &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{ //nolint:exhaustruct_v5
			Key:               target.GetKey(),
			Text:              reaction.Text,
			GroupingKey:       reaction.GroupingKey,
			SenderTimestampMS: reaction.SenderTimestampMS,
		}},
	})

	if at := reaction.GetSenderTimestampMS(); at > 0 {
		for i := range change.Messages {
			change.Messages[i].Time = time.UnixMilli(at).UTC()
		}
	}

	return change, err
}

// unixTimestamp converts a seconds timestamp. The clamp keeps the uint64 to
// int64 conversion bounded (history timestamps are far below the limit).
func unixTimestamp(seconds uint64) time.Time {
	return time.Unix(int64(min(seconds, math.MaxInt64)), 0).UTC() //nolint:gosec // bounded by min
}
