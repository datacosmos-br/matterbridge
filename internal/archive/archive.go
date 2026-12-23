// Package archive keeps a durable copy of chat messages and their media in
// one directory, owned by a single writer process.
package archive

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/matterbridge-org/matterbridge/gateway/sqlitedb"
)

const (
	dirMode  = 0o700
	fileMode = 0o600

	databaseFile = "archive.db"
	mediaDir     = "media"
)

// schema stores times as Unix milliseconds, 0 meaning none.
//
// pending_changes holds the edits and deletes whose target has not arrived.
// The triggers keep one messages_fts row per message, under its rowid.
// messages.rowid is a page cursor held by readers, so one is never used again.
// people.person is the canonical JID, under which everything is stored; moves
// lists the messages changing key and is empty outside a transaction.
// completeness ranks what the best copy of a message had: 2 for its raw, 2
// more when that raw describes a media, and 1 for a text; 0 for its key only.
const schema = `
CREATE TABLE IF NOT EXISTS chats (
	jid          TEXT PRIMARY KEY CHECK (jid <> ''),
	name         TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL DEFAULT 'other' CHECK (kind IN ('group', 'direct', 'other')),
	class        TEXT NOT NULL DEFAULT 'review' CHECK (class IN ('work', 'personal', 'review')),
	client       TEXT NOT NULL DEFAULT '',
	class_source TEXT NOT NULL DEFAULT 'rule' CHECK (class_source IN ('rule', 'operator')),
	class_reason TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS people (
	jid     TEXT PRIMARY KEY CHECK (jid <> ''),
	person  TEXT NOT NULL,
	name    TEXT NOT NULL,
	company TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS people_person ON people(person);
CREATE TABLE IF NOT EXISTS messages (
	rowid       INTEGER PRIMARY KEY AUTOINCREMENT,
	chat        TEXT NOT NULL,
	sender      TEXT NOT NULL,
	id          TEXT NOT NULL CHECK (id <> ''),
	ts          INTEGER NOT NULL,
	from_me     INTEGER NOT NULL,
	sender_name TEXT NOT NULL,
	kind        TEXT NOT NULL,
	text        TEXT NOT NULL,
	reply_to    TEXT NOT NULL,
	edited_at   INTEGER NOT NULL DEFAULT 0,
	deleted_at  INTEGER NOT NULL DEFAULT 0,
	source      TEXT NOT NULL CHECK (source IN ('history', 'live', 'ondemand')),
	raw         BLOB,
	completeness INTEGER NOT NULL,
	UNIQUE (chat, sender, id)
);
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages(chat, ts);
CREATE INDEX IF NOT EXISTS messages_chat_id ON messages(chat, id, sender);
CREATE INDEX IF NOT EXISTS messages_sender ON messages(sender);
CREATE TABLE IF NOT EXISTS message_versions (
	chat   TEXT NOT NULL,
	sender TEXT NOT NULL,
	id     TEXT NOT NULL,
	ts     INTEGER NOT NULL,
	text   TEXT NOT NULL,
	raw    BLOB,
	PRIMARY KEY (chat, sender, id, ts, text)
);
CREATE TABLE IF NOT EXISTS pending_changes (
	chat   TEXT NOT NULL,
	sender TEXT NOT NULL,
	id     TEXT NOT NULL,
	change TEXT NOT NULL CHECK (change IN ('edit', 'delete')),
	ts     INTEGER NOT NULL,
	text   TEXT NOT NULL,
	raw    BLOB,
	PRIMARY KEY (chat, sender, id, change, ts, text)
);
CREATE INDEX IF NOT EXISTS pending_changes_sender ON pending_changes(sender);
CREATE INDEX IF NOT EXISTS pending_changes_chat_id ON pending_changes(chat, id, sender);
CREATE TABLE IF NOT EXISTS moves (
	chat      TEXT NOT NULL,
	sender    TEXT NOT NULL,
	id        TEXT NOT NULL,
	to_chat   TEXT NOT NULL,
	to_sender TEXT NOT NULL,
	old_row   INTEGER,
	new_row   INTEGER,
	ts        INTEGER
);
CREATE TABLE IF NOT EXISTS media (
	chat              TEXT NOT NULL,
	sender            TEXT NOT NULL,
	id                TEXT NOT NULL,
	name              TEXT NOT NULL,
	mime              TEXT NOT NULL,
	size              INTEGER NOT NULL,
	sha256            TEXT NOT NULL,
	path              TEXT NOT NULL DEFAULT '',
	state             TEXT NOT NULL CHECK (state IN ('pending', 'stored', 'skipped', 'unavailable')),
	reason            TEXT NOT NULL,
	transcript        TEXT NOT NULL DEFAULT '',
	transcript_source TEXT NOT NULL DEFAULT '',
	UNIQUE (chat, sender, id)
);
CREATE INDEX IF NOT EXISTS media_pending ON media(chat) WHERE state = 'pending';
CREATE TABLE IF NOT EXISTS sync_state (
	chat            TEXT PRIMARY KEY CHECK (chat <> ''),
	oldest_ts       INTEGER NOT NULL,
	oldest_id       TEXT NOT NULL,
	oldest_sender   TEXT NOT NULL,
	oldest_from_me  INTEGER NOT NULL,
	complete        INTEGER NOT NULL,
	last_request_at INTEGER NOT NULL,
	requests        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sync_state_oldest_sender ON sync_state(oldest_sender);
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
	text, media_name, transcript, tokenize = 'unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS messages_fts_insert AFTER INSERT ON messages BEGIN
	INSERT INTO messages_fts (rowid, text, media_name, transcript) VALUES (new.rowid, new.text, '', '');
END;
CREATE TRIGGER IF NOT EXISTS messages_fts_update AFTER UPDATE OF text ON messages BEGIN
	UPDATE messages_fts SET text = new.text WHERE rowid = new.rowid;
END;
CREATE TRIGGER IF NOT EXISTS media_fts_insert AFTER INSERT ON media BEGIN
	UPDATE messages_fts SET media_name = new.name, transcript = new.transcript
	WHERE rowid = (SELECT rowid FROM messages WHERE chat = new.chat AND sender = new.sender AND id = new.id);
END;
CREATE TRIGGER IF NOT EXISTS media_fts_update AFTER UPDATE OF name, transcript ON media BEGIN
	UPDATE messages_fts SET media_name = new.name, transcript = new.transcript
	WHERE rowid = (SELECT rowid FROM messages WHERE chat = new.chat AND sender = new.sender AND id = new.id);
END;
`

