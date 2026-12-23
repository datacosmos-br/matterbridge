package archive

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// revised is the text of the edits.
const revised = "revised"

// keyOnly is textMessage A as it is stored when only its key could be read.
func keyOnly() Message {
	return Message{MessageKey: key(workChat, "A"), Time: at(10), Kind: "other", Source: SourceHistory}
}

func fullCopy() Message {
	m := textMessage(workChat, "A", 10, budget)
	m.ReplyTo = "Z"
	m.Media = &Media{Name: pdfName}

	return m
}

func rawOf(t *testing.T, a *Archive, table string) string {
	t.Helper()

	var raw []byte
	require.NoError(t, a.db.QueryRowContext(t.Context(), "SELECT raw FROM "+table).Scan(&raw))

	return string(raw)
}

func TestFullCopyCompletesKeyOnlyMessage(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{keyOnly()}})

	rowID := only(t, a).RowID

	for range 2 {
		store(t, a, Batch{Messages: []Message{fullCopy()}})
	}

	store(t, a, Batch{Messages: []Message{keyOnly()}})

	want := fullCopy()
	want.RowID, want.Raw, want.Media = rowID, nil, nil
	require.Equal(t, want, only(t, a))
	require.Equal(t, "raw A", rawOf(t, a, "messages"))
	require.Equal(t, 1, count(t, a, "messages_fts"))
	require.Equal(t, 1, count(t, a, "media"))
	require.Equal(t, []string{"A"}, searchIDs(t, a, budget))
	require.Equal(t, []string{"A"}, searchIDs(t, a, pdfName))
}

func TestCompletionKeepsEditAndDelete(t *testing.T) {
	edit := Edit{MessageKey: key(workChat, "A"), Time: at(20), Text: revised, Raw: []byte("raw edit")}

	a := openTest(t)
	store(t, a, Batch{
		Messages: []Message{keyOnly()},
		Edits:    []Edit{edit},
		Deletes:  []Delete{{MessageKey: edit.MessageKey, Time: at(30)}},
	})

	for range 2 {
		store(t, a, Batch{Messages: []Message{fullCopy()}, Edits: []Edit{edit}})
	}

	got := only(t, a)
	require.Equal(t, revised, got.Text)
	require.Equal(t, at(20), got.EditedAt)
	require.Equal(t, at(30), got.DeletedAt)
	require.Equal(t, "text", got.Kind)
	require.Equal(t, "Z", got.ReplyTo)
	require.Equal(t, "raw edit", rawOf(t, a, "messages"))

	// The content the edit replaced is completed in its own version.
	require.Equal(t, 1, count(t, a, "message_versions"))
	require.Equal(t, "raw A", rawOf(t, a, "message_versions"))
	require.Equal(t, 1, count(t, a, "messages_fts"))
	require.Equal(t, []string{"A"}, searchIDs(t, a, revised))
	require.Empty(t, searchIDs(t, a, budget))
}
