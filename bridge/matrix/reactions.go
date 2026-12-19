package bmatrix

import (
	"context"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	mautrix "maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// receivedReaction is a reaction someone made in Matrix. It is kept because Matrix removes
// a reaction by redacting its event, and the redaction only names that event.
type receivedReaction struct {
	target  id.EventID
	key     string
	sender  id.UserID
	channel string
}

func (b *Bmatrix) handleReactionEvent(ctx context.Context, ev *event.Event) {
	b.Log.Debugf("== Receiving reaction event: %#v", ev)

	// The bot's own reactions are the ones bridged from elsewhere.
	if ev.Sender == b.UserID {
		return
	}

	b.RLock()
	channel, ok := b.RoomMap[ev.RoomID]
	b.RUnlock()

	if !ok {
		b.Log.Debugf("Unknown room %s", ev.RoomID)
		return
	}

	content := ev.Content.AsReaction()

	target, key := content.RelatesTo.GetAnnotationID(), content.RelatesTo.GetAnnotationKey()
	if target == "" || key == "" {
		return
	}

	r := receivedReaction{target: target, key: key, sender: ev.Sender, channel: channel}
	b.reactionsIn.Add(ev.ID, r)

	b.Remote <- b.reactionMessage(config.EventReactionAdd, r)
}

// handleReactionRedaction bridges the redaction of a reaction as its removal. It returns
// false when the redaction must be bridged as the deletion of a message.
func (b *Bmatrix) handleReactionRedaction(ctx context.Context, ev *event.Event, channel string) bool {
	r, ok := b.reactionsIn.Get(ev.Redacts)
	if ok {
		b.reactionsIn.Remove(ev.Redacts)

		b.Remote <- b.reactionMessage(config.EventReactionRemove, r)

		return true
	}

	// The reaction may predate the bridge or have left the cache: ask the homeserver what
	// was redacted.
	var redacted *event.Event

	err := b.retry(func() error {
		var err error

		redacted, err = b.mc.GetEvent(ctx, ev.RoomID, ev.Redacts)

		return err
	})
	if err != nil {
		// An unidentified event stays a message deletion, so that deletes are never lost.
		b.Log.Debugf("Can't fetch redacted event %s: %s", ev.Redacts, err)
		return false
	}

	// Encrypted events stay message deletions: their content can't be read any more.
	if redacted.Type.Type != event.EventReaction.Type {
		return false
	}

	if redacted.Sender == b.UserID {
		return true
	}

	err = redacted.Content.ParseRaw(event.EventReaction)
	if err != nil {
		b.Log.Debugf("Can't parse redacted reaction %s: %s", ev.Redacts, err)
		return true
	}

	content := redacted.Content.AsReaction()

	target, key := content.RelatesTo.GetAnnotationID(), content.RelatesTo.GetAnnotationKey()
	if target == "" || key == "" {
		b.Log.Debugf("Can't remove reaction %s: the homeserver already stripped its content", ev.Redacts)
		return true
	}

	r = receivedReaction{target: target, key: key, sender: redacted.Sender, channel: channel}

	b.Remote <- b.reactionMessage(config.EventReactionRemove, r)

	return true
}

func (b *Bmatrix) reactionMessage(eventType string, r receivedReaction) config.Message {
	var rmsg config.Message

	rmsg.Account, rmsg.Event, rmsg.Channel = b.Account, eventType, r.channel
	rmsg.ID, rmsg.UserID, rmsg.Text = r.target.String(), r.sender.String(), r.key

	return rmsg
}

func sentReactionKey(roomID id.RoomID, target, emoji string) string {
	return roomID.String() + " " + target + " " + emoji
}

// sendReaction adds the bot's reaction, or redacts it to remove it.
func (b *Bmatrix) sendReaction(msg *config.Message, roomID id.RoomID) error {
	key := sentReactionKey(roomID, msg.ID, msg.Text)

	if msg.Event == config.EventReactionAdd {
		var resp *mautrix.RespSendEvent

		err := b.retry(func() error {
			var err error

			// Matrix clients use the fully qualified emoji as the key.
			resp, err = b.mc.SendReaction(context.TODO(), roomID, id.EventID(msg.ID), helper.QualifyEmoji(msg.Text))

			return err
		})
		if err != nil {
			return err
		}

		b.reactionsOut.Add(key, resp.EventID)

		return nil
	}

	reactionID, ok := b.reactionsOut.Get(key)
	if !ok {
		// The reaction was sent before the bridge started or has left the cache: ask the
		// homeserver for it.
		reactionID, ok = b.findSentReaction(context.TODO(), roomID, id.EventID(msg.ID), helper.QualifyEmoji(msg.Text))
		if !ok {
			return nil
		}
	}

	err := b.retry(func() error {
		_, err := b.mc.RedactEvent(context.TODO(), roomID, reactionID)

		return err
	})
	if err != nil {
		return err
	}

	b.reactionsOut.Remove(key)

	return nil
}

// findSentReaction looks up on the homeserver the bot's annotation of target with the
// given key. It reports false when the annotation is not found or can't be fetched.
func (b *Bmatrix) findSentReaction(ctx context.Context, roomID id.RoomID, target id.EventID, key string) (id.EventID, bool) {
	req := mautrix.ReqGetRelations{RelationType: event.RelAnnotation, EventType: event.EventReaction}

	for {
		resp, err := b.mc.GetRelations(ctx, roomID, target, &req)
		if err != nil {
			b.Log.Warnf("Can't remove %s from %s: can't fetch its reactions: %s", key, target, err)
			return "", false
		}

		for _, ev := range resp.Chunk {
			if ev.Sender != b.UserID || ev.Content.ParseRaw(event.EventReaction) != nil {
				continue
			}

			if ev.Content.AsReaction().RelatesTo.GetAnnotationKey() == key {
				return ev.ID, true
			}
		}

		if resp.NextBatch == "" {
			b.Log.Debugf("Can't remove %s from %s: the homeserver has no such reaction by the bridge", key, target)
			return "", false
		}

		req.From = resp.NextBatch
	}
}