// Archive is an open message archive, safe for concurrent use.
type Archive struct {
	dir string
	db  *sql.DB
}

// ChatKind tells groups from direct chats.
type ChatKind string

// The chat kinds.
const (
	ChatGroup  ChatKind = "group"
	ChatDirect ChatKind = "direct"
	ChatOther  ChatKind = "other"
)

// Class separates work chats from personal ones.
type Class string

// The chat classes; a chat nobody classified is under review.
const (
	ClassWork     Class = "work"
	ClassPersonal Class = "personal"
	ClassReview   Class = "review"
)

// ClassSource tells who classified a chat.
type ClassSource string

// The class sources; a rule never overwrites the operator.
const (
	ClassByRule     ClassSource = "rule"
	ClassByOperator ClassSource = "operator"
)

// Classification is the class of a chat, its client and why it was chosen.
type Classification struct {
	Class       Class
	Client      string
	ClassSource ClassSource
	ClassReason string
}

// Chat is an archived chat.
type Chat struct {
	Classification

	JID  string
	Name string
	Kind ChatKind
}

// Person is one address of a person; Person is the canonical JID shared by all of them.
type Person struct {
	JID     string
	Person  string
	Name    string
	Company string
}

// Source tells how a message reached the archive.
type Source string

// The message sources.
const (
	SourceHistory  Source = "history"
	SourceLive     Source = "live"
	SourceOnDemand Source = "ondemand"
)

// MessageKey identifies a message.
type MessageKey struct {
	Chat   string
	Sender string
	ID     string
}

// Message is an archived message; reads fill RowID, EditedAt and DeletedAt and leave Raw and Media nil.
type Message struct {
	MessageKey

	Time       time.Time
	FromMe     bool
	SenderName string
	Kind       string
	Text       string
	ReplyTo    string
	Source     Source
	Raw        []byte
	Media      *Media

	RowID     int64
	EditedAt  time.Time
	DeletedAt time.Time
}

// Edit replaces the text of a message at Time.
type Edit struct {
	MessageKey

	Time time.Time
	Text string
	Raw  []byte
}

// Delete marks a message as deleted at Time.
type Delete struct {
	MessageKey

	Time time.Time
}

// Batch is a set of changes stored in one transaction.
type Batch struct {
	Messages []Message
	Edits    []Edit
	Deletes  []Delete
}

// MediaState tells whether the bytes of a media are in the archive.
type MediaState string

// The media states.
const (
	MediaPending     MediaState = "pending"
	MediaStored      MediaState = "stored"
	MediaSkipped     MediaState = "skipped"
	MediaUnavailable MediaState = "unavailable"
)

// Media describes the file of a message; SHA256 is in hex, State defaults to pending and reads fill Path and Transcript*.
type Media struct {
	Name             string
	MIME             string
	Size             int64
	SHA256           string
	State            MediaState
	Reason           string
	Path             string
	Transcript       string
	TranscriptSource string
}

// SyncState is the progress of the history backfill of a chat.
type SyncState struct {
	Chat          string
	OldestTime    time.Time
	OldestID      string
	OldestSender  string
	OldestFromMe  bool
	Complete      bool
	LastRequestAt time.Time
	Requests      int
}

// ChatCoverage is how much of a chat is archived.
type ChatCoverage struct {
	Chat     Chat
	Messages int
	Oldest   time.Time
	Newest   time.Time
	Sync     SyncState
}

// Open opens (creating if needed) the archive kept in dir, readable only by its owner.
func Open(dir string) (*Archive, error) {
	err := prepareFiles(dir)
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}

	db, err := sqlitedb.Open(filepath.Join(dir, databaseFile), schema)
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}

	// A transaction that reads before it writes fails when another
	// connection commits in between; one connection makes them queue.
	db.SetMaxOpenConns(1)

	return &Archive{dir: dir, db: db}, nil
}

// prepareFiles creates dir and its database file with private modes and removes
// stale media; sqlite gives its WAL files the mode of the database.
func prepareFiles(dir string) error {
	err := os.MkdirAll(dir, dirMode)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}

	file, err := root.OpenFile(databaseFile, os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		return errors.Join(err, root.Close())
	}

	return errors.Join(file.Chmod(fileMode), file.Close(), root.Chmod(".", dirMode), removeStaleMedia(root), root.Close())
}

// Close closes the archive.
func (a *Archive) Close() error {
	return sqlitedb.CloseAll(a.db)
}

func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}

	return t.UnixMilli()
}

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}

	return time.UnixMilli(ms).UTC()
}
