package bwhatsapp

import (
	"context"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// handleReaction forwards a reaction. WhatsApp allows one reaction per person and message:
// a new emoji replaces the old one without removing it, and an empty one removes it. So the
// bridge remembers each person's reaction to send the removal the gateway expects.
func (b *Bwhatsapp) handleReaction(message *events.Message) {
	if !b.GetBool("Reactions") {
		return
	}

	reaction := message.Message.GetReactionMessage()

	targetID, err := getReactionParentID(reaction.GetKey(), message.Info, *b.wc.Store.ID)
	if err != nil {
		b.Log.Debugf("Ignoring reaction %s from %s in %s: %v", message.Info.ID, message.Info.Sender, message.Info.Chat, err)
		return
	}

	var rmsg config.Message

	rmsg.Account, rmsg.Protocol, rmsg.Channel = b.Account, b.Protocol, message.Info.Chat.String()
	rmsg.ID, rmsg.UserID = targetID, message.Info.Sender.String()

	reactorKey := rmsg.ID + " " + rmsg.UserID

	if previous, ok := b.reactions.Get(reactorKey); ok && previous != reaction.GetText() {
		rmsg.Event, rmsg.Text = config.EventReactionRemove, previous
		b.Remote <- rmsg
	}

	if reaction.GetText() == "" {
		b.reactions.Remove(reactorKey)
		return
	}

	b.reactions.Add(reactorKey, reaction.GetText())

	rmsg.Event, rmsg.Text = config.EventReactionAdd, reaction.GetText()
	b.Remote <- rmsg
}

// sendReaction shows the reaction the gateway wants most recently on the message, as the
// bot can only have one there.
func (b *Bwhatsapp) sendReaction(msg *config.Message, target *Replyable) error {
	shown, changed, commit := b.botReactions.Plan(msg.ID, msg.Text, msg.Event == config.EventReactionAdd)
	if !changed {
		return nil
	}

	if shown != "" {
		shown = helper.QualifyEmoji(shown)
	}

	chat, err := types.ParseJID(msg.Channel)
	if err != nil {
		return err
	}

	reaction := b.wc.BuildReaction(chat, target.Sender, target.MessageID, shown)

	var extra whatsmeow.SendRequestExtra

	_, err = b.wc.SendMessage(context.Background(), chat, reaction, extra)
	if err != nil {
		return err
	}

	commit()

	return nil
}
