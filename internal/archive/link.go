package archive

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
)

// selectMoves lists in moves the messages and pending changes that change key
// when the JID ?1 becomes ?2. Each statement is folded before the next one
// runs, so that no two rows of moves share a target.
var selectMoves = []string{
	`INSERT INTO moves (chat, sender, id, to_chat, to_sender)
		SELECT chat, sender, id, ?2, sender FROM messages WHERE chat = ?1
		UNION SELECT chat, sender, id, ?2, sender FROM pending_changes WHERE chat = ?1`,
	`INSERT INTO moves (chat, sender, id, to_chat, to_sender)
		SELECT chat, sender, id, chat, ?2 FROM messages WHERE sender = ?1
		UNION SELECT chat, sender, id, chat, ?2 FROM pending_changes WHERE sender = ?1`,
	// What has no sender may now share its chat with a copy or change that has one.
	`INSERT INTO moves (chat, sender, id, to_chat, to_sender)
		SELECT chat, '', id, chat, known FROM (SELECT keyless.chat, keyless.id, COALESCE(
			(SELECT MIN(f.sender) FROM messages f WHERE f.chat = keyless.chat AND f.id = keyless.id AND f.sender <> ''),
			(SELECT MIN(f.sender) FROM pending_changes f WHERE f.chat = keyless.chat AND f.id = keyless.id AND f.sender <> '')) known
			FROM (SELECT chat, id FROM messages WHERE chat = ?2 AND sender = ''
				UNION SELECT chat, id FROM pending_changes WHERE chat = ?2 AND sender = '') keyless) WHERE known IS NOT NULL`,
}

const (
	// selectBlank lists in moves what is stored of message ?2 in chat ?1 without its sender ?3.
	selectBlank = `INSERT INTO moves (chat, sender, id, to_chat, to_sender)
		SELECT chat, sender, id, chat, ?3 FROM messages WHERE chat = ?1 AND sender = '' AND id = ?2
		UNION SELECT chat, sender, id, chat, ?3 FROM pending_changes WHERE chat = ?1 AND sender = '' AND id = ?2`

	// selectCopy lists in moves the second copy of message ?3 of sender ?2 in chat ?1.
	selectCopy = `INSERT INTO moves (chat, sender, id, to_chat, to_sender) VALUES ('', ?2, ?3, ?1, ?2)`

	// seedSync gives each of the chats ?1 and ?2 that was never synced, or whose
	// incomplete sync has no time, a sync state at its oldest message, so that
	// joinSync sees its gap. It does nothing when neither has a sync state.
	seedSync = `INSERT INTO sync_state (chat, oldest_ts, oldest_id, oldest_sender, oldest_from_me, complete, last_request_at, requests)
		SELECT m.chat, m.ts, m.id, m.sender, m.from_me, 0, s.last_request_at, s.requests
		FROM sync_state s CROSS JOIN messages m ON m.rowid IN (
			(SELECT o.rowid FROM messages o WHERE o.chat = ?1 AND o.ts > 0 ORDER BY o.ts, o.rowid LIMIT 1),
			(SELECT o.rowid FROM messages o WHERE o.chat = ?2 AND o.ts > 0 ORDER BY o.ts, o.rowid LIMIT 1))
		WHERE s.chat = (SELECT t.chat FROM sync_state t WHERE t.chat IN (?1, ?2) LIMIT 1) ON CONFLICT DO UPDATE SET (oldest_ts, oldest_id, oldest_sender, oldest_from_me) =
			(excluded.oldest_ts, excluded.oldest_id, excluded.oldest_sender, excluded.oldest_from_me)
			WHERE oldest_ts = 0 AND NOT complete`

	// joinSync gives the sync states of the chats ?1 and ?2 the cursor from which no
	// gap of either is missed: that of an incomplete side first, then the newer of two
	// incomplete sides or the older of two complete ones; one without a time comes last.
	// They stay complete only when both are; a chat without one counts as complete while
	// it has no messages. It runs before the messages move, which is when their chat is
	// still known. A row reads the same whether the other one was updated before it or not.
	joinSync = `UPDATE sync_state AS s SET
		(oldest_ts, oldest_id, oldest_sender, oldest_from_me, last_request_at, requests) =
			(SELECT c.oldest_ts, c.oldest_id, c.oldest_sender, c.oldest_from_me, c.last_request_at, c.requests
			FROM sync_state c WHERE c.chat IN (?1, ?2)
			ORDER BY c.oldest_ts = 0, c.complete, CASE c.complete WHEN 0 THEN -c.oldest_ts ELSE c.oldest_ts END, c.chat = ?2 DESC LIMIT 1),
		complete = s.complete AND COALESCE(
			(SELECT o.complete FROM sync_state o WHERE o.chat IN (?1, ?2) AND o.chat <> s.chat),
			NOT EXISTS (SELECT 1 FROM messages m WHERE m.chat IN (?1, ?2) AND m.chat <> s.chat))
		WHERE s.chat IN (?1, ?2)`

	// keepVersion ends an insert into message_versions: a known version only gains its raw.
	keepVersion = ` ON CONFLICT DO UPDATE SET raw = excluded.raw WHERE COALESCE(length(raw), 0) = 0`
)

