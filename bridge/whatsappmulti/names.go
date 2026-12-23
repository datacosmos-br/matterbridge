package bwhatsapp

import (
	"context"
	"errors"
	"maps"
	"sync"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// nameSource reads what the session store knows. It never uses the network.
type nameSource struct {
	contacts func(context.Context) (map[types.JID]types.ContactInfo, error)
	// phone returns the phone JID of a LID, empty when it is unknown.
	phone func(context.Context, types.JID) (types.JID, error)
}

// formerName is a name that a contact replaced by another.
type formerName struct {
	jid  types.JID
	name string
}

// nameWorker gives archived chats and people their names, apart from the
// messages. Every change only wakes it: it then compares all the names, so that
// the best source wins in whatever order the changes came.
type nameWorker struct {
	archive *archive.Archive
	log     *logrus.Entry
	source  nameSource
	wake    chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}

	// lock guards the fields below, which event handlers write.
	lock sync.Mutex
	// groups has the newest known name of each joined group.
	groups map[types.JID]types.GroupName
	// chats has the direct chats that got a message since the start.
	chats map[types.JID]bool
	// written has the names of people in the archive.
	written map[types.JID]string
	// former has the names that a chat may still have and must lose.
	former map[formerName]bool
}

func newNameWorker(a *archive.Archive, log *logrus.Entry) *nameWorker {
	return &nameWorker{ //nolint:exhaustruct_v5
		archive: a, log: log, wake: make(chan struct{}, 1),
		groups: map[types.JID]types.GroupName{}, chats: map[types.JID]bool{},
		written: map[types.JID]string{}, former: map[formerName]bool{},
	}
}

func (n *nameWorker) start() {
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel, n.done = cancel, make(chan struct{})

	n.notify()

	go func() {
		defer close(n.done)

		for {
			select {
			case <-ctx.Done():
				return
			case <-n.wake:
				n.refresh(ctx)
			}
		}
	}()
}

func (n *nameWorker) stop() {
	if n.cancel == nil {
		return
	}

	n.cancel()
	<-n.done
}

func (n *nameWorker) notify() {
	select {
	case n.wake <- struct{}{}:
	default: // the next refresh sees this change too
	}
}

// group records the name of a joined group unless a newer one is known.
func (n *nameWorker) group(jid types.JID, name types.GroupName) {
	n.lock.Lock()
	defer n.lock.Unlock()

	if name.Name != "" && !name.NameSetAt.Before(n.groups[jid].NameSetAt) {
		n.groups[jid] = name
	}

	n.notify()
}

// chat names a direct chat that its first message created.
func (n *nameWorker) chat(jid types.JID) {
	n.lock.Lock()
	defer n.lock.Unlock()

	if !n.chats[jid] {
		n.chats[jid] = true
		n.notify()
	}
}

// renamed records that old is no longer the name of a contact.
func (n *nameWorker) renamed(jid types.JID, old string) {
	n.lock.Lock()
	defer n.lock.Unlock()

	n.former[formerName{jid: jid.ToNonAD(), name: old}] = true
	n.notify()
}

// indexed makes all names be written again, as history has push names and old
// group names that replaced better ones.
func (n *nameWorker) indexed() {
	n.lock.Lock()
	defer n.lock.Unlock()

	n.written = map[types.JID]string{}
	n.notify()
}

// event follows a change of a name. The session store already has the new one.
func (c *capture) event(evt any) {
	if c == nil {
		return
	}

	switch e := evt.(type) {
	case *events.GroupInfo:
		if e.Name != nil {
			c.names.group(e.JID, *e.Name)
		}
	case *events.JoinedGroup:
		c.names.group(e.JID, e.GroupName)
	case *events.Contact:
		c.names.notify()
	case *events.PushName:
		c.names.renamed(e.JID, e.OldPushName)
	case *events.BusinessName:
		c.names.renamed(e.JID, e.OldBusinessName)
	}
}

// refresh writes the names that the archive does not have yet. One that fails
// is tried again on the next change.
func (n *nameWorker) refresh(ctx context.Context) {
	n.lock.Lock()
	groups, written, former := maps.Clone(n.groups), n.written, maps.Clone(n.former)
	n.lock.Unlock()

	contacts, contactsErr := n.source.contacts(ctx)
	chats, chatsErr := n.archive.ListChats(ctx, archive.Classes{archive.ClassWork, archive.ClassPersonal, archive.ClassReview})

	// Without the known names a worse one could replace a better one.
	err := errors.Join(contactsErr, chatsErr)
	if err != nil {
		if ctx.Err() == nil {
			n.log.Errorf("Failed to read the names of chats: %v", err)
		}

		return
	}

	round := nameRound{names: n, people: map[types.JID]types.ContactInfo{}, former: map[formerName]bool{}} //nolint:exhaustruct_v5
	round.merge(ctx, contacts)

	for old := range former {
		round.former[formerName{jid: n.person(ctx, old.jid), name: old.name}] = true
	}

	round.writeGroups(ctx, groups, chats)
	round.writeChats(ctx, chats)
	round.writePeople(ctx, contacts, written)

	if round.failed > 0 {
		n.log.Errorf("Failed to archive %d names: %v", round.failed, round.cause)
	}
}

