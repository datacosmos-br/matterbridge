package bwhatsapp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// Inventory is the durable snapshot of the chats the session knows. It is
// written on every connection when InventoryFile is configured and is the
// source for the wildcard or allow/deny selection of relayed chats.
type Inventory struct {
	UpdatedAt time.Time       `json:"updated_at"`
	Groups    []InventoryChat `json:"groups"`
	People    []InventoryChat `json:"people"`
}

// InventoryChat is one chat in the inventory.
type InventoryChat struct {
	JID  string `json:"jid"`
	Name string `json:"name"`
}

// contactName returns the best display name of a contact: the full or first name
// of the address book, the business name and then the push name.
func contactName(contact types.ContactInfo) string {
	for _, name := range []string{contact.FullName, contact.FirstName, contact.BusinessName, contact.PushName} {
		if name != "" {
			return name
		}
	}

	return ""
}

// newInventory collects the joined groups and the one-to-one contacts,
// sorted by JID. Counts are len(Groups) and len(People); they are not stored
// twice.
func newInventory(groups []*types.GroupInfo, contacts map[types.JID]types.ContactInfo) Inventory {
	inventory := Inventory{
		UpdatedAt: time.Now().UTC(),
		Groups:    make([]InventoryChat, 0, len(groups)),
		People:    make([]InventoryChat, 0, len(contacts)),
	}

	for _, group := range groups {
		inventory.Groups = append(inventory.Groups, InventoryChat{JID: group.JID.String(), Name: group.Name})
	}

	for jid, contact := range contacts {
		// Groups are not people, and the status feed is not a chat.
		if isGroupJid(jid.String()) || jid == types.StatusBroadcastJID {
			continue
		}

		inventory.People = append(inventory.People, InventoryChat{JID: jid.String(), Name: contactName(contact)})
	}

	sort.Slice(inventory.Groups, func(i, j int) bool { return inventory.Groups[i].JID < inventory.Groups[j].JID })
	sort.Slice(inventory.People, func(i, j int) bool { return inventory.People[i].JID < inventory.People[j].JID })

	return inventory
}

// writeInventory stores the joined groups and the one-to-one contacts in path
// as JSON (mode 0600), replacing the previous snapshot atomically.
func writeInventory(path string, groups []*types.GroupInfo, contacts map[types.JID]types.ContactInfo) (Inventory, error) {
	inventory := newInventory(groups, contacts)

	data, err := json.MarshalIndent(inventory, "", "  ")
	if err != nil {
		return Inventory{}, fmt.Errorf("encode inventory: %w", err)
	}

	dir := filepath.Dir(path)

	err = os.MkdirAll(dir, 0o700)
	if err != nil {
		return Inventory{}, fmt.Errorf("create inventory directory %s: %w", dir, err)
	}

	err = writeFileAtomic(path, data)
	if err != nil {
		return Inventory{}, fmt.Errorf("write inventory: %w", err)
	}

	return inventory, nil
}
