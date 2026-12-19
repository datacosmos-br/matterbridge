package birc

import (
	"io"
	"slices"
	"testing"

	"github.com/lrstanley/girc"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
)

func TestFormatJoinLeaveText(t *testing.T) {
	src := func(name, ident, host string) *girc.Source {
		return &girc.Source{Name: name, Ident: ident, Host: host}
	}

	cases := []struct {
		name    string
		event   girc.Event
		verbose bool
		want    string
	}{
		{
			name:  "join",
			event: girc.Event{Source: src("alice", "alice", "host"), Command: "JOIN", Params: []string{"#chan"}},
			want:  "alice joins",
		},
		{
			name:  "part",
			event: girc.Event{Source: src("alice", "alice", "host"), Command: "PART", Params: []string{"#chan"}},
			want:  "alice parts",
		},
		{
			name:  "quit",
			event: girc.Event{Source: src("alice", "alice", "host"), Command: "QUIT", Params: []string{"Bye"}},
			want:  "alice quits",
		},
		{
			name:  "kick with reason",
			event: girc.Event{Source: src("vjt", "vjt", "host"), Command: "KICK", Params: []string{"#chan", "alice", "spam"}},
			want:  "vjt kicked alice (spam)",
		},
		{
			name:  "kick without reason",
			event: girc.Event{Source: src("vjt", "vjt", "host"), Command: "KICK", Params: []string{"#chan", "alice"}},
			want:  "vjt kicked alice",
		},
		{
			name:    "verbose join",
			event:   girc.Event{Source: src("alice", "alice", "host.example"), Command: "JOIN", Params: []string{"#chan"}},
			verbose: true,
			want:    "alice (alice@host.example) joins",
		},
		{
			name:    "verbose kick",
			event:   girc.Event{Source: src("vjt", "vjt", "host.example"), Command: "KICK", Params: []string{"#chan", "alice", "bye"}},
			verbose: true,
			want:    "vjt (vjt@host.example) kicked alice (bye)",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := formatJoinLeaveText(c.event, c.verbose)
			if got != c.want {
				t.Errorf("formatJoinLeaveText() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestHandleFilesSendsMessageTextOnce(t *testing.T) {
	const text = "holiday photos"

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	b := &Birc{
		Local: make(chan config.Message, 10),
		Config: &bridge.Config{Bridge: &bridge.Bridge{
			Log:     logrus.NewEntry(logger),
			General: &config.Protocol{},
		}},
	}

	msg := config.Message{
		Text:     text,
		Username: "alice",
		Channel:  "#chan",
		Extra: map[string][]any{"file": {
			config.FileInfo{Name: "a.jpg", URL: "https://media/a.jpg", Comment: text},
			config.FileInfo{Name: "b.jpg", URL: "https://media/b.jpg", Comment: text},
		}},
	}

	if !b.handleFiles(&msg) {
		t.Fatal("handleFiles did not handle the files")
	}

	close(b.Local)

	var got []string
	for m := range b.Local {
		got = append(got, m.Text)
	}

	want := []string{text, "https://media/a.jpg", "https://media/b.jpg"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}
