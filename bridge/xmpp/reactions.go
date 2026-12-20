package bxmpp

import (
	"slices"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/xmppo/go-xmpp"
)

// chatTypeGroup is the XMPP message type of a multi-user chat room.
const chatTypeGroup = "groupchat"

// recordStanzaID remembers how a groupchat message is known on both sides.
// The server's stanza-id is what XEP-0461 replies and XEP-0444 reactions point
// at; the gateway knows messages from others by that same stanza-id, and our
// own echoed messages by the origin-id we sent them with.
func (b *Bxmpp) recordStanzaID(v xmpp.Chat) {
	stanzaID := v.StanzaID.ID
	if stanzaID == "" {
		return
	}

	known := stanzaID
	if rnick, _ := b.parseJID(v.Remote); rnick == b.GetString("Nick") && v.ID != "" {
		known = v.ID
	}

	b.stanzaIDs.Add(stanzaID, known)
	b.replyHeaders.Add(known, xmpp.Reply{ID: stanzaID, To: v.Remote})
}

// replyParent returns the gateway ID and quoted text of the message an XEP-0461
// <reply> points at, by its stanza-id; both are empty when there is no reply.
func (b *Bxmpp) replyParent(v xmpp.Chat) (string, string) {
	if v.Reply == nil {
		return "", ""
	}

	parentID, _ := b.stanzaIDs.Get(v.Reply.ID)

	return parentID, v.Reply.Quote
}

// sendReaction relays one reaction event as an XEP-0444 update. XEP-0444 replaces
// the sender's whole reaction set on each update, so the bot's current set for the
// target message is kept, and it changes only once the update has been sent.
func (b *Bxmpp) sendReaction(msg *config.Message) error {
	target, ok := b.replyHeaders.Get(msg.ID)
	if !ok {
		b.Log.Debugf("reaction to unknown message %s, not relayed", msg.ID)

		return nil
	}

	current, _ := b.botReactions.Get(target.ID)
	next := applyReaction(current, msg.Text, msg.Event == config.EventReactionAdd)

	if slices.Equal(current, next) {
		return nil
	}

	_, err := b.xc.Send(xmpp.Chat{
		Type:   chatTypeGroup,
		Remote: msg.Channel + "@" + b.GetString("Muc"),
		Reactions: &xmpp.Reactions{
			ID:        target.ID,
			Reactions: next,
		},
	})
	if err != nil {
		return err
	}

	b.botReactions.Add(target.ID, next)

	return nil
}

// relayReactions turns one user's XEP-0444 reaction set into add and remove
// events, comparing it with the set last seen from that user on that message.
func (b *Bxmpp) relayReactions(v xmpp.Chat, rnick, rchan, avatar string) {
	parentID, ok := b.stanzaIDs.Get(v.Reactions.ID)
	if !ok {
		b.Log.Debugf("reactions to unknown stanza %s, not relayed", v.Reactions.ID)

		return
	}

	key := v.Reactions.ID + "\x00" + v.Remote
	previous, _ := b.userReactions.Get(key)
	current := uniqueReactions(v.Reactions.Reactions)
	b.userReactions.Add(key, current)

	emit := func(emoji, event string) {
		b.Remote <- config.Message{
			Username: rnick,
			Text:     emoji,
			Channel:  rchan,
			Account:  b.Account,
			Avatar:   avatar,
			UserID:   v.Remote,
			ID:       parentID,
			Event:    event,
		}
	}

	for _, emoji := range current {
		if !slices.Contains(previous, emoji) {
			emit(emoji, config.EventReactionAdd)
		}
	}

	for _, emoji := range previous {
		if !slices.Contains(current, emoji) {
			emit(emoji, config.EventReactionRemove)
		}
	}
}

// applyReaction returns a new set with emoji added or removed.
func applyReaction(set []string, emoji string, add bool) []string {
	next := slices.Clone(set)
	idx := slices.Index(next, emoji)

	switch {
	case add && idx < 0:
		next = append(next, emoji)
	case !add && idx >= 0:
		next = slices.Delete(next, idx, idx+1)
	}

	return next
}

// uniqueReactions drops empty and repeated emoji, keeping their order.
func uniqueReactions(reactions []string) []string {
	unique := make([]string, 0, len(reactions))

	for _, emoji := range reactions {
		if emoji != "" && !slices.Contains(unique, emoji) {
			unique = append(unique, emoji)
		}
	}

	return unique
}