// foldMoves gives the rows listed in moves their new key. Where a message has
// both keys, the row with the new one absorbs the other; between equal copies
// the content stored first stays the current one. moves.ts is the time
// of the message, which its original content follows.
var foldMoves = []string{
	`UPDATE moves SET
		old_row = (SELECT m.rowid FROM messages m WHERE m.chat = moves.chat AND m.sender = moves.sender AND m.id = moves.id),
		new_row = (SELECT m.rowid FROM messages m WHERE m.chat = to_chat AND m.sender = to_sender AND m.id = moves.id)`,
	`UPDATE moves SET ts = (SELECT m.ts FROM messages m WHERE m.rowid IN (old_row, new_row)
		ORDER BY m.ts = 0, m.completeness DESC, m.ts LIMIT 1)`,
	// A media given up on while its message had no raw is asked for again when a
	// more complete second copy describes it. This precedes the update of completeness.
	`UPDATE media AS n SET state = 'pending', reason = ''
		FROM moves CROSS JOIN messages c ON c.rowid = moves.old_row CROSS JOIN messages k ON k.rowid = moves.new_row
		CROSS JOIN media o ON o.chat = moves.chat AND o.sender = moves.sender AND o.id = moves.id
		WHERE n.chat = moves.to_chat AND n.sender = moves.to_sender AND n.id = moves.id AND moves.chat = ''
		AND n.state = 'unavailable' AND o.state = 'pending' AND k.completeness < 2 AND c.completeness > k.completeness`,

	`INSERT INTO message_versions (chat, sender, id, ts, text, raw)
		SELECT v.chat, v.sender, v.id, moves.ts, v.text, v.raw
		FROM moves CROSS JOIN messages n ON n.rowid = moves.new_row AND n.ts <> moves.ts
		CROSS JOIN message_versions v ON v.chat = n.chat AND v.sender = n.sender AND v.id = n.id AND v.ts = n.ts WHERE true` + keepVersion,
	`DELETE FROM message_versions WHERE rowid IN (SELECT v.rowid
		FROM moves CROSS JOIN messages n ON n.rowid = moves.new_row AND n.ts <> moves.ts
		CROSS JOIN message_versions v ON v.chat = n.chat AND v.sender = n.sender AND v.id = n.id AND v.ts = n.ts)`,
	`INSERT INTO message_versions (chat, sender, id, ts, text, raw)
		SELECT moves.to_chat, moves.to_sender, v.id, CASE v.ts WHEN o.ts THEN moves.ts ELSE v.ts END, v.text, v.raw
		FROM moves CROSS JOIN messages o ON o.rowid = moves.old_row
		CROSS JOIN message_versions v ON v.chat = moves.chat AND v.sender = moves.sender AND v.id = moves.id WHERE true` + keepVersion,
	`DELETE FROM message_versions WHERE (chat, sender, id) IN (SELECT chat, sender, id FROM moves)`,

	`UPDATE messages SET chat = moves.to_chat, sender = moves.to_sender FROM moves
		WHERE messages.rowid = moves.old_row AND moves.new_row IS NULL`,

	// The current content of both copies joins their versions, so that no text
	// is lost, and a text without raw takes the one of its textless copy. Of two
	// raws with the same text the one that describes the media stays, as the
	// media cannot be downloaded without it.
	`UPDATE message_versions AS v SET raw = m.raw
		FROM moves CROSS JOIN messages m ON m.rowid IN (moves.old_row, moves.new_row)
		WHERE moves.old_row IS NOT NULL AND moves.new_row IS NOT NULL AND m.completeness >= 4 AND m.edited_at = 0
		AND v.chat = moves.to_chat AND v.sender = moves.to_sender AND v.id = moves.id AND v.ts = moves.ts AND v.text = m.text`,
	`INSERT INTO message_versions (chat, sender, id, ts, text, raw)
		SELECT moves.to_chat, moves.to_sender, m.id, CASE m.edited_at WHEN 0 THEN moves.ts ELSE m.edited_at END, m.text, m.raw
		FROM moves CROSS JOIN messages m ON m.rowid IN (moves.old_row, moves.new_row)
		WHERE moves.old_row IS NOT NULL AND moves.new_row IS NOT NULL ORDER BY m.completeness DESC, m.rowid` + keepVersion,
	`UPDATE message_versions AS v SET raw = e.raw
		FROM moves CROSS JOIN message_versions e ON e.chat = moves.to_chat AND e.sender = moves.to_sender AND e.id = moves.id AND e.text = ''
		WHERE v.chat = e.chat AND v.sender = e.sender AND v.id = e.id AND v.ts = e.ts AND v.text <> '' AND COALESCE(length(v.raw), 0) = 0`,
	`UPDATE messages AS n SET ts = moves.ts,
		(from_me, kind, reply_to, source, completeness) = (SELECT b.from_me, b.kind, b.reply_to, b.source, b.completeness
			FROM messages b WHERE b.rowid IN (moves.old_row, moves.new_row)
			ORDER BY b.completeness DESC, b.rowid LIMIT 1),
		(text, edited_at) = (SELECT b.text, b.edited_at
			FROM messages b WHERE b.rowid IN (moves.old_row, moves.new_row)
			ORDER BY b.edited_at DESC, b.text <> '' DESC, COALESCE(length(b.raw), 0) > 0 DESC, b.rowid LIMIT 1),
		sender_name = COALESCE(NULLIF(n.sender_name, ''), o.sender_name),
		deleted_at = COALESCE(min(NULLIF(n.deleted_at, 0), NULLIF(o.deleted_at, 0)), n.deleted_at + o.deleted_at)
		FROM moves CROSS JOIN messages o ON o.rowid = moves.old_row WHERE n.rowid = moves.new_row`,
	`UPDATE messages AS n SET raw = (SELECT v.raw FROM message_versions v
			WHERE v.chat = n.chat AND v.sender = n.sender AND v.id = n.id AND v.text = n.text
			AND v.ts = CASE n.edited_at WHEN 0 THEN n.ts ELSE n.edited_at END)
		FROM moves WHERE n.rowid = moves.new_row AND moves.old_row IS NOT NULL`,
	`DELETE FROM messages_fts WHERE rowid IN (SELECT old_row FROM moves WHERE new_row IS NOT NULL)`,
	`DELETE FROM messages WHERE rowid IN (SELECT old_row FROM moves WHERE new_row IS NOT NULL)`,

	// A version without text goes when one with text at its time has all it has.
	`DELETE FROM message_versions WHERE (chat, sender, id) IN (SELECT to_chat, to_sender, id FROM moves) AND text = ''
		AND EXISTS (SELECT 1 FROM message_versions w WHERE w.chat = message_versions.chat AND w.sender = message_versions.sender
			AND w.id = message_versions.id AND w.ts = message_versions.ts AND w.text <> ''
			AND (COALESCE(length(message_versions.raw), 0) = 0 OR w.raw = message_versions.raw))`,
	// The current content is not a version.
	`DELETE FROM message_versions WHERE rowid IN (SELECT v.rowid
		FROM moves CROSS JOIN messages n ON n.rowid = moves.new_row
		CROSS JOIN message_versions v ON v.chat = n.chat AND v.sender = n.sender AND v.id = n.id AND v.text = n.text
			AND v.ts = CASE n.edited_at WHEN 0 THEN n.ts ELSE n.edited_at END)`,

	// A media keeps what it knows and gains the rest.
	`INSERT INTO media (chat, sender, id, name, mime, size, sha256, path, state, reason, transcript, transcript_source)
		SELECT moves.to_chat, moves.to_sender, o.id, o.name, o.mime, o.size, o.sha256, o.path, o.state, o.reason,
			o.transcript, o.transcript_source
		FROM moves CROSS JOIN media o ON o.chat = moves.chat AND o.sender = moves.sender AND o.id = moves.id WHERE true
		ON CONFLICT DO UPDATE SET name = COALESCE(NULLIF(name, ''), excluded.name), mime = COALESCE(NULLIF(mime, ''), excluded.mime),
			size = COALESCE(NULLIF(size, 0), excluded.size), sha256 = COALESCE(NULLIF(sha256, ''), excluded.sha256),
			transcript = COALESCE(NULLIF(transcript, ''), excluded.transcript),
			transcript_source = CASE transcript WHEN '' THEN excluded.transcript_source ELSE transcript_source END`,
	// Of two linked media stored bytes win, then one that can still be
	// fetched. A second copy, which has no chat, does not change the state here.
	`UPDATE media AS n SET (name, mime, size, sha256, path, state, reason) =
			(COALESCE(NULLIF(o.name, ''), n.name), COALESCE(NULLIF(o.mime, ''), n.mime), COALESCE(NULLIF(o.size, 0), n.size),
			COALESCE(NULLIF(o.sha256, ''), n.sha256), o.path, o.state, o.reason)
		FROM moves CROSS JOIN media o ON o.chat = moves.chat AND o.sender = moves.sender AND o.id = moves.id
		WHERE n.chat = moves.to_chat AND n.sender = moves.to_sender AND n.id = moves.id AND n.state <> 'stored'
		AND moves.chat <> '' AND (o.state = 'stored' OR (o.state = 'pending' AND n.state <> 'pending'))`,
	`DELETE FROM media WHERE (chat, sender, id) IN (SELECT chat, sender, id FROM moves)`,

	`INSERT INTO pending_changes (chat, sender, id, change, ts, text, raw)
		SELECT moves.to_chat, moves.to_sender, p.id, p.change, p.ts, p.text, p.raw
		FROM moves CROSS JOIN pending_changes p ON p.chat = moves.chat AND p.sender = moves.sender AND p.id = moves.id WHERE true
		ON CONFLICT DO NOTHING`,
	`DELETE FROM pending_changes WHERE (chat, sender, id) IN (SELECT chat, sender, id FROM moves)`,
}

