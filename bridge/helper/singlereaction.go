package helper

import (
	"slices"

	lru "github.com/hashicorp/golang-lru/v2"
)

// SingleReaction tracks the reactions the gateway wants on messages, for platforms where
// the bot can only show one reaction per message. The newest wanted emoji is shown, and
// removing it brings back the one wanted before it.
type SingleReaction struct {
	wanted *lru.Cache[string, []string] // message ID -> wanted emoji, oldest first
}

// NewSingleReaction remembers the reactions on up to size messages.
func NewSingleReaction(size int) *SingleReaction {
	wanted, _ := lru.New[string, []string](size)

	return &SingleReaction{wanted: wanted}
}

// Update records that the emoji should be added to or removed from the message. It returns
// the emoji the bot should now show there ("" for none) and whether that is a change.
func (s *SingleReaction) Update(messageID, emoji string, add bool) (string, bool) {
	shown, changed, commit := s.Plan(messageID, emoji, add)
	commit()

	return shown, changed
}

// Plan is Update without recording: it returns what Update would, plus a commit function
// that records the change. Commit only once the reaction has actually been shown, so that
// a failed send leaves the tracked state untouched.
func (s *SingleReaction) Plan(messageID, emoji string, add bool) (string, bool, func()) {
	wanted, known := s.wanted.Get(messageID)
	shown := last(wanted)

	wanted = slices.DeleteFunc(slices.Clone(wanted), func(e string) bool { return e == emoji })
	if add {
		wanted = append(wanted, emoji)
	}

	// Nothing known about the message, for example after a restart: a removal still
	// removes the bot's reaction, but there is nothing worth remembering.
	if !known && !add {
		return "", true, func() {}
	}

	return last(wanted), last(wanted) != shown, func() { s.wanted.Add(messageID, wanted) }
}

func last(emoji []string) string {
	if len(emoji) == 0 {
		return ""
	}

	return emoji[len(emoji)-1]
}
