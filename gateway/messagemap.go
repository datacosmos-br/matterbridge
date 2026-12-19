package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	lru "github.com/hashicorp/golang-lru/v2"
	_ "modernc.org/sqlite" // database/sql driver "sqlite", pure Go
)

// messageCacheSize is the capacity of the in-memory message map and the
// default capacity of the persistent one (PersistentMessageStoreSize).
const messageCacheSize = 5000

// errInvalidStoreSize rejects a negative PersistentMessageStoreSize.
var errInvalidStoreSize = errors.New("size must be positive")

// messageMap maps a canonical message ID ("<protocol> <ID>" of the source
// message) to the source message and the copies relayed to each destination.
type messageMap interface {
	// get returns the relayed message of a canonical message ID and whether
	// it is known.
	get(canonical string) (*RelayedMsg, bool, error)
	// add stores the relayed message of a canonical message ID, replacing any
	// previous entry.
	add(canonical string, relayed *RelayedMsg) error
	// findCanonical returns id when it is a canonical message ID, else the
	// canonical message ID of the copy with that ID, or "" when unknown.
	findCanonical(id string) (string, error)
	close() error
}

// lruMessageMap is the default in-memory message map.
type lruMessageMap struct {
	cache *lru.Cache[string, *RelayedMsg]
}

func newLRUMessageMap() (*lruMessageMap, error) {
	cache, err := lru.New[string, *RelayedMsg](messageCacheSize)
	if err != nil {
		return nil, fmt.Errorf("create message cache: %w", err)
	}

	return &lruMessageMap{cache: cache}, nil
}

func (m *lruMessageMap) get(canonical string) (*RelayedMsg, bool, error) {
	relayed, ok := m.cache.Get(canonical)
	return relayed, ok, nil
}

func (m *lruMessageMap) add(canonical string, relayed *RelayedMsg) error {
	m.cache.Add(canonical, relayed)
	return nil
}

func (m *lruMessageMap) findCanonical(id string) (string, error) {
	if m.cache.Contains(id) {
		return id, nil
	}

	// If not keyed, iterate through cache for downstream, and infer upstream.
	for _, canonical := range m.cache.Keys() {
		relayed, _ := m.cache.Peek(canonical)
		for _, downstream := range relayed.Copies {
			if id == downstream.ID {
				return canonical, nil
			}
		}
	}

	return "", nil
}

func (m *lruMessageMap) close() error {
	return nil
}

const messageMapSchema = `
CREATE TABLE IF NOT EXISTS messages (
	canonical TEXT PRIMARY KEY,
	relayed   TEXT NOT NULL,
	seq       INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS messages_seq ON messages(seq);
CREATE TABLE IF NOT EXISTS downstream (
	entry_key TEXT PRIMARY KEY,
	id        TEXT NOT NULL,
	canonical TEXT NOT NULL REFERENCES messages(canonical) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS downstream_id ON downstream(id);
CREATE INDEX IF NOT EXISTS downstream_canonical ON downstream(canonical);
`

// sqliteMessageMap persists the message map in one sqlite database per
// gateway (PersistentMessageStorePath).
//
// messages holds the JSON-encoded RelayedMsg of each canonical message and
// seq, which increases on every add; downstream indexes the ID of every copy
// to its canonical message. Like the in-memory LRU, the map keeps at most size
// canonical messages: add deletes the ones added longest ago.
type sqliteMessageMap struct {
	db   *sql.DB
	size int

	selectMsg, selectByID, upsertMsg, deleteDownstream, insertDownstream,
	pruneDownstream, pruneMsg *sql.Stmt
}

// messageMapPath returns the database file of gateway name below dir.
func messageMapPath(dir, name string) string {
	return filepath.Join(dir, url.PathEscape(name)+".sqlite")
}

// openSQLiteMessageMap opens (creating if needed) the message map at path
// keeping at most size canonical messages; size must be positive.
func openSQLiteMessageMap(path string, size int) (*sqliteMessageMap, error) {
	if size <= 0 {
		return nil, fmt.Errorf("persistent message store %s: %w, got %d", path, errInvalidStoreSize, size)
	}

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err != nil {
		return nil, fmt.Errorf("persistent message store: create directory of %s: %w", path, err)
	}

	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("persistent message store: open %s: %w", path, err)
	}

	m := &sqliteMessageMap{db: db, size: size}

	_, err = db.ExecContext(context.Background(), messageMapSchema)
	if err == nil {
		err = m.prepareAll()
	}

	if err != nil {
		return nil, errors.Join(fmt.Errorf("persistent message store %s: %w", path, err), m.close())
	}

	return m, nil
}

