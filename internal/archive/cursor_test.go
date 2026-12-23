package archive

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadChatRejectsUnknownCursor(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{
		textMessage(workChat, "A", 1, ""), textMessage(workChat, "B", 2, ""), textMessage(reviewChat, "C", 3, ""),
	}})

	other, err := a.ReadChat(t.Context(), everyone, reviewChat, 0, 1)
	require.NoError(t, err)
	require.Len(t, other, 1)

	for name, cursor := range map[string]int64{"missing": 1000, "negative": -1, "other chat": other[0].RowID} {
		t.Run(name, func(t *testing.T) {
			page, err := a.ReadChat(t.Context(), everyone, workChat, cursor, 10)
			require.ErrorIs(t, err, ErrUnknownCursor)
			require.Empty(t, page)
		})
	}
}

// A cursor held by a reader must not come to name another message.
func TestFoldedRowIDIsNotReused(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{textMessage(alice, "A", 1, "")}})
	store(t, a, Batch{Messages: []Message{textMessage(aliceLID, "A", 1, "")}})

	hidden, err := a.ReadChat(t.Context(), everyone, aliceLID, 0, 1)
	require.NoError(t, err)
	require.Len(t, hidden, 1)

	link(t, a)
	store(t, a, Batch{Messages: []Message{textMessage(alice, "B", 2, "")}})

	_, err = a.ReadChat(t.Context(), everyone, alice, hidden[0].RowID, 10)
	require.ErrorIs(t, err, ErrUnknownCursor)
}

func TestReadChatPageUsesIndex(t *testing.T) {
	a := openTest(t)

	plan, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
		var (
			id, parent, unused int
			detail             string
		)

		err := row.Scan(&id, &parent, &unused, &detail)

		return detail, err
	}, "EXPLAIN QUERY PLAN "+selectPage, `["work"]`, workChat, int64(math.MaxInt64), int64(math.MaxInt64), 10)
	require.NoError(t, err)

	steps := strings.Join(plan, "\n")
	require.Contains(t, steps, "INDEX messages_chat_ts (chat=? AND ts<?)")
	require.NotContains(t, steps, "TEMP B-TREE")
}

// Whether a chat the caller may not read has a message, or exists at all, must not show.
func TestCursorOfUnreadableChatRevealsNothing(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{textMessage(personalChat, "A", 1, ""), textMessage(personalChat, "B", 2, "")}})

	hidden, err := a.ReadChat(t.Context(), everyone, personalChat, 0, 1)
	require.NoError(t, err)
	require.Len(t, hidden, 1)

	cursor := hidden[0].RowID

	rejected := func(t *testing.T, chat string, before int64) {
		t.Helper()

		page, readErr := a.ReadChat(t.Context(), nil, chat, before, 10)
		require.EqualError(t, readErr, fmt.Sprintf("read chat %s: %s: row %d", chat, ErrUnknownCursor, before))
		require.ErrorIs(t, readErr, ErrUnknownCursor)
		require.Empty(t, page)
	}

	for name, chat := range map[string]string{"unreadable": personalChat, "missing": "400@s.example"} {
		t.Run(name, func(t *testing.T) {
			rejected(t, chat, cursor)
			rejected(t, chat, cursor+1000)
		})
	}

	rest, err := a.ReadChat(t.Context(), everyone, personalChat, cursor, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"A"}, ids(rest))
}
