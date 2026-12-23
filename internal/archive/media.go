package archive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// tmpPattern names the media files being written.
const tmpPattern = "tmp-*"

var (
	// ErrNoMedia rejects a change to a media that is not there, or no longer under that key.
	ErrNoMedia = errors.New("no such media to change")

	errStoredWithoutBytes = errors.New("only StoreMedia stores a media")
	// ErrHashMismatch rejects bytes that are not those the message announced.
	ErrHashMismatch = errors.New("content does not match the declared sha256")
)

// StoreMedia stores the bytes of the media of a message, checked against its declared sha256 if it has one.
func (a *Archive) StoreMedia(ctx context.Context, key MessageKey, content io.Reader) error {
	err := a.storeMedia(ctx, key, content)
	if err != nil {
		return fmt.Errorf("store media of %s in %s: %w", key.ID, key.Chat, err)
	}

	return nil
}

func (a *Archive) storeMedia(ctx context.Context, key MessageKey, content io.Reader) error {
	var declared string

	stored, err := resolve(ctx, a.db, key)
	if err != nil {
		return err
	}

	err = a.db.QueryRowContext(ctx, `SELECT sha256 FROM media WHERE chat = ? AND sender = ? AND id = ?`,
		stored.Chat, stored.Sender, stored.ID).Scan(&declared)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoMedia
	}

	if err != nil {
		return err
	}

	path, sum, size, err := a.writeMedia(content, declared)
	if err != nil {
		return err
	}

	return a.updateMedia(ctx, key, `UPDATE media SET state = 'stored', reason = '', path = ?4, sha256 = ?5, size = ?6
		WHERE chat = ?1 AND sender = ?2 AND id = ?3`, path, sum, size)
}

// updateMedia changes the media of key, resolved again because its person may
// have become known since the caller got it.
func (a *Archive) updateMedia(ctx context.Context, key MessageKey, update string, args ...any) error {
	return a.write(ctx, func(tx *sql.Tx) error {
		stored, err := resolve(ctx, tx, key)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, update, append([]any{stored.Chat, stored.Sender, stored.ID}, args...)...)
		if err != nil {
			return err
		}

		changed, err := result.RowsAffected()
		if err == nil && changed == 0 {
			err = ErrNoMedia
		}

		return err
	})
}

// writeMedia writes content to a temporary file, renames it to its hash and
// returns its path below the archive directory, its hash and its size.
func (a *Archive) writeMedia(content io.Reader, declared string) (string, string, int64, error) {
	base := filepath.Join(a.dir, mediaDir)

	err := os.MkdirAll(base, dirMode)
	if err != nil {
		return "", "", 0, err
	}

	tmp, err := os.CreateTemp(base, tmpPattern)
	if err != nil {
		return "", "", 0, err
	}

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), content)
	sum := hex.EncodeToString(hash.Sum(nil))

	if err == nil && declared != "" && declared != sum {
		err = fmt.Errorf("%w: got %s, want %s", ErrHashMismatch, sum, declared)
	}

	path := filepath.Join(mediaDir, sum[:2], sum)
	if err == nil {
		err = errors.Join(tmp.Sync(), os.MkdirAll(filepath.Join(base, sum[:2]), dirMode))
	}

	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(a.dir, path))
	}

	if err != nil {
		return "", "", 0, errors.Join(err, os.Remove(tmp.Name()))
	}

	// The renamed file, its bucket and the media directory may each be a new entry of the directory above.
	for _, dir := range []string{filepath.Join(base, sum[:2]), base, a.dir} {
		err = syncDir(dir)
		if err != nil {
			return "", "", 0, err
		}
	}

	return path, sum, size, nil
}

// syncDir makes the entries of a directory survive a power loss.
func syncDir(path string) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}

	dir, err := root.Open(".")
	if err != nil {
		return errors.Join(err, root.Close())
	}

	return errors.Join(dir.Sync(), dir.Close(), root.Close())
}