// moveChat moves what is kept once per chat or person from the JID ?1 to ?2.
var moveChat = []string{
	`INSERT INTO people (jid, person, name, company) VALUES (?1, ?2, '', '') ON CONFLICT DO NOTHING`,
	`UPDATE people SET person = ?2 WHERE person = ?1`,

	// joinSync made both rows equal.
	`UPDATE OR REPLACE sync_state SET chat = ?2 WHERE chat = ?1`,
	`UPDATE sync_state SET oldest_sender = ?2 WHERE oldest_sender = ?1`,

	`INSERT INTO chats (jid, name, kind, class, client, class_source, class_reason)
		SELECT ?2, name, kind, class, client, class_source, class_reason FROM chats WHERE jid = ?1
		ON CONFLICT (jid) DO UPDATE SET name = COALESCE(NULLIF(name, ''), excluded.name),
		kind = CASE kind WHEN 'other' THEN excluded.kind ELSE kind END`,
	// The operator beats a rule, then the stricter class wins; a chat nobody
	// classified (under review for no reason) yields to any class.
	`UPDATE chats AS n SET (class, client, class_source, class_reason) = (o.class, o.client, o.class_source, o.class_reason)
		FROM chats o WHERE n.jid = ?2 AND o.jid = ?1
		AND (o.class_source = 'operator', ` + strictnessOf("o") + `) > (n.class_source = 'operator', ` + strictnessOf("n") + `)`,
	`DELETE FROM chats WHERE jid = ?1`,
}

