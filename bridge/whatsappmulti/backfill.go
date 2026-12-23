package bwhatsapp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
)

const (
	backfillCount   = 50 // messages per request
	backfillTimeout = 10 * time.Minute
	backfillOffline = time.Minute      // between two looks at a lost connection
	backfillIdle    = 10 * time.Minute // between two looks for a chat to complete
	backfillPage    = 1000

	backfillTries   = 3 // failed requests in a row before a chat rests
	backfillRounds  = 4 // rests before a chat waits for the next start
	backfillRest    = time.Hour
	backfillMaxRest = 24 * time.Hour
)

// backfillSource is the WhatsApp connection the worker asks for history over.
type backfillSource struct {
	connected func() bool
	// request asks the phone for the messages before oldest and returns the ID of the request.
	request func(ctx context.Context, oldest *types.MessageInfo) (types.MessageID, error)
}

// backfillRequest is the request whose answer is awaited.
type backfillRequest struct {
	chat  string
	id    types.MessageID
	until time.Time
}

// backfillWorker asks the phone for the older messages of the incomplete work
// chats, one request at a time. The answers arrive as announced history, so the
// history worker saves and indexes them, and then tells this one.
type backfillWorker struct {
	archive *archive.Archive
	log     *logrus.Entry
	perHour int
	now     func() time.Time
	// jitter returns a random time below its argument.
	jitter func(time.Duration) time.Duration

	// mu guards what follows, and the saved progress from its load to its save.
	mu      sync.Mutex
	pending *backfillRequest
	next    time.Time
	failed  map[string]retryState

	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func newBackfillWorker(a *archive.Archive, log *logrus.Entry) *backfillWorker {
	return &backfillWorker{
		archive: a, log: log, now: time.Now, jitter: randomBelow,
		failed: make(map[string]retryState), wake: make(chan struct{}, 1),
	}
}

func randomBelow(limit time.Duration) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(max(int64(limit), 1)))
	if err != nil {
		return 0
	}

	return time.Duration(n.Int64())
}

// start does nothing unless a number of requests per hour is configured.
func (w *backfillWorker) start(source backfillSource) {
	if w.perHour <= 0 {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	w.cancel, w.done = cancel, make(chan struct{})

	go func() {
		defer close(w.done)

		for {
			delay := w.step(ctx, source)

			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			case <-time.After(delay):
			}
		}
	}()
}

// stop cancels the request the worker is sending and waits for it to end.
func (w *backfillWorker) stop() {
	if w.cancel == nil {
		return
	}

	w.cancel()
	<-w.done
}

// step sends the next request if it is due, and returns how long there is nothing else to do.
func (w *backfillWorker) step(ctx context.Context, source backfillSource) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.now()

	if w.pending != nil {
		if left := w.pending.until.Sub(now); left > 0 {
			return left
		}

		w.fail(source, w.pending.chat, "no answer in time")
		w.pending = nil
	}

	if !source.connected() {
		return backfillOffline
	}

	state, found, err := w.choose(ctx)
	if err != nil && ctx.Err() == nil {
		w.log.Errorf("Failed to look for history to complete: %v", rootCause(err))
	}

	if err != nil || !found {
		return backfillIdle
	}

	if left := w.next.Sub(now); left > 0 {
		return left
	}

	w.ask(ctx, source, state)

	return 0
}

// ask sends one request. It is counted before, so that no restart repeats it.
func (w *backfillWorker) ask(ctx context.Context, source backfillSource, state archive.SyncState) {
	now := w.now()
	interval := time.Hour / time.Duration(w.perHour)
	// The jitter only adds time, as less would exceed the limit of the hour.
	w.next = now.Add(interval + w.jitter(interval/4))

	chat, err := types.ParseJID(state.Chat)
	if err != nil {
		w.fail(source, state.Chat, "invalid chat address")
		return
	}

	state.LastRequestAt = now
	state.Requests++

	err = w.archive.SaveSync(ctx, state)
	if err != nil {
		if ctx.Err() == nil {
			w.fail(source, state.Chat, rootCause(err).Error())
		}

		return
	}

	oldest := new(types.MessageInfo)
	oldest.Chat, oldest.ID, oldest.IsFromMe, oldest.Timestamp = chat, state.OldestID, state.OldestFromMe, state.OldestTime

	id, err := source.request(ctx, oldest)
	if err != nil {
		if ctx.Err() == nil {
			w.fail(source, state.Chat, rootCause(err).Error())
		}

		return
	}

	w.pending = &backfillRequest{chat: state.Chat, id: id, until: w.now().Add(backfillTimeout)}
	w.log.Infof("Asked the phone for %d older messages of a work chat (request %d of it)", backfillCount, state.Requests)
}

// fail counts a failed request. After some in a row the chat rests, each time
// for longer, so that the others go on. A lost connection is not its fault.
func (w *backfillWorker) fail(source backfillSource, chat, cause string) {
	if !source.connected() {
		return
	}

	state := w.failed[chat]
	state.attempts++

	if state.attempts%backfillTries == 0 {
		round := state.attempts/backfillTries - 1
		state.until = w.now().Add(min(backfillRest<<round, backfillMaxRest))
	}

	w.failed[chat] = state
	w.log.Warnf("History request %d in a row of a work chat failed: %s", state.attempts, cause)
}

