package gateway

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	optOutTestText = "hello"
	optOutTestUser = "alice"
)

func newOptOutMessage() config.Message {
	return config.Message{
		Text:     optOutTestText,
		Username: optOutTestUser,
		UserID:   "u1",
		Avatar:   "https://example.invalid/a.png",
		Account:  "irc.test",
		Extra: map[string][]any{"file": {
			config.FileInfo{Name: "a.png", Comment: "look"},
			config.FileInfo{Name: "b.png"},
		}},
	}
}

func TestUserStorePersistsStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "users.sqlite")

	store, err := openUserStore(path)
	if err != nil {
		t.Fatal(err)
	}

	status, err := store.status("irc.test", "u1")
	if err != nil || status != OptIn {
		t.Fatalf("unknown user: got %v, %v; want OptIn", status, err)
	}

	for _, want := range []OptOutStatus{OptOut, OptOutMediaOnly, OptIn} {
		err = store.setStatus("irc.test", "u1", want)
		if err != nil {
			t.Fatal(err)
		}

		status, err = store.status("irc.test", "u1")
		if err != nil || status != want {
			t.Fatalf("got %v, %v; want %v", status, err, want)
		}
	}

	err = store.setStatus("irc.test", "u1", OptOut)
	if err != nil {
		t.Fatal(err)
	}

	err = store.db.Close()
	if err != nil {
		t.Fatal(err)
	}

	store, err = openUserStore(path)
	if err != nil {
		t.Fatal(err)
	}

	status, err = store.status("irc.test", "u1")
	if err != nil || status != OptOut {
		t.Fatalf("after reopen: got %v, %v; want OptOut", status, err)
	}

	status, err = store.status("discord.test", "u1")
	if err != nil || status != OptIn {
		t.Fatalf("other account: got %v, %v; want OptIn", status, err)
	}
}

func TestRedactMessage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   OptOutStatus
		text     string
		username string
		avatar   bool
		files    int
	}{
		{"opt-in", OptIn, optOutTestText, optOutTestUser, true, 2},
		{"opt-out", OptOut, "Redacted Text\nRedacted 2 Attachment(s)", optOutUsername, false, 0},
		{"opt-out media", OptOutMediaOnly, optOutTestText + "\nlook\nRedacted 2 Attachment(s)", optOutTestUser, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := newOptOutMessage()
			redactMessage(&msg, tc.status)

			if msg.Text != tc.text {
				t.Errorf("text: got %q, want %q", msg.Text, tc.text)
			}

			if msg.Username != tc.username {
				t.Errorf("username: got %q, want %q", msg.Username, tc.username)
			}

			if (msg.Avatar != "") != tc.avatar {
				t.Errorf("avatar kept: got %v, want %v", msg.Avatar != "", tc.avatar)
			}

			if len(msg.Extra["file"]) != tc.files {
				t.Errorf("files: got %d, want %d", len(msg.Extra["file"]), tc.files)
			}
		})
	}
}

func TestHandleUserPreferencesRedactsOptedOut(t *testing.T) {
	store, err := openUserStore(filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	err = store.setStatus("irc.test", "u1", OptOut)
	if err != nil {
		t.Fatal(err)
	}

	r := &Router{userStore: store}

	msg := newOptOutMessage()
	if r.handleUserPreferences(&msg) {
		t.Fatal("message of an opted-out user must be relayed redacted, not dropped")
	}

	if msg.Username != optOutUsername || msg.Text != "Redacted Text\nRedacted 2 Attachment(s)" {
		t.Fatalf("not redacted: %+v", msg)
	}
}

func TestHandleUserPreferencesWithoutStore(t *testing.T) {
	r := &Router{}

	for _, text := range []string{cmdOptIn, cmdOptOut, cmdOptOutMedia, "hello"} {
		msg := newOptOutMessage()
		msg.Text = text
		want := newOptOutMessage()
		want.Text = text

		if r.handleUserPreferences(&msg) {
			t.Errorf("%q intercepted without UserStorePath", text)
		}

		if !reflect.DeepEqual(msg, want) {
			t.Errorf("%q changed without UserStorePath: %+v", text, msg)
		}
	}
}
