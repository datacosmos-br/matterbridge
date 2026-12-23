package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	itemMessage  = "message"
	changeEdit   = "edit"
	changeDelete = "delete"

	noID   = "no id"
	noChat = "no chat"
	noTime = "no time"
)

// SkippedItem is an item of a batch that cannot be stored; Kind is message, edit or delete.
type SkippedItem struct {
	MessageKey

	Kind   string
	Reason string
}

// SkippedError tells which items of a batch were malformed. The others were stored.
type SkippedError struct {
	Items []SkippedItem
}

func (e *SkippedError) Error() string {
	items := make([]string, 0, len(e.Items))
	for _, i := range e.Items {
		items = append(items, fmt.Sprintf("%s: %s (id %q, chat %q, sender %q)", i.Kind, i.Reason, i.ID, i.Chat, i.Sender))
	}

	return "skipped malformed items: " + strings.Join(items, ", ")
}

// check notes the item when it is malformed, and reports whether it can be stored.
func (e *SkippedError) check(kind string, key MessageKey, timed bool) bool {
	var reason string

	switch {
	case key.ID == "":
		reason = noID
	case key.Chat == "":
		reason = noChat
	case !timed:
		reason = noTime
	default:
		return true
	}

	e.Items = append(e.Items, SkippedItem{MessageKey: key, Kind: kind, Reason: reason})

	return false
}

// Store stores a batch in one transaction; storing the same content again changes nothing.
// Malformed items are left out and named in a SkippedError; after any other error nothing is stored.
func (a *Archive) Store(ctx context.Context, batch Batch) error {
	var skipped SkippedError

	err := a.write(ctx, func(tx *sql.Tx) error { return storeBatch(ctx, tx, batch, &skipped) })
	if err == nil && len(skipped.Items) > 0 {
		err = &skipped
	}

	if err != nil {
		return fmt.Errorf("archive batch: %w", err)
	}

	return nil
}

// write runs change in one transaction, undone when it fails.
func (a *Archive) write(ctx context.Context, change func(tx *sql.Tx) error) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	err = change(tx)
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}

	return tx.Commit()
}

func storeBatch(ctx context.Context, tx *sql.Tx, batch Batch, skipped *SkippedError) error {
	for i := range batch.Messages {
		m := batch.Messages[i]
		if !skipped.check(itemMessage, m.MessageKey, true) {
			continue
		}

		err := storeMessage(ctx, tx, m)
		if err != nil {
			return fmt.Errorf("message %s in %s: %w", m.ID, m.Chat, err)
		}
	}

	for _, edit := range batch.Edits {
		err := storeChange(ctx, tx, changeEdit, edit, skipped)
		if err != nil {
			return fmt.Errorf("edit of %s in %s: %w", edit.ID, edit.Chat, err)
		}
	}

	for _, del := range batch.Deletes {
		err := storeChange(ctx, tx, changeDelete, Edit{MessageKey: del.MessageKey, Time: del.Time}, skipped)
		if err != nil {
			return fmt.Errorf("delete of %s in %s: %w", del.ID, del.Chat, err)
		}
	}

	return nil
}

// storeMessage stores a new message with its chat, its media and the changes
// that arrived before it. A second copy of a known message is stored apart, in
// the chat no message has, and folded into it like a copy under another key.
func storeMessage(ctx context.Context, tx *sql.Tx, m Message) error {
	key, err := settle(ctx, tx, m.MessageKey)
	if err != nil {
		return err
	}

	m.MessageKey = key

	_, err = tx.ExecContext(ctx, `INSERT INTO chats (jid) VALUES (?) ON CONFLICT (jid) DO NOTHING`, m.Chat)
	if err != nil {
		return err
	}

	added, err := insertMessage(ctx, tx, &m)
	if err != nil {
		return err
	}

	if added {
		return applyPending(ctx, tx, key)
	}

	m.Chat = ""

	_, err = insertMessage(ctx, tx, &m)
	if err != nil {
		return err
	}

	return fold(ctx, tx, selectCopy, key.Chat, key.Sender, key.ID)
}

