package bwhatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	bookName     = "Ana Souza"
	firstName    = "Ana"
	businessName = "Ana Store"
	pushName     = "aninha"
	firstPush    = "first"
	lastPush     = "latest"
	groupRenamed = "Launch 2"
)

// nameBridge has a session store with contacts, where testPeerLID is testPeer.
// Its worker only runs when a test calls refresh or starts it.
func nameBridge(t *testing.T, contacts map[types.JID]types.ContactInfo) *Bwhatsapp {
	t.Helper()

	b := newCaptureBridge(t)
	b.capture.names.source = nameSource{
		contacts: func(context.Context) (map[types.JID]types.ContactInfo, error) { return contacts, nil },
		phone: func(_ context.Context, lid types.JID) (types.JID, error) {
			if lid == testPeerLID {
				return testPeer, nil
			}

			return types.EmptyJID, nil
		},
	}

	return b
}

func chatNames(t *testing.T, b *Bwhatsapp) map[string]string {
	t.Helper()

	chats, err := b.capture.archive.ListChats(t.Context(), archive.Classes{archive.ClassReview})
	require.NoError(t, err)

	names := map[string]string{}
	for _, chat := range chats {
		names[chat.JID] = chat.Name
	}

	return names
}

// peopleOf reads the people of the archive, which has no other reader of them.
func peopleOf(t *testing.T, b *Bwhatsapp) map[string]string {
	t.Helper()

	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(b.capture.history.dir), "archive.db"))
	require.NoError(t, err)

	defer func() { assert.NoError(t, db.Close()) }()

	rows, err := db.QueryContext(t.Context(), "SELECT jid, name FROM people")
	require.NoError(t, err)

	defer func() { assert.NoError(t, rows.Close()) }()

	names := map[string]string{}

	for rows.Next() {
		var jid, name string
		require.NoError(t, rows.Scan(&jid, &name))
		names[jid] = name
	}

	require.NoError(t, rows.Err())

	return names
}

func TestContactNameOrder(t *testing.T) {
	contact := types.ContactInfo{FullName: bookName, FirstName: firstName, BusinessName: businessName, PushName: pushName}
	assert.Equal(t, bookName, contactName(contact))

	contact.FullName = ""
	assert.Equal(t, firstName, contactName(contact))

	contact.FirstName = ""
	assert.Equal(t, businessName, contactName(contact))

	contact.BusinessName = ""
	assert.Equal(t, pushName, contactName(contact))
}

func TestNamesOnConnection(t *testing.T) {
	silent := types.NewJID("5511900000009", types.DefaultUserServer)
	b := nameBridge(t, map[types.JID]types.ContactInfo{
		testPeer:                 {FullName: bookName},
		testPeerLID:              {PushName: pushName},
		silent:                   {PushName: "silent"},
		types.StatusBroadcastJID: {FullName: "Status"},
	})
	b.joinedGroups = []*types.GroupInfo{{JID: testGroup, GroupName: types.GroupName{Name: testGroupName}}}

	b.capture.live(liveEvent(testPeer, testPeer, "M1", textMessage("hi")))
	b.startNames()
	require.Eventually(t, func() bool { return len(peopleOf(t, b)) == 3 }, 10*time.Second, time.Millisecond)

	assert.Equal(t, map[string]string{testPeer.String(): bookName, testGroup.String(): testGroupName}, chatNames(t, b),
		"a contact without messages has no chat")
	assert.Equal(t, map[string]string{
		testPeer.String(): bookName, testPeerLID.String(): bookName, silent.String(): "silent",
	}, peopleOf(t, b))
}

// A chat of a LID that the archive does not link yet has the name of its person.
func TestNameOfChatWithLID(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {FullName: bookName}})
	b.capture.live(liveEvent(testPeerLID, testPeerLID, "M1", textMessage("hi")))
	b.capture.names.refresh(t.Context())
	assert.Equal(t, bookName, chatNames(t, b)[testPeerLID.String()])
}

// A direct chat that begins after the connection is named without other events.
func TestFirstMessageNamesChat(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {PushName: pushName}})
	b.capture.names.refresh(t.Context())
	b.capture.live(liveEvent(testPeer, testPeer, "M1", textMessage("hi")))
	b.capture.live(liveEvent(testGroup, testPeer, "M2", textMessage("hi")))
	assert.Len(t, b.capture.names.wake, 1)
	b.capture.names.refresh(t.Context())
	assert.Equal(t, pushName, chatNames(t, b)[testPeer.String()])
}

