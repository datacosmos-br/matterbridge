package bwhatsapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow/types"
)

func TestWriteInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "inventory.json")

	groups := []*types.GroupInfo{
		{JID: testGroup, GroupName: types.GroupName{Name: testGroupName}},
		{JID: types.NewJID("120363000000000002", types.GroupServer), GroupName: types.GroupName{Name: "Outro"}},
	}
	contacts := map[types.JID]types.ContactInfo{
		testPeer:                 {FirstName: "Ana", FullName: "Ana Souza"},
		testGroup:                {FullName: testGroupName},
		types.StatusBroadcastJID: {FullName: "Status"},
	}

	inventory, err := writeInventory(path, groups, contacts)
	require.NoError(t, err)
	assert.Len(t, inventory.Groups, 2)
	assert.Len(t, inventory.People, 1)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	data, err := os.ReadFile(path) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)

	var stored Inventory
	require.NoError(t, json.Unmarshal(data, &stored))
	assert.Len(t, stored.Groups, 2)
	require.Len(t, stored.People, 1)
	assert.Equal(t, testPeer.String(), stored.People[0].JID)
	assert.Equal(t, "Ana Souza", stored.People[0].Name)

	// A new snapshot replaces the previous one atomically.
	inventory, err = writeInventory(path, groups[:1], nil)
	require.NoError(t, err)
	assert.Len(t, inventory.Groups, 1)
	assert.Empty(t, inventory.People)

	// An unwritable path is an error, not a silent skip.
	blocked := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocked, []byte("x"), 0o600))

	_, err = writeInventory(filepath.Join(blocked, "inventory.json"), nil, nil)
	require.Error(t, err)
}

func TestContactName(t *testing.T) {
	assert.Equal(t, "Full", contactName(types.ContactInfo{FullName: "Full", PushName: "Push"}))
	assert.Equal(t, "First", contactName(types.ContactInfo{PushName: "Push", FirstName: "First"}))
	assert.Equal(t, "First", contactName(types.ContactInfo{FirstName: "First"}))
	assert.Equal(t, "Biz", contactName(types.ContactInfo{BusinessName: "Biz"}))
	assert.Empty(t, contactName(types.ContactInfo{}))
}
