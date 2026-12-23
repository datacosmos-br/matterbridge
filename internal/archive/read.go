package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"unicode"
)

// Classes selects the chat classes a read may return; the zero value selects only work.
type Classes []Class

// list returns the classes as the JSON array the queries compare with.
func (c Classes) list() (string, error) {
	if len(c) == 0 {
		c = Classes{ClassWork}
	}

	list, err := json.Marshal([]Class(c))

	return string(list), err
}

const (
	inClasses = ` c.class IN (SELECT value FROM json_each(?)) `

	chatColumns = ` c.jid, c.name, c.kind, c.class, c.client, c.class_source, c.class_reason `

	selectMessages = `SELECT m.rowid, m.chat, m.sender, m.id, m.ts, m.from_me, m.sender_name, m.kind, m.text, m.reply_to,
		m.edited_at, m.deleted_at, m.source FROM messages m JOIN chats c ON c.jid = m.chat WHERE` + inClasses

	selectPage = selectMessages + `AND m.chat = ? AND (m.ts, m.rowid) < (?, ?)
		ORDER BY m.ts DESC, m.rowid DESC LIMIT ?`
)

// ErrUnknownCursor rejects a page that starts before a message the caller may not read, or the chat does not have.
var ErrUnknownCursor = errors.New("no such message to read before")

type scanner interface {
	Scan(dest ...any) error
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// queryAll returns every row of a query, read by scan.
func queryAll[T any](ctx context.Context, db querier, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }() // read failures are reported by rows.Err

	var all []T

	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}

		all = append(all, item)
	}

	return all, rows.Err()
}

// readClasses is queryAll for a query whose first argument is the class list.
func readClasses[T any](ctx context.Context, a *Archive, classes Classes, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	list, err := classes.list()
	if err != nil {
		return nil, err
	}

	return queryAll(ctx, a.db, scan, query, append([]any{list}, args...)...)
}

func (c *Chat) fields() []any {
	return []any{&c.JID, &c.Name, &c.Kind, &c.Class, &c.Client, &c.ClassSource, &c.ClassReason}
}

func scanChat(row scanner) (Chat, error) {
	var c Chat

	err := row.Scan(c.fields()...)

	return c, err
}

func scanMessage(row scanner) (Message, error) {
	var (
		m                   Message
		ts, edited, deleted int64
	)

	err := row.Scan(&m.RowID, &m.Chat, &m.Sender, &m.ID, &ts, &m.FromMe, &m.SenderName, &m.Kind, &m.Text, &m.ReplyTo,
		&edited, &deleted, &m.Source)
	m.Time, m.EditedAt, m.DeletedAt = fromMillis(ts), fromMillis(edited), fromMillis(deleted)

	return m, err
}

// ListChats returns the chats of the given classes by name.
func (a *Archive) ListChats(ctx context.Context, classes Classes) ([]Chat, error) {
	chats, err := readClasses(ctx, a, classes, scanChat,
		`SELECT`+chatColumns+`FROM chats c WHERE`+inClasses+`ORDER BY c.name, c.jid`)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}

	return chats, nil
}

// Search returns the newest limit messages whose text, file name or transcript has every word of text.
func (a *Archive) Search(ctx context.Context, classes Classes, text string, limit int) ([]Message, error) {
	words := matchWords(text)
	if words == "" {
		return nil, nil // FTS5 rejects an empty expression
	}

	msgs, err := readClasses(ctx, a, classes, scanMessage, selectMessages+
		`AND m.rowid IN (SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?) ORDER BY m.ts DESC, m.rowid DESC LIMIT ?`,
		words, limit)
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}

	return msgs, nil
}