func TestNamesFollowEvents(t *testing.T) {
	contacts := map[types.JID]types.ContactInfo{}
	b := nameBridge(t, contacts)
	b.capture.live(liveEvent(testPeer, testPeer, "M1", textMessage("hi")))

	// whatsmeow stores a name before its event.
	for _, step := range []struct {
		contact types.ContactInfo
		event   any
		want    string
	}{
		{types.ContactInfo{PushName: firstPush}, &events.PushName{JID: testPeerLID, NewPushName: firstPush}, firstPush},
		{types.ContactInfo{PushName: pushName}, &events.PushName{JID: testPeerLID, OldPushName: firstPush, NewPushName: pushName}, pushName},
		{types.ContactInfo{}, &events.PushName{JID: testPeer, OldPushName: pushName}, pushName},
		{types.ContactInfo{PushName: pushName, BusinessName: businessName}, &events.BusinessName{JID: testPeer, NewBusinessName: businessName}, businessName},
		{types.ContactInfo{PushName: lastPush, BusinessName: businessName}, &events.PushName{JID: testPeer, OldPushName: pushName}, businessName},
		{types.ContactInfo{PushName: lastPush, BusinessName: businessName, FullName: bookName}, &events.Contact{JID: testPeer}, bookName},
		{types.ContactInfo{PushName: pushName, BusinessName: "Shop", FullName: bookName}, &events.PushName{JID: testPeer, OldPushName: lastPush}, bookName},
	} {
		<-drained(b)

		contacts[testPeer] = step.contact

		assert.True(t, b.eventHandler(step.event))
		assert.Len(t, b.capture.names.wake, 1, "the event wakes the worker")
		b.capture.names.refresh(t.Context())
		assert.Equal(t, step.want, chatNames(t, b)[testPeer.String()])
		assert.Equal(t, step.want, peopleOf(t, b)[testPeer.String()])
	}
}

// drained empties the wake signal of the worker of b.
func drained(b *Bwhatsapp) <-chan struct{} {
	b.capture.names.notify()

	return b.capture.names.wake
}

func TestGroupNamesFollowEvents(t *testing.T) {
	b := nameBridge(t, nil)
	group := func(name string, at int64) types.GroupName {
		return types.GroupName{Name: name, NameSetAt: time.Unix(at, 0)} //nolint:exhaustruct_v5
	}

	for _, step := range []struct {
		event any
		want  string
	}{
		{&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: testGroup, GroupName: group("Launch", 10)}}, "Launch"},
		{&events.GroupInfo{JID: testGroup, Name: new(group(groupRenamed, 20))}, groupRenamed},
		{&events.GroupInfo{JID: testGroup}, groupRenamed},
		{&events.GroupInfo{JID: testGroup, Name: new(group("", 30))}, groupRenamed},
		{&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: testGroup, GroupName: group("Launch", 10)}}, groupRenamed},
	} {
		b.eventHandler(step.event)
		b.capture.names.refresh(t.Context())
		assert.Equal(t, step.want, chatNames(t, b)[testGroup.String()])
	}
}

// History has push names of people, and may have an old name of a group.
func TestHistoryKeepsBetterNames(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {FullName: bookName, PushName: pushName}})
	b.eventHandler(&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: testGroup, GroupName: types.GroupName{Name: testGroupName}}})
	b.capture.names.refresh(t.Context())

	sync := oldHistory()
	sync.Conversations[0].Name = new("Old group")
	sync.Pushnames = []*waHistorySync.Pushname{{ID: new(testPeer.String()), Pushname: new(pushName)}}

	b.capture.history.pause = 0
	announce(t, b, testOwn)
	b.capture.history.start(historySource{ //nolint:exhaustruct_v5
		own:      historyOwner{ID: testOwn}, //nolint:exhaustruct_v5
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) { return sync, nil },
		remove:   func(context.Context, *waE2E.HistorySyncNotification) error { return nil },
	})
	eventuallyIndexed(t, b)
	b.capture.history.stop()
	require.Equal(t, pushName, peopleOf(t, b)[testPeer.String()])

	b.capture.names.refresh(t.Context())
	assert.Equal(t, bookName, peopleOf(t, b)[testPeer.String()])
	assert.Equal(t, testGroupName, chatNames(t, b)[testGroup.String()])
}

