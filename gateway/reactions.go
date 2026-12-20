package gateway

import (
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

// reactionState is what the gateway knows about one emoji on one message. Every
// destination shows a single reaction from the bot, however many people reacted.
type reactionState struct {
	// reactor (account and user) -> channel IDs they reacted in. One account can serve
	// several channels of a gateway, so a user can react in more than one of them.
	reactors map[string]map[string]bool
	bot      map[string]bool // channel ID -> whether the bot's reaction is there
}

func reactionStateKey(canonical, emoji string) string {
	return canonical + " " + emoji
}

func reactorKey(msg *config.Message) string {
	user := msg.UserID
	if user == "" {
		user = msg.Username
	}

	return msg.Account + " " + user
}

// recordReaction adds the reactor of an added reaction to the state, or removes the
// reactor of a removed one.
func (gw *Gateway) recordReaction(msg *config.Message) {
	state := gw.reactionStateOf(msg, true)
	if state == nil {
		return
	}

	reactor, channelID := reactorKey(msg), getChannelID(msg)

	if msg.Event == config.EventReactionAdd {
		if state.reactors[reactor] == nil {
			state.reactors[reactor] = make(map[string]bool)
		}

		state.reactors[reactor][channelID] = true

		return
	}

	delete(state.reactors[reactor], channelID)

	if len(state.reactors[reactor]) == 0 {
		delete(state.reactors, reactor)
	}
}

// reactionStateOf returns the state of the message and emoji a reaction refers to,
// creating it when asked to. It returns nil for unknown messages and custom emoji.
func (gw *Gateway) reactionStateOf(msg *config.Message, create bool) *reactionState {
	canonical := gw.FindCanonicalMsgID(msg.Protocol, msg.ID, getChannelID(msg))
	if canonical == "" || msg.Text == "" {
		return nil
	}

	key := reactionStateKey(canonical, msg.Text)

	state, ok := gw.reactions.Get(key)
	if !ok && create {
		state = &reactionState{reactors: make(map[string]map[string]bool), bot: make(map[string]bool)}
		gw.reactions.Add(key, state)
	}

	return state
}

// botWanted reports whether the bot's reaction belongs on the channel: when someone
// reacted somewhere else. People reacting in the channel itself are seen there already.
func (s *reactionState) botWanted(channelID string) bool {
	for _, channels := range s.reactors {
		for where := range channels {
			if where != channelID {
				return true
			}
		}
	}

	return false
}

// botPresent reports whether the bot's reaction is on the channel. When nothing is known,
// a removal assumes it is, so that removals after a restart still reach the bot's reaction.
func (s *reactionState) botPresent(channelID, event string) bool {
	present, known := s.bot[channelID]
	if !known {
		return event == config.EventReactionRemove
	}

	return present
}

// reactionEvent returns the event that brings the bot's reaction on the channel up to
// date, or "" when it already is.
func (s *reactionState) reactionEvent(channelID, event string) string {
	wanted := s.botWanted(channelID)
	if wanted == s.botPresent(channelID, event) {
		return ""
	}

	if wanted {
		return config.EventReactionAdd
	}

	return config.EventReactionRemove
}
