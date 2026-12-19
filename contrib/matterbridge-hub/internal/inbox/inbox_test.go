package inbox_test

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/inbox"
	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
)

func TestRecentKeepsTheNewestWithinCapacity(t *testing.T) {
	box := inbox.New(3)

	for _, id := range []string{"1", "2", "3", "4", "5"} {
		box.Add(mbapi.Message{ID: id, Gateway: "gw"})
	}

	got := box.Recent("", 10)

	if len(got) != 3 || got[0].ID != "3" || got[1].ID != "4" || got[2].ID != "5" {
		t.Fatalf("Recent = %v, want 3, 4, 5", got)
	}
}