// insertMessage inserts a message and its media, and reports false when its key is taken.
func insertMessage(ctx context.Context, tx *sql.Tx, m *Message) (bool, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO messages
		(chat, sender, id, ts, from_me, sender_name, kind, text, reply_to, source, raw, completeness)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, (COALESCE(length(?11), 0) > 0) * (2 + 2 * ?12) + (?8 <> ''))
		ON CONFLICT (chat, sender, id) DO NOTHING`,
		m.Chat, m.Sender, m.ID, toMillis(m.Time), m.FromMe, m.SenderName, m.Kind, m.Text, m.ReplyTo, m.Source, m.Raw, m.Media != nil)
	if err != nil {
		return false, err
	}

	added, err := result.RowsAffected()
	if err != nil || added == 0 || m.Media == nil {
		return added > 0, err
	}

	return true, insertMedia(ctx, tx, m.MessageKey, *m.Media)
}

func insertMedia(ctx context.Context, tx *sql.Tx, key MessageKey, media Media) error {
	if media.State == "" {
		media.State = MediaPending
	}

	_, err := tx.ExecContext(ctx, `INSERT INTO media (chat, sender, id, name, mime, size, sha256, state, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		key.Chat, key.Sender, key.ID, media.Name, media.MIME, media.Size, media.SHA256, media.State, media.Reason)

	return err
}

// applyPending applies the changes that arrived before the message.
func applyPending(ctx context.Context, tx *sql.Tx, key MessageKey) error {
	type pending struct {
		change string
		edit   Edit
	}

	changes, err := queryAll(ctx, tx, func(row scanner) (pending, error) {
		var ms int64

		p := pending{edit: Edit{MessageKey: key}}
		err := row.Scan(&p.change, &ms, &p.edit.Text, &p.edit.Raw)
		p.edit.Time = fromMillis(ms)

		return p, err
	}, `SELECT change, ts, text, raw FROM pending_changes WHERE chat = ? AND sender = ? AND id = ? ORDER BY ts`,
		key.Chat, key.Sender, key.ID)
	if err != nil {
		return err
	}

	for _, p := range changes {
		_, err = applyChange(ctx, tx, p.change, p.edit)
		if err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM pending_changes WHERE chat = ? AND sender = ? AND id = ?`, key.Chat, key.Sender, key.ID)

	return err
}

// storeChange applies an edit or delete, or keeps it until its target arrives.
func storeChange(ctx context.Context, tx *sql.Tx, change string, edit Edit, skipped *SkippedError) error {
	if !skipped.check(change, edit.MessageKey, toMillis(edit.Time) != 0) {
		return nil
	}

	key, err := settle(ctx, tx, edit.MessageKey)
	if err != nil {
		return err
	}

	edit.MessageKey = key

	found, err := applyChange(ctx, tx, change, edit)
	if err != nil || found {
		return err
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO pending_changes (chat, sender, id, change, ts, text, raw)
		VALUES (?, ?, ?, ?, ?, ?, ?)`+keepVersion,
		edit.Chat, edit.Sender, edit.ID, change, toMillis(edit.Time), edit.Text, edit.Raw)

	return err
}

// applyChange applies an edit or delete and reports whether its target exists.
func applyChange(ctx context.Context, tx *sql.Tx, change string, edit Edit) (bool, error) {
	if change == changeEdit {
		return applyEdit(ctx, tx, edit)
	}

	result, err := tx.ExecContext(ctx, `UPDATE messages SET deleted_at = COALESCE(min(NULLIF(deleted_at, 0), ?1), ?1)
		WHERE chat = ?2 AND sender = ?3 AND id = ?4`, toMillis(edit.Time), edit.Chat, edit.Sender, edit.ID)
	if err != nil {
		return false, err
	}

	found, err := result.RowsAffected()

	return found > 0, err
}