// strictnessOf ranks the class of a chat row by how much it hides.
func strictnessOf(chat string) string {
	return `CASE ` + chat + `.class WHEN 'personal' THEN 3 WHEN 'work' THEN 1
		ELSE 2 * (` + chat + `.class_source = 'operator' OR ` + chat + `.class_reason <> '') END`
}

// canonical returns the JID that stands for the person behind jid, itself when unknown.
func canonical(ctx context.Context, db querier, jid string) (string, error) {
	person := jid

	err := db.QueryRowContext(ctx, `SELECT person FROM people WHERE jid = ?`, jid).Scan(&person)
	if errors.Is(err, sql.ErrNoRows) {
		return jid, nil
	}

	return person, err
}

// resolve returns the key a message is stored under. An empty sender becomes
// the one known for the message or for a change to it.
func resolve(ctx context.Context, db querier, key MessageKey) (MessageKey, error) {
	chat, err := canonical(ctx, db, key.Chat)
	if err != nil {
		return key, err
	}

	key.Chat = chat

	if key.Sender != "" {
		key.Sender, err = canonical(ctx, db, key.Sender)
		return key, err
	}

	err = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT MIN(sender) FROM messages WHERE chat = ?1 AND id = ?2 AND sender <> ''),
		(SELECT MIN(sender) FROM pending_changes WHERE chat = ?1 AND id = ?2 AND sender <> ''), '')`,
		key.Chat, key.ID).Scan(&key.Sender)

	return key, err
}

// settle resolves key and gives its sender to what is stored of the message without one.
func settle(ctx context.Context, tx *sql.Tx, key MessageKey) (MessageKey, error) {
	key, err := resolve(ctx, tx, key)
	if err != nil || key.Sender == "" {
		return key, err
	}

	return key, fold(ctx, tx, selectBlank, key.Chat, key.ID, key.Sender)
}

// upsertPerson writes only what changes. A JID linked for the first time moves
// to its person; when it is linked again its person stays, and the new one joins it.
func upsertPerson(ctx context.Context, tx *sql.Tx, p Person) error {
	known := Person{JID: p.JID, Person: p.JID}

	err := tx.QueryRowContext(ctx, `SELECT person, name, company FROM people WHERE jid = ?`, p.JID).
		Scan(&known.Person, &known.Name, &known.Company)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	isNew := err != nil

	person, err := canonical(ctx, tx, cmp.Or(p.Person, known.Person))
	if err != nil {
		return err
	}

	from, to := p.JID, person
	if known.Person != p.JID {
		from, to = person, known.Person
	}

	next := Person{JID: p.JID, Person: to, Name: cmp.Or(p.Name, known.Name), Company: cmp.Or(p.Company, known.Company)}
	if next != known || isNew {
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO people (jid, person, name, company) VALUES (?, ?, ?, ?)`,
			next.JID, next.Person, next.Name, next.Company)
	}

	if err != nil || from == to {
		return err
	}

	return moveJID(ctx, tx, from, to)
}

