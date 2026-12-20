package configgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	groupA = "g1@g.us"
	groupB = "g2@g.us"
	person = "p1@s.whatsapp.net"
)

func TestSelect(t *testing.T) {
	inventory := Inventory{
		Groups: []Chat{{JID: groupB, Name: "G2"}, {JID: groupA, Name: "G1"}},
		People: []Chat{{JID: person}, {JID: groupA}, {JID: ""}},
	}

	// Wildcard: everything, deduplicated, sorted.
	assert.Equal(t, []Chat{
		{JID: groupA, Name: "G1"},
		{JID: groupB, Name: "G2"},
		{JID: person},
	}, Select(inventory, Selection{}))

	// Allow restricts.
	assert.Equal(t, []Chat{{JID: person}}, Select(inventory, Selection{Allow: []string{person}}))

	// Deny wins over allow.
	assert.Empty(t, Select(inventory, Selection{
		Allow: []string{groupA},
		Deny:  []string{groupA},
	}))
}

func TestRender(t *testing.T) {
	chats := []Chat{{JID: "a@g.us", Name: "A"}, {JID: "b@g.us", Name: "B"}}

	block := Render(chats, "whatsapp.mine", "api.local")

	assert.Contains(t, block, BeginMarker)
	assert.Contains(t, block, EndMarker)
	assert.Contains(t, block, `name = "wa-a@g.us"`)
	assert.Contains(t, block, `name = "wa-b@g.us"`)
	assert.Contains(t, block, `account = "whatsapp.mine"`)
	assert.Contains(t, block, `account = "api.local"`)
	// The API channel is the JID itself, so it never shifts.
	assert.Contains(t, block, `channel = "a@g.us"`)
	assert.Contains(t, block, `channel = "b@g.us"`)

	// One gateway per chat.
	assert.Equal(t, 2, strings.Count(block, "[[gateway]]"))

	assert.Equal(t, BeginMarker+"\n"+EndMarker+"\n", Render(nil, "w", "a"))
}

func TestApplyReplacesOnlyTheMarkedBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "matterbridge.toml")

	original := "# keep this\n[whatsapp.mine]\nNumber=\"+55\"\n\n" + BeginMarker + "\nold\n" + EndMarker + "\n\n# keep that\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	block := Render([]Chat{{JID: "a@g.us"}}, "whatsapp.mine", "api.local")
	require.NoError(t, Apply(path, block))

	data, err := os.ReadFile(path) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)

	content := string(data)
	assert.Contains(t, content, "# keep this")
	assert.Contains(t, content, "# keep that")
	assert.Contains(t, content, `name = "wa-a@g.us"`)
	assert.NotContains(t, content, "\nold\n")

	// Applying the same block again changes nothing.
	require.NoError(t, Apply(path, block))

	again, err := os.ReadFile(path) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)
	assert.Equal(t, string(data), string(again))
}

func TestApplyAppendsWithoutMarkers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "matterbridge.toml")
	require.NoError(t, os.WriteFile(path, []byte("[general]\n"), 0o600))

	block := Render(nil, "whatsapp.mine", "api.local")
	require.NoError(t, Apply(path, block))

	data, err := os.ReadFile(path) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)
	assert.Contains(t, string(data), "[general]\n")
	assert.Contains(t, string(data), BeginMarker)
}

func TestSyncReportsChanges(t *testing.T) {
	dir := t.TempDir()
	inventoryPath := filepath.Join(dir, "inventory.json")
	configPath := filepath.Join(dir, "matterbridge.toml")

	require.NoError(t, os.WriteFile(inventoryPath, []byte(`{"groups":[{"jid":"a@g.us","name":"A"}]}`), 0o600))
	require.NoError(t, os.WriteFile(configPath, []byte("[general]\n"), 0o600))

	changed, err := Sync(inventoryPath, configPath, "", "whatsapp.mine", "api.local")
	require.NoError(t, err)
	assert.True(t, changed)

	// Same input: no rewrite.
	changed, err = Sync(inventoryPath, configPath, "", "whatsapp.mine", "api.local")
	require.NoError(t, err)
	assert.False(t, changed)

	// A new chat regenerates the block.
	require.NoError(t, os.WriteFile(inventoryPath, []byte(`{"groups":[{"jid":"a@g.us","name":"A"},{"jid":"b@g.us","name":"B"}]}`), 0o600))

	changed, err = Sync(inventoryPath, configPath, "", "whatsapp.mine", "api.local")
	require.NoError(t, err)
	assert.True(t, changed)

	data, err := os.ReadFile(configPath) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)
	assert.Contains(t, string(data), `name = "wa-b@g.us"`)
}