// person returns the phone JID of an address, or the address without one.
func (n *nameWorker) person(ctx context.Context, jid types.JID) types.JID {
	if jid.Server != types.HiddenUserServer {
		return jid
	}

	phone, err := n.source.phone(ctx, jid)
	if err != nil || phone.IsEmpty() {
		return jid
	}

	return phone.ToNonAD()
}

// nameRound is one comparison of all the names.
type nameRound struct {
	names *nameWorker
	// people has what is known of each person under all the addresses.
	people map[types.JID]types.ContactInfo
	former map[formerName]bool
	failed int
	cause  error
}

// merge joins what is known of a person under the phone and the LID, as the
// address book may have only one of them.
func (r *nameRound) merge(ctx context.Context, contacts map[types.JID]types.ContactInfo) {
	for jid, contact := range contacts {
		if jid.Server != types.HiddenUserServer {
			r.people[jid] = contact
		}
	}

	for jid, contact := range contacts {
		if jid.Server != types.HiddenUserServer {
			continue
		}

		person := r.names.person(ctx, jid)
		known := r.people[person]

		if known.FullName == "" {
			known.FullName = contact.FullName
		}

		if known.FirstName == "" {
			known.FirstName = contact.FirstName
		}

		if known.BusinessName == "" {
			known.BusinessName = contact.BusinessName
		}

		if known.PushName == "" {
			known.PushName = contact.PushName
		}

		r.people[person] = known
	}
}

// wrote counts a failure and keeps its cause without the address, which the
// archive adds and is a phone number.
func (r *nameRound) wrote(err error) bool {
	if err == nil {
		return true
	}

	r.failed++

	if r.cause == nil {
		r.cause = errors.Unwrap(err)
	}

	return false
}

func (r *nameRound) writeGroups(ctx context.Context, groups map[types.JID]types.GroupName, chats []archive.Chat) {
	known := make(map[string]string, len(chats))
	for _, chat := range chats {
		known[chat.JID] = chat.Name
	}

	for jid, group := range groups {
		if ctx.Err() == nil && known[jid.String()] != group.Name {
			// Stopping waits for one write instead of interrupting it.
			r.wrote(r.names.archive.UpsertChat(context.WithoutCancel(ctx), jid.String(), group.Name, archive.ChatGroup))
		}
	}
}

// writeChats names the direct chats of the archive, and creates none.
func (r *nameRound) writeChats(ctx context.Context, chats []archive.Chat) {
	for _, chat := range chats {
		jid, err := types.ParseJID(chat.JID)
		if err != nil || chat.Kind != archive.ChatDirect || ctx.Err() != nil {
			continue
		}

		person := r.names.person(ctx, jid)

		name := contactName(r.people[person])
		if name != "" && name != chat.Name && r.replaces(person, chat.Name) {
			r.wrote(r.names.archive.UpsertChat(context.WithoutCancel(ctx), chat.JID, name, chat.Kind))
		}
	}
}

// replaces reports whether the best name of a person may replace the name of the
// chat. History names chats from the address book of the phone, so only a name
// known to be of a contact yields to one that is not of the address book.
func (r *nameRound) replaces(person types.JID, name string) bool {
	contact := r.people[person]

	return contact.FullName != "" || name == "" || name == contact.PushName || name == contact.BusinessName ||
		r.former[formerName{jid: person, name: name}]
}

func (r *nameRound) writePeople(ctx context.Context, contacts map[types.JID]types.ContactInfo, written map[types.JID]string) {
	// The session store may know a person only under the hidden address.
	names := make(map[types.JID]string, len(contacts))

	for contact := range contacts {
		person := r.names.person(ctx, contact)
		names[person] = contactName(r.people[person])
		names[contact] = names[person]
	}

	for jid, name := range names {
		if name == "" || name == written[jid] || chatKind(jid) != archive.ChatDirect || ctx.Err() != nil {
			continue
		}

		if r.wrote(r.names.archive.UpsertPerson(context.WithoutCancel(ctx), archive.Person{ //nolint:exhaustruct_v5
			JID: jid.ToNonAD().String(), Name: name,
		})) {
			written[jid] = name
		}
	}
}
