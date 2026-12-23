package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func withMedia(chat, id string, sec int64) Message {
	m := textMessage(chat, id, sec, "")
	m.Media = &Media{Name: pdfName, Size: sec}

	return m
}

func nextID(t *testing.T, a *Archive, skip ...MessageKey) string {
	t.Helper()

	next, _, err := a.NextMedia(t.Context(), skip)
	require.NoError(t, err)

	return next.ID
}

func TestNextMedia(t *testing.T) {
	a := openTest(t)
	require.Empty(t, nextID(t, a))

	skipped := withMedia(workChat, "SKIPPED", 9)
	skipped.Media.State = MediaSkipped

	store(t, a, Batch{Messages: []Message{
		withMedia(workChat, "OLD", 1), withMedia(workChat, "NEW", 3), withMedia(workChat, "MID", 2), skipped,
		withMedia(personalChat, "PERSONAL", 5), withMedia(reviewChat, "REVIEW", 6), textMessage(workChat, "TEXT", 7, "x"),
	}})

	require.Equal(t, "NEW", nextID(t, a))
	require.Equal(t, "MID", nextID(t, a, key(workChat, "NEW")))
	require.Equal(t, "NEW", nextID(t, a, key(workChat, "MID"), key(personalChat, "NEW")))
	require.Empty(t, nextID(t, a, key(workChat, "NEW"), key(workChat, "MID"), key(workChat, "OLD")))

	require.NoError(t, a.StoreMedia(t.Context(), key(workChat, "NEW"), strings.NewReader("x")))
	require.NoError(t, a.SetMediaState(t.Context(), key(workChat, "MID"), MediaUnavailable, "gone"))
	require.Equal(t, "OLD", nextID(t, a))

	require.NoError(t, a.SetClass(t.Context(), reviewChat, Classification{Class: ClassWork, ClassSource: ClassByOperator}))
	require.Equal(t, "REVIEW", nextID(t, a))
}

func TestNextMediaReturnsTheOriginalFirst(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{
		Messages: []Message{withMedia(workChat, "M", 1)},
		Edits: []Edit{
			{MessageKey: key(workChat, "M"), Time: at(3), Text: "last", Raw: []byte("edit 3")},
			{MessageKey: key(workChat, "M"), Time: at(2), Text: "first", Raw: []byte("edit 2")},
		},
	})

	next, found, err := a.NextMedia(t.Context(), nil)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, PendingMedia{
		MessageKey: key(workChat, "M"), Size: 1, Raws: [][]byte{[]byte("raw M"), []byte("edit 2"), []byte("edit 3")},
	}, next)
}

func TestNextMediaUsesIndexes(t *testing.T) {
	a := openTest(t)

	plan, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
		var (
			id, parent, unused int
			detail             string
		)

		err := row.Scan(&id, &parent, &unused, &detail)

		return detail, err
	}, "EXPLAIN QUERY PLAN "+nextMedia, "[]")
	require.NoError(t, err)

	steps := strings.Join(plan, "\n")
	require.Contains(t, steps, "INDEX media_pending")
	require.Contains(t, steps, "SEARCH m USING")
	require.NotContains(t, steps, "SCAN m")
}

func TestSetTranscript(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{withMedia(workChat, "M", 1)}})

	require.NoError(t, a.SetTranscript(t.Context(), key(workChat, "M"), "spoken words", "whisper"))
	require.Equal(t, []string{"M"}, searchIDs(t, a, "spoken"))

	media, found, err := a.MediaOf(t.Context(), nil, key(workChat, "M"))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []string{"spoken words", "whisper"}, []string{media.Transcript, media.TranscriptSource})
	require.ErrorIs(t, a.SetTranscript(t.Context(), key(workChat, "none"), "x", "y"), ErrNoMedia)
}

func TestOpenRemovesOnlyStaleTempFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "archive [1]")
	keep := []string{
		"tmp-1", "media/other", "media/atmp-1", "media/ab/tmp-1", "media/ab/" + hexSum("x"), "media/tmp-dir/file",
	}
	stale := []string{"media/tmp-1", "media/tmp-22"}

	for _, name := range append(stale, keep...) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), dirMode))
		require.NoError(t, os.WriteFile(path, []byte("x"), fileMode))
	}

	require.NoError(t, os.Mkdir(filepath.Join(dir, "media/tmp-empty"), dirMode))
	require.NoError(t, os.Symlink("other", filepath.Join(dir, "media/tmp-link")))

	openAt(t, dir)

	for _, name := range stale {
		require.NoFileExists(t, filepath.Join(dir, name))
	}

	for _, name := range append(keep, "media/tmp-link") {
		require.FileExists(t, filepath.Join(dir, name))
	}

	require.DirExists(t, filepath.Join(dir, "media/tmp-empty"))
}

// The media may live on another disk, behind a link that leaves the archive directory.
func TestLinkedMediaDirectory(t *testing.T) {
	dir, disk := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(disk, filepath.Join(dir, mediaDir)))

	a := openAt(t, dir)
	store(t, a, Batch{Messages: []Message{withMedia(workChat, "M", 1)}})
	require.NoError(t, a.StoreMedia(t.Context(), key(workChat, "M"), strings.NewReader("x")))
	require.FileExists(t, filepath.Join(disk, hexSum("x")[:2], hexSum("x")))
}