// choose returns the incomplete work chat to ask for: the one asked last, so
// that a chat is finished before the next one, also after a restart.
func (w *backfillWorker) choose(ctx context.Context) (archive.SyncState, bool, error) {
	var (
		best  archive.SyncState
		found bool
	)

	err := w.resume(ctx)
	if err != nil {
		return best, false, err
	}

	chats, err := w.archive.ListChats(ctx, archive.Classes{archive.ClassWork})
	if err != nil {
		return best, false, err
	}

	for _, chat := range chats {
		failure := w.failed[chat.JID]
		if failure.attempts >= backfillTries*backfillRounds || failure.until.After(w.now()) {
			continue
		}

		state, err := w.archive.LoadSync(ctx, chat.JID)
		if err != nil {
			return best, false, err
		}

		if state.Complete || found && !state.LastRequestAt.After(best.LastRequestAt) {
			continue
		}

		if state.OldestID == "" {
			err = w.seed(ctx, &state)
			if err != nil {
				return best, false, err
			}
		}

		// A request needs a message to start from.
		if state.OldestID != "" {
			best, found = state, true
		}
	}

	return best, found, nil
}

// resume takes the time of the last request, in a chat of any class, from the archive once.
func (w *backfillWorker) resume(ctx context.Context) error {
	if !w.next.IsZero() {
		return nil
	}

	chats, err := w.archive.ListChats(ctx, archive.Classes{archive.ClassWork, archive.ClassPersonal, archive.ClassReview})
	if err != nil {
		return err
	}

	last := time.Unix(0, 0)

	for _, chat := range chats {
		state, err := w.archive.LoadSync(ctx, chat.JID)
		if err != nil {
			return err
		}

		if state.LastRequestAt.After(last) {
			last = state.LastRequestAt
		}
	}

	// A clock that was set back must not stop the requests for longer than a pause.
	if now := w.now(); last.After(now) {
		last = now
	}

	w.next = last.Add(time.Hour / time.Duration(w.perHour))

	return nil
}

// seed starts the progress of a chat at its oldest archived message. Reactions
// are left out, as the phone does not list them among the messages.
func (w *backfillWorker) seed(ctx context.Context, state *archive.SyncState) error {
	var before int64

	for {
		page, err := w.archive.ReadChat(ctx, archive.Classes{archive.ClassWork}, state.Chat, before, backfillPage)
		if err != nil {
			return err
		}

		for _, msg := range page {
			before = msg.RowID

			if msg.Kind != kindReaction && !msg.Time.IsZero() {
				state.OldestID, state.OldestSender = msg.ID, msg.Sender
				state.OldestFromMe, state.OldestTime = msg.FromMe, msg.Time
			}
		}

		if len(page) < backfillPage {
			return nil
		}
	}
}

// answered saves the progress that an indexed answer brings, also a late one or
// one from before a restart. session is the request that the phone says it answers.
func (w *backfillWorker) answered(ctx context.Context, session string, chunk *historySync) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	conversations := chunk.GetConversations()

	// Without older messages the phone may leave out the chat itself.
	if len(conversations) == 0 && w.pending != nil && session == w.pending.id {
		conversations = []*waHistorySync.Conversation{{ID: &w.pending.chat}}
	}

	for _, conversation := range conversations {
		err := w.advance(ctx, session, conversation)
		if err != nil {
			return fmt.Errorf("save the backfill progress: %w", rootCause(err))
		}
	}

	select {
	case w.wake <- struct{}{}:
	default:
	}

	return nil
}

func (w *backfillWorker) advance(ctx context.Context, session string, conversation *waHistorySync.Conversation) error {
	state, err := w.archive.LoadSync(ctx, conversation.GetID())
	if err != nil || state.Requests == 0 {
		return err // or nobody asked for this chat
	}

	awaited := w.pending != nil && w.pending.chat == state.Chat
	// A late answer to an earlier request may repeat what a later one brought.
	current := awaited && (session == "" || session == w.pending.id)
	older := takeOldest(&state, conversation)

	if !older && !current && !isEndOfHistory(conversation) {
		return nil
	}

	state.Complete = state.Complete || isEndOfHistory(conversation) || !older

	err = w.archive.SaveSync(ctx, state)
	if err != nil {
		return err
	}

	delete(w.failed, state.Chat)

	if awaited {
		w.pending = nil
	}

	w.log.Infof("Phone answered with %d messages of a work chat, complete: %t", len(conversation.GetMessages()), state.Complete)

	return nil
}

// isEndOfHistory tells whether the phone has nothing more to give of a chat:
// it says so (1), or that this device may not have the rest (3). The other two
// values say that more remains, and 0 is also what an absent field reads as.
// endOfHistoryTransfer only says that this transfer ended, so it is not used.
// When the phone says none of this, an answer without older messages is the end.
func isEndOfHistory(conversation *waHistorySync.Conversation) bool {
	switch conversation.GetEndOfHistoryTransferType() {
	case waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY,
		waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_WITH_MORE_MSG_ON_PRIMARY_BUT_NO_ACCESS:
		return true
	default:
		return false
	}
}

// takeOldest moves state to the oldest message of conversation, and returns
// whether it is older. It also counts the messages that are not archived, as
// notices, or a page of them would look like the end.
func takeOldest(state *archive.SyncState, conversation *waHistorySync.Conversation) bool {
	older := false

	for _, item := range conversation.GetMessages() {
		key := item.GetMessage().GetKey()
		at := unixTimestamp(item.GetMessage().GetMessageTimestamp())

		if key.GetID() == "" || at.Unix() == 0 || at.Unix() >= state.OldestTime.Unix() {
			continue
		}

		state.OldestID, state.OldestSender = key.GetID(), key.GetParticipant()
		state.OldestFromMe, state.OldestTime = key.GetFromMe(), at
		older = true
	}

	return older
}

// rootCause drops the context of an error, which names the chat.
func rootCause(err error) error {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return err
		}

		err = inner
	}
}
