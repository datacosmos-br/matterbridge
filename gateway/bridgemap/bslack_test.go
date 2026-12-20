//go:build !noslack

package bridgemap

import "testing"

func TestSlackLegacyReactionSupport(t *testing.T) {
	// The legacy factory reuses the slack bridge, so it must advertise the same capability.
	for _, protocol := range []string{"slack", "slack-legacy"} {
		if _, ok := FullMap[protocol]; !ok {
			t.Fatalf("%s is not registered", protocol)
		}

		if _, ok := ReactionSupport[protocol]; !ok {
			t.Errorf("%s does not advertise reaction support", protocol)
		}
	}
}