// moveJID moves everything stored under the JID from to the JID to.
func moveJID(ctx context.Context, tx *sql.Tx, from, to string) error {
	for _, query := range []string{seedSync, joinSync} {
		_, err := tx.ExecContext(ctx, query, from, to)
		if err != nil {
			return err
		}
	}

	for _, query := range selectMoves {
		err := fold(ctx, tx, query, from, to)
		if err != nil {
			return err
		}
	}

	for _, query := range moveChat {
		_, err := tx.ExecContext(ctx, query, from, to)
		if err != nil {
			return err
		}
	}

	return nil
}

// fold gives the messages listed by selection their new key, then applies the
// pending changes that meet their target.
func fold(ctx context.Context, tx *sql.Tx, selection string, args ...any) error {
	result, err := tx.ExecContext(ctx, selection, args...)
	if err != nil {
		return err
	}

	moved, err := result.RowsAffected()
	if err != nil || moved == 0 {
		return err
	}

	for _, query := range foldMoves {
		_, err = tx.ExecContext(ctx, query)
		if err != nil {
			return err
		}
	}

	ready, err := queryAll(ctx, tx, func(row scanner) (MessageKey, error) {
		var key MessageKey

		scanErr := row.Scan(&key.Chat, &key.Sender, &key.ID)

		return key, scanErr
	}, `SELECT DISTINCT p.chat, p.sender, p.id FROM moves
		CROSS JOIN pending_changes p ON p.chat = moves.to_chat AND p.sender = moves.to_sender AND p.id = moves.id
		WHERE COALESCE(moves.old_row, moves.new_row) IS NOT NULL`)
	if err != nil {
		return err
	}

	for _, key := range ready {
		err = applyPending(ctx, tx, key)
		if err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM moves`)

	return err
}