// The name that the phone gave a chat in the history may be of its address book.
func TestPushNameKeepsNameOfHistory(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {PushName: pushName}})
	require.NoError(t, b.capture.archive.UpsertChat(t.Context(), testPeer.String(), bookName, archive.ChatDirect))
	b.capture.names.refresh(t.Context())
	assert.Equal(t, bookName, chatNames(t, b)[testPeer.String()])
}

// The address book may only have a first name, which the person did not choose.
func TestFirstNameStays(t *testing.T) {
	for other, contact := range map[string]types.ContactInfo{
		pushName:     {FirstName: firstName, PushName: pushName},
		businessName: {FirstName: firstName, BusinessName: businessName},
	} {
		without := contact
		without.FirstName = ""
		contacts := map[types.JID]types.ContactInfo{testPeer: without}
		b := nameBridge(t, contacts)
		b.capture.live(liveEvent(testPeer, testPeer, "M1", textMessage("hi")))
		b.capture.names.refresh(t.Context())
		require.Equal(t, other, chatNames(t, b)[testPeer.String()])

		contacts[testPeer] = contact

		b.capture.names.refresh(t.Context())
		assert.Equal(t, firstName, chatNames(t, b)[testPeer.String()])

		contact.FullName = bookName
		contacts[testPeer] = contact

		b.capture.names.refresh(t.Context())
		assert.Equal(t, bookName, chatNames(t, b)[testPeer.String()])
	}
}

// The session store may know a name only under the LID of a person.
func TestNamesOfLIDNamePhone(t *testing.T) {
	for want, contact := range map[string]types.ContactInfo{
		bookName:     {FullName: bookName},
		businessName: {BusinessName: businessName},
		pushName:     {PushName: pushName},
		firstName:    {FirstName: firstName},
	} {
		b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {}, testPeerLID: contact})
		b.capture.live(liveEvent(testPeer, testPeer, "M1", textMessage("hi")))
		b.capture.names.refresh(t.Context())
		assert.Equal(t, want, chatNames(t, b)[testPeer.String()])
		assert.Equal(t, want, peopleOf(t, b)[testPeer.String()])
	}
}

// Names that were read only in part are not written until all can be read.
func TestNamesWaitForReadableStore(t *testing.T) {
	b := nameBridge(t, nil)

	var (
		output  bytes.Buffer
		readErr = errTest
	)

	logger := logrus.New()
	logger.SetOutput(&output)
	b.capture.names.log = logrus.NewEntry(logger)
	b.capture.names.source.contacts = func(context.Context) (map[types.JID]types.ContactInfo, error) {
		return map[types.JID]types.ContactInfo{testPeer: {PushName: pushName}}, readErr
	}

	b.capture.names.refresh(t.Context())
	assert.Empty(t, peopleOf(t, b))
	assert.Contains(t, output.String(), errTest.Error())

	readErr = nil

	b.capture.names.refresh(t.Context())
	assert.Equal(t, map[string]string{testPeer.String(): pushName}, peopleOf(t, b))
}

func TestNameFailureHidesPersonalData(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeer: {FullName: bookName}, testPeerLID: {}})

	var output bytes.Buffer

	logger := logrus.New()
	logger.SetOutput(&output)
	b.capture.names.log = logrus.NewEntry(logger)

	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(b.capture.history.dir), "archive.db"))
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "CREATE TRIGGER refuse BEFORE INSERT ON people BEGIN SELECT RAISE(ABORT, 'refused'); END")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	b.capture.names.refresh(t.Context())
	assert.Contains(t, output.String(), "Failed to archive 2 names")
	assert.Contains(t, output.String(), "refused")
	assert.NotContains(t, output.String(), testPeer.User)
	assert.NotContains(t, output.String(), bookName)
	assert.True(t, b.capture.live(liveEvent(testGroup, testOwn, "M1", textMessage("hi"))))
	assert.Len(t, archived(t, b.capture.archive, testGroup), 1)
}

// A contact stored only under its hidden address is also known by its phone.
func TestPersonOfHiddenContactHasPhone(t *testing.T) {
	b := nameBridge(t, map[types.JID]types.ContactInfo{testPeerLID: {FullName: bookName}})
	b.capture.names.refresh(t.Context())
	assert.Equal(t, bookName, peopleOf(t, b)[testPeer.String()])
}
