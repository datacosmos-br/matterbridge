package sqlitedb

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A character with a meaning in a sqlite URI must neither change the file nor lose the settings.
func TestOpenUsesTheExactPath(t *testing.T) {
	for _, name := range []string{"plain.db", "a%41.db", "100%.db", "a?mode=memory", "a#b.db", "a b+c&d.db"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "dir "+name)

			db, err := Open(filepath.Join(dir, name), `CREATE TABLE t (id INTEGER)`)
			require.NoError(t, err)

			var (
				journal     string
				foreignKeys int
			)

			require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA journal_mode`).Scan(&journal))
			require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&foreignKeys))
			require.NoError(t, CloseAll(db))

			require.Equal(t, "wal", journal)
			require.Equal(t, 1, foreignKeys)
			require.Equal(t, []string{"dir " + name}, names(t, parent))
			require.Equal(t, []string{name}, names(t, dir))
		})
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Name())
	}

	return out
}