// prepareAll prepares the statements of the message map; close() closes them.
func (m *sqliteMessageMap) prepareAll() error {
	// The canonical messages beyond the newest ? (OFFSET), oldest added.
	const evicted = `SELECT canonical FROM messages ORDER BY seq DESC LIMIT -1 OFFSET ?`

	var err error

	m.selectMsg, err = prepare(m.db, `SELECT relayed FROM messages WHERE canonical = ?`)
	if err != nil {
		return err
	}

	// The oldest match, like the in-memory map which scans oldest first.
	m.selectByID, err = prepare(m.db, `SELECT d.canonical FROM downstream d
		JOIN messages m ON m.canonical = d.canonical WHERE d.id = ? ORDER BY m.seq LIMIT 1`)
	if err != nil {
		return err
	}

	m.upsertMsg, err = prepare(m.db, `INSERT INTO messages (canonical, relayed, seq)
		VALUES (?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM messages))
		ON CONFLICT (canonical) DO UPDATE SET relayed = excluded.relayed, seq = excluded.seq`)
	if err != nil {
		return err
	}

	m.deleteDownstream, err = prepare(m.db, `DELETE FROM downstream WHERE canonical = ?`)
	if err != nil {
		return err
	}

	m.insertDownstream, err = prepare(m.db, `INSERT OR REPLACE INTO downstream (entry_key, id, canonical) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}

	m.pruneDownstream, err = prepare(m.db, `DELETE FROM downstream WHERE canonical IN (`+evicted+`)`)
	if err != nil {
		return err
	}

	m.pruneMsg, err = prepare(m.db, `DELETE FROM messages WHERE canonical IN (`+evicted+`)`)

	return err
}

// prepare returns a prepared statement owned by the caller.
func prepare(db *sql.DB, query string) (*sql.Stmt, error) {
	stmt, err := db.PrepareContext(context.Background(), query)
	if err != nil {
		return nil, fmt.Errorf("prepare %q: %w", query, err)
	}

	return stmt, nil
}

// queryString returns the single string column selected by stmt, and whether
// a row matched.
func queryString(stmt *sql.Stmt, args ...any) (string, bool, error) {
	var value string

	err := stmt.QueryRowContext(context.Background(), args...).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}

	if err != nil {
		return "", false, err
	}

	return value, true, nil
}

func (m *sqliteMessageMap) get(canonical string) (*RelayedMsg, bool, error) {
	encoded, found, err := queryString(m.selectMsg, canonical)
	if err != nil {
		return nil, false, fmt.Errorf("read message %s: %w", canonical, err)
	}

	if !found {
		return nil, false, nil
	}

	var relayed RelayedMsg

	err = json.Unmarshal([]byte(encoded), &relayed)
	if err != nil {
		return nil, false, fmt.Errorf("decode message %s: %w", canonical, err)
	}

	return &relayed, true, nil
}

func (m *sqliteMessageMap) add(canonical string, relayed *RelayedMsg) error {
	encoded, err := json.Marshal(relayed)
	if err != nil {
		return fmt.Errorf("encode message %s: %w", canonical, err)
	}

	ctx := context.Background()

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store message %s: %w", canonical, err)
	}

	err = m.addTx(ctx, tx, canonical, string(encoded), relayed.Copies)
	if err != nil {
		return errors.Join(fmt.Errorf("store message %s: %w", canonical, err), tx.Rollback())
	}

	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("store message %s: %w", canonical, err)
	}

	return nil
}

func (m *sqliteMessageMap) addTx(ctx context.Context, tx *sql.Tx, canonical, encoded string, copies []*BrMsgID) error {
	err := execTx(ctx, tx, m.upsertMsg, canonical, encoded)
	if err != nil {
		return err
	}

	err = execTx(ctx, tx, m.deleteDownstream, canonical)
	if err != nil {
		return err
	}

	for _, id := range copies {
		key := strings.Join([]string{id.Protocol, id.DestName, id.ChannelID, id.ID}, " ")

		err = execTx(ctx, tx, m.insertDownstream, key, id.ID, canonical)
		if err != nil {
			return err
		}
	}

	err = execTx(ctx, tx, m.pruneDownstream, m.size)
	if err != nil {
		return err
	}

	return execTx(ctx, tx, m.pruneMsg, m.size)
}

// execTx runs a prepared statement inside tx.
func execTx(ctx context.Context, tx *sql.Tx, stmt *sql.Stmt, args ...any) (err error) {
	txStmt := tx.StmtContext(ctx, stmt)
	defer func() { err = errors.Join(err, txStmt.Close()) }()

	_, err = txStmt.ExecContext(ctx, args...)

	return err
}

func (m *sqliteMessageMap) findCanonical(id string) (string, error) {
	_, found, err := queryString(m.selectMsg, id)
	if err != nil {
		return "", fmt.Errorf("read message %s: %w", id, err)
	}

	if found {
		return id, nil
	}

	canonical, _, err := queryString(m.selectByID, id)
	if err != nil {
		return "", fmt.Errorf("look up canonical message of %s: %w", id, err)
	}

	return canonical, nil
}

func (m *sqliteMessageMap) close() error {
	errs := make([]error, 0, 8)

	for _, stmt := range []*sql.Stmt{
		m.selectMsg, m.selectByID, m.upsertMsg, m.deleteDownstream, m.insertDownstream,
		m.pruneDownstream, m.pruneMsg,
	} {
		if stmt != nil {
			errs = append(errs, stmt.Close())
		}
	}

	errs = append(errs, m.db.Close())

	return errors.Join(errs...)
}
