// Package configgen expands a chat inventory into per-chat gateways for the
// matterbridge configuration.
package configgen

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// BeginMarker and EndMarker delimit the generated gateway block.
	BeginMarker = "# BEGIN matterbridge-configgen (generated; do not edit)"
	EndMarker   = "# END matterbridge-configgen"
)

// Chat is one chat of the inventory.
type Chat struct {
	JID  string `json:"jid"`
	Name string `json:"name"`
}

// Inventory is the chat snapshot written by the WhatsApp bridge.
type Inventory struct {
	Groups []Chat `json:"groups"`
	People []Chat `json:"people"`
}

// Selection restricts the relayed chats. An empty Allow means every chat;
// Deny always wins.
type Selection struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
}

// ReadInventory reads the JSON inventory at path.
func ReadInventory(path string) (Inventory, error) {
	var inventory Inventory

	data, err := os.ReadFile(path) //nolint:gosec // path is operator configuration
	if err != nil {
		return inventory, fmt.Errorf("read inventory %s: %w", path, err)
	}

	err = json.Unmarshal(data, &inventory)
	if err != nil {
		return inventory, fmt.Errorf("decode inventory %s: %w", path, err)
	}

	return inventory, nil
}

// ReadSelection reads the JSON selection at path. An empty path is the
// wildcard selection.
func ReadSelection(path string) (Selection, error) {
	var selection Selection

	if path == "" {
		return selection, nil
	}

	data, err := os.ReadFile(path) //nolint:gosec // path is operator configuration
	if err != nil {
		return selection, fmt.Errorf("read selection %s: %w", path, err)
	}

	err = json.Unmarshal(data, &selection)
	if err != nil {
		return selection, fmt.Errorf("decode selection %s: %w", path, err)
	}

	return selection, nil
}

// Select returns the chats to relay, sorted by JID: every group and person
// when Allow is empty, only the allowed JIDs otherwise; denied JIDs are always
// dropped and duplicates are removed.
func Select(inventory Inventory, selection Selection) []Chat {
	allow := jidSet(selection.Allow)
	deny := jidSet(selection.Deny)
	seen := make(map[string]bool, len(inventory.Groups)+len(inventory.People))

	chats := make([]Chat, 0, len(inventory.Groups)+len(inventory.People))

	for _, chat := range append(append([]Chat{}, inventory.Groups...), inventory.People...) {
		if chat.JID == "" || seen[chat.JID] {
			continue
		}

		seen[chat.JID] = true

		if deny[chat.JID] {
			continue
		}

		if len(allow) != 0 && !allow[chat.JID] {
			continue
		}

		chats = append(chats, chat)
	}

	sort.Slice(chats, func(i, j int) bool { return chats[i].JID < chats[j].JID })

	return chats
}

// jidSet turns a JID list into a set.
func jidSet(jids []string) map[string]bool {
	set := make(map[string]bool, len(jids))
	for _, jid := range jids {
		set[jid] = true
	}

	return set
}

// Render returns the marked gateway block: one gateway per chat, each pairing
// the WhatsApp chat with the API channel of the same JID. The JID (not a
// positional index) names the API channel so that adding a chat never remaps
// the destination of the others.
func Render(chats []Chat, whatsappAccount, apiAccount string) string {
	var block strings.Builder

	block.WriteString(BeginMarker + "\n")

	for _, chat := range chats {
		fmt.Fprintf(&block, `
[[gateway]]
name = %q
enable = true
  [[gateway.inout]]
  account = %q
  channel = %q
  [[gateway.inout]]
  account = %q
  channel = %q
`, "wa-"+chat.JID, whatsappAccount, chat.JID, apiAccount, chat.JID)
	}

	block.WriteString(EndMarker + "\n")

	return block.String()
}

// Apply replaces the marked block in the config at path with block, keeping
// the rest of the file, and writes it atomically (mode 0600).
func Apply(path, block string) error {
	content, err := os.ReadFile(path) //nolint:gosec // path is operator configuration
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read config %s: %w", path, err)
	}

	return writeAtomic(path, []byte(replaceBlock(string(content), block)))
}

// replaceBlock returns content with the marked block replaced, or the block
// appended when the markers are absent.
func replaceBlock(content, block string) string {
	begin := strings.Index(content, BeginMarker)
	end := strings.Index(content, EndMarker)

	if begin == -1 || end == -1 || end < begin {
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}

		if content != "" {
			content += "\n"
		}

		return content + block
	}

	after := end + len(EndMarker)
	if after < len(content) && content[after] == '\n' {
		after++
	}

	return content[:begin] + block + content[after:]
}

// Sync regenerates the marked block in configPath from the inventory and the
// selection. It reports whether the config changed.
func Sync(inventoryPath, configPath, selectionPath, whatsappAccount, apiAccount string) (bool, error) {
	inventory, err := ReadInventory(inventoryPath)
	if err != nil {
		return false, err
	}

	selection, err := ReadSelection(selectionPath)
	if err != nil {
		return false, err
	}

	block := Render(Select(inventory, selection), whatsappAccount, apiAccount)

	content, err := os.ReadFile(configPath) //nolint:gosec // path is operator configuration
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read config %s: %w", configPath, err)
	}

	next := replaceBlock(string(content), block)
	if next == string(content) {
		return false, nil
	}

	err = writeAtomic(configPath, []byte(next))
	if err != nil {
		return false, err
	}

	return true, nil
}

// writeAtomic writes data to path through a temporary file in the same
// directory (mode 0600) and renames it over the target.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)

	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".configgen-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}

	tmpName := tmp.Name()

	defer func() { _ = os.Remove(tmpName) }()

	_, err = tmp.Write(data)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary file: %w", err)
	}

	err = tmp.Chmod(0o600)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temporary file: %w", err)
	}

	err = tmp.Close()
	if err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}

	err = os.Rename(tmpName, path)
	if err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}

	return nil
}