// matchWords quotes every word of text, so that none is read as FTS5 syntax.
func matchWords(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == 0 || unicode.IsSpace(r) })
	for i, word := range words {
		words[i] = `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	}

	return strings.Join(words, " ")
}

// ReadChat returns the limit messages of a chat before the message with RowID before (0: the newest), newest first.
// It fails with ErrUnknownCursor when the chat does not have that message, or is not of the given classes.
func (a *Archive) ReadChat(ctx context.Context, classes Classes, chat string, before int64, limit int) ([]Message, error) {
	msgs, err := a.readChat(ctx, classes, chat, before, limit)
	if err != nil {
		return nil, fmt.Errorf("read chat %s: %w", chat, err)
	}

	return msgs, nil
}

func (a *Archive) readChat(ctx context.Context, classes Classes, chat string, before int64, limit int) ([]Message, error) {
	jid, err := canonical(ctx, a.db, chat)
	if err != nil {
		return nil, err
	}

	ts, row := int64(math.MaxInt64), int64(math.MaxInt64)

	if before != 0 {
		cursor, err := readClasses(ctx, a, classes, scanMessage, selectMessages+`AND m.rowid = ? AND m.chat = ?`, before, jid)
		if err != nil {
			return nil, err
		}

		if len(cursor) == 0 {
			return nil, fmt.Errorf("%w: row %d", ErrUnknownCursor, before)
		}

		ts, row = toMillis(cursor[0].Time), before
	}

	return readClasses(ctx, a, classes, scanMessage, selectPage, jid, ts, row, limit)
}

// MediaOf returns the media of a message and whether it has one.
func (a *Archive) MediaOf(ctx context.Context, classes Classes, key MessageKey) (Media, bool, error) {
	var m Media

	stored, err := resolve(ctx, a.db, key)
	if err != nil {
		return Media{}, false, fmt.Errorf("read media of %s in %s: %w", key.ID, key.Chat, err)
	}

	list, err := classes.list()
	if err == nil {
		err = a.db.QueryRowContext(ctx, `SELECT f.name, f.mime, f.size, f.sha256, f.state, f.reason, f.path, f.transcript, f.transcript_source
			FROM media f JOIN chats c ON c.jid = f.chat WHERE`+inClasses+`AND f.chat = ? AND f.sender = ? AND f.id = ?`,
			list, stored.Chat, stored.Sender, stored.ID).
			Scan(&m.Name, &m.MIME, &m.Size, &m.SHA256, &m.State, &m.Reason, &m.Path, &m.Transcript, &m.TranscriptSource)
	}

	if errors.Is(err, sql.ErrNoRows) {
		return Media{}, false, nil
	}

	if err != nil {
		return Media{}, false, fmt.Errorf("read media of %s in %s: %w", key.ID, key.Chat, err)
	}

	if m.Path != "" {
		m.Path = filepath.Join(a.dir, m.Path)
	}

	return m, true, nil
}

// Coverage returns how much of each chat of the given classes is archived.
func (a *Archive) Coverage(ctx context.Context, classes Classes) ([]ChatCoverage, error) {
	coverage, err := readClasses(ctx, a, classes, scanCoverage, `SELECT`+chatColumns+`,
		COUNT(m.rowid), COALESCE(MIN(NULLIF(m.ts, 0)), 0), COALESCE(MAX(m.ts), 0),
		COALESCE(s.oldest_ts, 0), COALESCE(s.oldest_id, ''), COALESCE(s.oldest_sender, ''), COALESCE(s.oldest_from_me, 0),
		COALESCE(s.complete, 0), COALESCE(s.last_request_at, 0), COALESCE(s.requests, 0)
		FROM chats c LEFT JOIN messages m ON m.chat = c.jid LEFT JOIN sync_state s ON s.chat = c.jid
		WHERE`+inClasses+`GROUP BY c.jid ORDER BY c.name, c.jid`)
	if err != nil {
		return nil, fmt.Errorf("read coverage: %w", err)
	}

	return coverage, nil
}

func scanCoverage(row scanner) (ChatCoverage, error) {
	var (
		c                                   ChatCoverage
		oldest, newest, syncedTo, requested int64
	)

	err := row.Scan(append(c.Chat.fields(), &c.Messages, &oldest, &newest, &syncedTo, &c.Sync.OldestID, &c.Sync.OldestSender,
		&c.Sync.OldestFromMe, &c.Sync.Complete, &requested, &c.Sync.Requests)...)
	c.Oldest, c.Newest = fromMillis(oldest), fromMillis(newest)
	c.Sync.Chat, c.Sync.OldestTime, c.Sync.LastRequestAt = c.Chat.JID, fromMillis(syncedTo), fromMillis(requested)

	return c, err
}