// applyEdit makes the newest edit the content of the message and moves the
// content it replaces to message_versions; an edit older than the current one,
// or an empty copy of it, goes there directly. It reports whether the message exists.
func applyEdit(ctx context.Context, tx *sql.Tx, edit Edit) (bool, error) {
	var (
		text     string
		editedAt int64
		known    bool
		ts       = toMillis(edit.Time)
	)

	err := tx.QueryRowContext(ctx, `SELECT text, edited_at, EXISTS (SELECT 1 FROM message_versions v
			WHERE v.chat = m.chat AND v.sender = m.sender AND v.id = m.id AND v.ts = ? AND v.text = ?)
		FROM messages m WHERE chat = ? AND sender = ? AND id = ?`,
		ts, edit.Text, edit.Chat, edit.Sender, edit.ID).Scan(&text, &editedAt, &known)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return true, err
	}

	if editedAt == ts && text == edit.Text {
		_, err = tx.ExecContext(ctx, `UPDATE messages SET raw = ? WHERE chat = ? AND sender = ? AND id = ? AND COALESCE(length(raw), 0) = 0`,
			edit.Raw, edit.Chat, edit.Sender, edit.ID)

		return true, err
	}

	if known || ts < editedAt || (ts == editedAt && edit.Text == "") {
		_, err = tx.ExecContext(ctx, `INSERT INTO message_versions (chat, sender, id, ts, text, raw) VALUES (?, ?, ?, ?, ?, ?)`+keepVersion,
			edit.Chat, edit.Sender, edit.ID, ts, edit.Text, edit.Raw)

		return true, err
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO message_versions (chat, sender, id, ts, text, raw)
		SELECT chat, sender, id, CASE edited_at WHEN 0 THEN ts ELSE edited_at END, text, raw
		FROM messages WHERE chat = ? AND sender = ? AND id = ?`+keepVersion, edit.Chat, edit.Sender, edit.ID)
	if err != nil {
		return true, err
	}

	_, err = tx.ExecContext(ctx, `UPDATE messages SET text = ?, raw = ?, edited_at = ? WHERE chat = ? AND sender = ? AND id = ?`,
		edit.Text, edit.Raw, ts, edit.Chat, edit.Sender, edit.ID)

	return true, err
}

// UpsertChat records the name and kind of a chat; an empty name keeps the known one.
func (a *Archive) UpsertChat(ctx context.Context, jid, name string, kind ChatKind) error {
	err := a.write(ctx, func(tx *sql.Tx) error {
		chat, err := canonical(ctx, tx, jid)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO chats (jid, name, kind) VALUES (?, ?, ?)
			ON CONFLICT (jid) DO UPDATE SET name = COALESCE(NULLIF(excluded.name, ''), name), kind = excluded.kind`,
			chat, name, kind)

		return err
	})
	if err != nil {
		return fmt.Errorf("archive chat %s: %w", jid, err)
	}

	return nil
}

// SetClass classifies a chat; a rule leaves a chat the operator classified unchanged.
func (a *Archive) SetClass(ctx context.Context, jid string, c Classification) error {
	err := a.write(ctx, func(tx *sql.Tx) error {
		chat, err := canonical(ctx, tx, jid)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO chats (jid, class, client, class_source, class_reason) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (jid) DO UPDATE SET class = excluded.class, client = excluded.client,
			class_source = excluded.class_source, class_reason = excluded.class_reason
			WHERE class_source <> 'operator' OR excluded.class_source = 'operator'`,
			chat, c.Class, c.Client, c.ClassSource, c.ClassReason)

		return err
	})
	if err != nil {
		return fmt.Errorf("classify chat %s: %w", jid, err)
	}

	return nil
}

// UpsertPerson records an address of a person; empty fields keep the known values and Person defaults to JID.
// Everything stored under an address moves to its Person when that becomes known.
func (a *Archive) UpsertPerson(ctx context.Context, p Person) error {
	err := a.write(ctx, func(tx *sql.Tx) error { return upsertPerson(ctx, tx, p) })
	if err != nil {
		return fmt.Errorf("archive person %s: %w", p.JID, err)
	}

	return nil
}

// SaveSync replaces the backfill progress of a chat.
func (a *Archive) SaveSync(ctx context.Context, s SyncState) error {
	err := a.write(ctx, func(tx *sql.Tx) error {
		chat, err := canonical(ctx, tx, s.Chat)
		if err != nil {
			return err
		}

		sender, err := canonical(ctx, tx, s.OldestSender)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO sync_state
			(chat, oldest_ts, oldest_id, oldest_sender, oldest_from_me, complete, last_request_at, requests)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			chat, toMillis(s.OldestTime), s.OldestID, sender, s.OldestFromMe, s.Complete, toMillis(s.LastRequestAt), s.Requests)

		return err
	})
	if err != nil {
		return fmt.Errorf("save sync state of %s: %w", s.Chat, err)
	}

	return nil
}

// LoadSync returns the backfill progress of a chat under its canonical JID, empty when none was saved.
func (a *Archive) LoadSync(ctx context.Context, chat string) (SyncState, error) {
	var oldest, requested int64

	jid, err := canonical(ctx, a.db, chat)
	if err != nil {
		return SyncState{}, fmt.Errorf("load sync state of %s: %w", chat, err)
	}

	s := SyncState{Chat: jid}

	err = a.db.QueryRowContext(ctx, `SELECT oldest_ts, oldest_id, oldest_sender, oldest_from_me, complete, last_request_at, requests
		FROM sync_state WHERE chat = ?`, jid).
		Scan(&oldest, &s.OldestID, &s.OldestSender, &s.OldestFromMe, &s.Complete, &requested, &s.Requests)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("load sync state of %s: %w", chat, err)
	}

	s.OldestTime, s.LastRequestAt = fromMillis(oldest), fromMillis(requested)

	return s, nil
}
