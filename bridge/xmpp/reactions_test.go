package bxmpp

import (
	"slices"
	"testing"
)

func TestApplyReaction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		set   []string
		emoji string
		add   bool
		want  []string
	}{
		{"add to empty", nil, "👍", true, []string{"👍"}},
		{"add keeps existing", []string{"👍"}, "🎉", true, []string{"👍", "🎉"}},
		{"add twice is one", []string{"👍"}, "👍", true, []string{"👍"}},
		{"remove present", []string{"👍", "🎉"}, "👍", false, []string{"🎉"}},
		{"remove absent", []string{"🎉"}, "👍", false, []string{"🎉"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := slices.Clone(tc.set)
			got := applyReaction(tc.set, tc.emoji, tc.add)

			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}

			if !slices.Equal(tc.set, before) {
				t.Fatalf("input changed to %q; the bot's recorded set must stay intact until the send succeeds", tc.set)
			}
		})
	}
}

func TestUniqueReactions(t *testing.T) {
	t.Parallel()

	got := uniqueReactions([]string{"👍", "", "🎉", "👍"})
	if want := []string{"👍", "🎉"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