// removeStaleMedia removes the temporary files of the writes that a crash
// interrupted. A media directory linked from outside root is left as it is.
func removeStaleMedia(root *os.Root) error {
	names, err := fs.Glob(root.FS(), mediaDir+"/"+tmpPattern)
	if err != nil {
		return err
	}

	for _, name := range names {
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}

		if !info.Mode().IsRegular() {
			continue
		}

		err = root.Remove(name)
		if err != nil {
			return err
		}
	}

	return nil
}

// SetMediaState records why the bytes of a media are not in the archive; stored media is refused.
func (a *Archive) SetMediaState(ctx context.Context, key MessageKey, state MediaState, reason string) error {
	if state == MediaStored {
		return fmt.Errorf("set media state of %s in %s: %w", key.ID, key.Chat, errStoredWithoutBytes)
	}

	err := a.updateMedia(ctx, key, `UPDATE media SET state = ?4, reason = ?5
		WHERE chat = ?1 AND sender = ?2 AND id = ?3 AND state <> 'stored'`, state, reason)
	if err != nil {
		return fmt.Errorf("set media state of %s in %s: %w", key.ID, key.Chat, err)
	}

	return nil
}

// SetTranscript records the text of a media and what produced it, and makes it searchable.
func (a *Archive) SetTranscript(ctx context.Context, key MessageKey, text, source string) error {
	err := a.updateMedia(ctx, key, `UPDATE media SET transcript = ?4, transcript_source = ?5
		WHERE chat = ?1 AND sender = ?2 AND id = ?3`, text, source)
	if err != nil {
		return fmt.Errorf("set transcript of %s in %s: %w", key.ID, key.Chat, err)
	}

	return nil
}

// PendingMedia is a media to download. Raws holds every copy of its message,
// the original first, as an edit may have replaced the one with the attachment.
type PendingMedia struct {
	MessageKey

	Size int64
	Raws [][]byte
}

// nextMedia names the state as a literal, without which media_pending is not used.
const (
	nextMedia = `SELECT f.chat, f.sender, f.id, f.size FROM chats c JOIN media f ON f.chat = c.jid
		JOIN messages m ON m.chat = f.chat AND m.sender = f.sender AND m.id = f.id
		WHERE c.class = 'work' AND f.state = 'pending' AND (f.chat, f.sender, f.id) NOT IN
			(SELECT value ->> 0, value ->> 1, value ->> 2 FROM json_each(?))
		ORDER BY m.ts DESC, m.rowid DESC LIMIT 1`

	mediaRaws = `SELECT 0, ts, raw FROM message_versions WHERE chat = ?1 AND sender = ?2 AND id = ?3 AND length(raw) > 0
		UNION ALL SELECT 1, ts, raw FROM messages WHERE chat = ?1 AND sender = ?2 AND id = ?3 AND length(raw) > 0
		ORDER BY 1, 2`
)

// NextMedia returns the newest pending media of the work chats that is not in skip, and whether there is one.
func (a *Archive) NextMedia(ctx context.Context, skip []MessageKey) (PendingMedia, bool, error) {
	var next PendingMedia

	// A nil slice would be null, which NOT IN matches with nothing.
	keys := make([][3]string, 0, len(skip))
	for _, key := range skip {
		keys = append(keys, [3]string{key.Chat, key.Sender, key.ID})
	}

	list, err := json.Marshal(keys)
	if err != nil {
		return next, false, fmt.Errorf("next media: %w", err)
	}

	// In one transaction the key cannot move between the two reads.
	err = a.write(ctx, func(tx *sql.Tx) error {
		scanErr := tx.QueryRowContext(ctx, nextMedia, string(list)).Scan(&next.Chat, &next.Sender, &next.ID, &next.Size)
		if scanErr != nil {
			return scanErr
		}

		next.Raws, scanErr = queryAll(ctx, tx, func(row scanner) ([]byte, error) {
			var (
				current, ts int64
				raw         []byte
			)

			rowErr := row.Scan(&current, &ts, &raw)

			return raw, rowErr
		}, mediaRaws, next.Chat, next.Sender, next.ID)

		return scanErr
	})
	if errors.Is(err, sql.ErrNoRows) {
		return PendingMedia{}, false, nil
	}

	if err != nil {
		return PendingMedia{}, false, fmt.Errorf("next media: %w", err)
	}

	return next, true, nil
}
