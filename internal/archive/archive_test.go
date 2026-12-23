package archive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	workChat     = "100@g.us"
	personalChat = "200@s.example"
	reviewChat   = "300@s.example"
	alice        = "1@s.example"
	aliceLID     = "1@lid"
	aliceName    = "Alice"
	acme         = "Acme"
	pdfName      = "a.pdf"
)

func at(sec int64) time.Time {
	return time.Unix(sec, 0).UTC()
}

func key(chat, id string) MessageKey {
	return MessageKey{Chat: chat, Sender: alice, ID: id}
}

func textMessage(chat, id string, sec int64, text string) Message {
	return Message{
		MessageKey: key(chat, id), Time: at(sec), SenderName: aliceName, Kind: "text",
		Text: text, Source: SourceLive, Raw: []byte("raw " + id),
	}
}

func openAt(t *testing.T, dir string) *Archive {
	t.Helper()

	a, err := Open(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, a.Close()) })

	return a
}

// openTest opens an archive with one chat of each class.
func openTest(t *testing.T) *Archive {
	t.Helper()

	a := openAt(t, filepath.Join(t.TempDir(), "archive"))
	for jid, class := range map[string]Class{workChat: ClassWork, personalChat: ClassPersonal} {
		require.NoError(t, a.SetClass(t.Context(), jid, Classification{Class: class, ClassSource: ClassByRule}))
	}

	require.NoError(t, a.UpsertChat(t.Context(), reviewChat, "", ChatDirect))

	return a
}

func store(t *testing.T, a *Archive, b Batch) {
	t.Helper()
	require.NoError(t, a.Store(t.Context(), b))
}

func readWork(t *testing.T, a *Archive) []Message {
	t.Helper()

	msgs, err := a.ReadChat(t.Context(), nil, workChat, 0, 100)
	require.NoError(t, err)

	return msgs
}

func only(t *testing.T, a *Archive) Message {
	t.Helper()

	msgs := readWork(t, a)
	require.Len(t, msgs, 1)

	return msgs[0]
}

func count(t *testing.T, a *Archive, table string) int {
	t.Helper()

	var n int
	require.NoError(t, a.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n))

	return n
}

func ids(msgs []Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}

	return out
}

func searchIDs(t *testing.T, a *Archive, text string) []string {
	t.Helper()

	msgs, err := a.Search(t.Context(), nil, text, 100)
	require.NoError(t, err)

	return ids(msgs)
}

func TestStoreAndReadBack(t *testing.T) {
	a := openTest(t)
	want := textMessage(workChat, "A", 10, "hello")
	want.FromMe = true
	want.ReplyTo = "Z"
	store(t, a, Batch{Messages: []Message{want}})

	got := only(t, a)
	require.NotZero(t, got.RowID)

	want.RowID = got.RowID
	want.Raw = nil // key material never leaves through a read
	require.Equal(t, want, got)
}

func TestStoreTwiceChangesNothing(t *testing.T) {
	a := openTest(t)
	msg := textMessage(workChat, "A", 10, "first")
	msg.Media = &Media{Name: "report.pdf", MIME: pdfType}
	batch := Batch{
		Messages: []Message{msg},
		Edits:    []Edit{{MessageKey: msg.MessageKey, Time: at(20), Text: "second"}},
		Deletes:  []Delete{{MessageKey: msg.MessageKey, Time: at(30)}},
	}
	store(t, a, batch)
	require.NoError(t, a.StoreMedia(t.Context(), msg.MessageKey, strings.NewReader("bytes")))

	before := only(t, a)
	mediaBefore, _, err := a.MediaOf(t.Context(), nil, msg.MessageKey)
	require.NoError(t, err)

	batch.Deletes[0].Time = at(40)
	store(t, a, batch)
	store(t, a, Batch{Messages: []Message{msg, msg}})

	require.Equal(t, before, only(t, a))
	require.Equal(t, "second", before.Text)
	require.Equal(t, at(20), before.EditedAt)
	require.Equal(t, at(30), before.DeletedAt)

	mediaAfter, _, err := a.MediaOf(t.Context(), nil, msg.MessageKey)
	require.NoError(t, err)
	require.Equal(t, mediaBefore, mediaAfter)

	for table, want := range map[string]int{"messages": 1, "messages_fts": 1, "media": 1, "message_versions": 1, "pending_changes": 0} {
		require.Equal(t, want, count(t, a, table), table)
	}

	require.Equal(t, []string{"A"}, searchIDs(t, a, "second"))
	require.Empty(t, searchIDs(t, a, "first"))
}

func TestEditsKeepEveryVersion(t *testing.T) {
	msg := textMessage(workChat, "A", 10, "v1")
	edit := func(sec int64, text string) Edit {
		return Edit{MessageKey: msg.MessageKey, Time: at(sec), Text: text, Raw: []byte("raw " + text)}
	}

	tests := map[string][]Batch{
		"in order":           {{Messages: []Message{msg}}, {Edits: []Edit{edit(20, "v2")}}, {Edits: []Edit{edit(30, "v3")}}},
		"edits out of order": {{Messages: []Message{msg}}, {Edits: []Edit{edit(30, "v3")}}, {Edits: []Edit{edit(20, "v2")}}},
		"before the target":  {{Edits: []Edit{edit(30, "v3")}}, {Edits: []Edit{edit(20, "v2")}}, {Messages: []Message{msg}}},
		"around the target":  {{Edits: []Edit{edit(30, "v3")}}, {Messages: []Message{msg}}, {Edits: []Edit{edit(20, "v2")}}},
		"repeated":           {{Edits: []Edit{edit(20, "v2"), edit(20, "v2")}}, {Messages: []Message{msg}}, {Edits: []Edit{edit(30, "v3"), edit(20, "v2")}}},
	}
	for name, batches := range tests {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			for _, b := range batches {
				store(t, a, b)
			}

			got := only(t, a)
			require.Equal(t, "v3", got.Text)
			require.Equal(t, at(30), got.EditedAt)
			require.Zero(t, count(t, a, "pending_changes"))

			var versions string

			err := a.db.QueryRowContext(t.Context(), `SELECT group_concat(printf('%d=%s/%s', ts/1000, text, raw), ' ' ORDER BY ts)
				FROM message_versions`).Scan(&versions)
			require.NoError(t, err)
			require.Equal(t, "10=v1/raw A 20=v2/raw v2", versions)
		})
	}
}

func TestDeleteKeepsText(t *testing.T) {
	msg := textMessage(workChat, "A", 10, "kept words")
	del := Batch{Deletes: []Delete{{MessageKey: msg.MessageKey, Time: at(20)}}}

	tests := map[string][]Batch{
		"after the target":  {{Messages: []Message{msg}}, del},
		"before the target": {del, del, {Messages: []Message{msg}}},
	}
	for name, batches := range tests {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			for _, b := range batches {
				store(t, a, b)
			}

			got := only(t, a)
			require.Equal(t, "kept words", got.Text)
			require.Equal(t, at(20), got.DeletedAt)
			require.Equal(t, []string{"A"}, searchIDs(t, a, "kept"))
			require.Zero(t, count(t, a, "pending_changes"))
		})
	}
}

func TestFailedBatchLeavesNothing(t *testing.T) {
	good := textMessage("new@g.us", "A", 10, "hello")

	tests := map[string]Batch{
		"unknown source":      {Messages: []Message{good, {MessageKey: key(workChat, "B"), Source: unknown}}},
		"unknown media state": {Messages: []Message{good, {MessageKey: key(workChat, "B"), Source: SourceLive, Media: &Media{State: unknown}}}},
	}
	for name, batch := range tests {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			chats := count(t, a, "chats")

			require.Error(t, a.Store(t.Context(), batch))
			require.Zero(t, count(t, a, "messages"))
			require.Zero(t, count(t, a, "messages_fts"))
			require.Equal(t, chats, count(t, a, "chats"))
		})
	}
}

func TestConcurrentStores(t *testing.T) {
	a := openTest(t)
	msg := textMessage(workChat, "A", 1, "v0")
	store(t, a, Batch{Messages: []Message{msg}})

	const writers = 8

	errs := make([]error, writers)

	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			errs[i] = a.Store(context.Background(), Batch{Edits: []Edit{
				{MessageKey: msg.MessageKey, Time: at(int64(i) + 2), Text: fmt.Sprintf("v%d", i+1)},
			}})
		})
	}

	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}

	require.Equal(t, "v8", only(t, a).Text)
	require.Equal(t, writers, count(t, a, "message_versions"))
}

func TestClassPrecedence(t *testing.T) {
	a := openTest(t)
	rule := Classification{Class: ClassWork, Client: acme, ClassSource: ClassByRule, ClassReason: byName}
	operator := Classification{Class: ClassPersonal, ClassSource: ClassByOperator, ClassReason: "said so"}
	all := Classes{ClassWork, ClassPersonal, ClassReview}

	class := func() Classification {
		chats, err := a.ListChats(t.Context(), all)
		require.NoError(t, err)

		for _, c := range chats {
			if c.JID == reviewChat {
				return c.Classification
			}
		}

		return Classification{}
	}

	require.Equal(t, ClassReview, class().Class)

	for _, step := range []struct{ set, want Classification }{
		{rule, rule},
		{operator, operator},
		{rule, operator},
		{Classification{Class: ClassWork, ClassSource: ClassByOperator}, Classification{Class: ClassWork, ClassSource: ClassByOperator}},
	} {
		require.NoError(t, a.SetClass(t.Context(), reviewChat, step.set))
		require.Equal(t, step.want, class())
	}

	require.Error(t, a.SetClass(t.Context(), reviewChat, Classification{Class: secret, ClassSource: ClassByOperator}))
}

func TestUpsertChatKeepsNameAndClass(t *testing.T) {
	a := openTest(t)
	require.NoError(t, a.UpsertChat(t.Context(), workChat, "Project", ChatGroup))
	require.NoError(t, a.UpsertChat(t.Context(), workChat, "", ChatGroup))

	chats, err := a.ListChats(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []Chat{{
		JID: workChat, Name: "Project", Kind: ChatGroup,
		Classification: Classification{Class: ClassWork, ClassSource: ClassByRule},
	}}, chats)
}

func TestUpsertPerson(t *testing.T) {
	a := openTest(t)
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID, Name: aliceName}))
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID, Person: alice, Company: acme}))

	var got Person

	err := a.db.QueryRowContext(t.Context(), `SELECT jid, person, name, company FROM people`).
		Scan(&got.JID, &got.Person, &got.Name, &got.Company)
	require.NoError(t, err)
	require.Equal(t, Person{JID: aliceLID, Person: alice, Name: aliceName, Company: acme}, got)
}

func TestClassFilter(t *testing.T) {
	a := openTest(t)
	chats := map[string]Class{workChat: ClassWork, personalChat: ClassPersonal, reviewChat: ClassReview}

	for chat := range chats {
		msg := textMessage(chat, "A", 10, "shared word")
		msg.Media = &Media{Name: pdfName}
		store(t, a, Batch{Messages: []Message{msg}})
	}

	tests := map[string]struct {
		filter Classes
		want   []string
	}{
		"zero value": {nil, []string{workChat}},
		"empty":      {Classes{}, []string{workChat}},
		"personal":   {Classes{ClassPersonal}, []string{personalChat}},
		"two":        {Classes{ClassWork, ClassReview}, []string{workChat, reviewChat}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			for query, got := range readableChats(t, a, tt.filter) {
				require.ElementsMatch(t, tt.want, got, query)
			}
		})
	}
}

// readableChats returns, by read query, the chats the filter lets through.
func readableChats(t *testing.T, a *Archive, filter Classes) map[string][]string {
	t.Helper()

	var listed, covered, found, read, media []string

	list, err := a.ListChats(t.Context(), filter)
	require.NoError(t, err)

	for _, c := range list {
		listed = append(listed, c.JID)
	}

	coverage, err := a.Coverage(t.Context(), filter)
	require.NoError(t, err)

	for _, c := range coverage {
		covered = append(covered, c.Chat.JID)
	}

	hits, err := a.Search(t.Context(), filter, "shared", 10)
	require.NoError(t, err)

	for _, m := range hits {
		found = append(found, m.Chat)
	}

	for _, chat := range []string{workChat, personalChat, reviewChat} {
		msgs, err := a.ReadChat(t.Context(), filter, chat, 0, 10)
		require.NoError(t, err)

		if len(msgs) > 0 {
			read = append(read, chat)
		}

		_, ok, err := a.MediaOf(t.Context(), filter, key(chat, "A"))
		require.NoError(t, err)

		if ok {
			media = append(media, chat)
		}
	}

	return map[string][]string{"list": listed, "coverage": covered, "search": found, "read": read, "media": media}
}

func TestReadChatPages(t *testing.T) {
	a := openTest(t)

	// B, C and D share a timestamp: a page boundary must not skip any.
	for _, m := range []Message{
		textMessage(workChat, "E", 30, ""), textMessage(workChat, "B", 20, ""), textMessage(workChat, "C", 20, ""),
		textMessage(workChat, "D", 20, ""), textMessage(workChat, "A", 10, ""),
	} {
		store(t, a, Batch{Messages: []Message{m}})
	}

	var got []string

	before := int64(0)

	for {
		page, err := a.ReadChat(t.Context(), nil, workChat, before, 2)
		require.NoError(t, err)

		if len(page) == 0 {
			break
		}

		got = append(got, ids(page)...)
		before = page[len(page)-1].RowID
	}

	require.Equal(t, []string{"E", "D", "C", "B", "A"}, got)
}

func TestSearch(t *testing.T) {
	a := openTest(t)
	doc := textMessage(workChat, "B", 20, "")
	doc.Media = &Media{Name: "Orçamento.pdf"}
	store(t, a, Batch{Messages: []Message{textMessage(workChat, "A", 10, "Reunião de AVALIAÇÃO não-oficial"), doc}})

	_, err := a.db.ExecContext(t.Context(), `UPDATE media SET transcript = 'próxima terça' WHERE id = 'B'`)
	require.NoError(t, err)

	tests := map[string]struct {
		query string
		want  []string
	}{
		"without accents":     {"reuniao avaliacao", []string{"A"}},
		"with accents":        {"REUNIÃO", []string{"A"}},
		"media name":          {"orcamento", []string{"B"}},
		"transcript":          {"proxima", []string{"B"}},
		"all words required":  {"reuniao orcamento", nil},
		"hyphen":              {"nao-oficial", []string{"A"}},
		"operator":            {"reuniao NOT", nil},
		"unbalanced quote":    {`"reuniao`, []string{"A"}},
		"quotes and column":   {`text:"x" OR (`, nil},
		"near and prefix":     {`NEAR(a b, 2) ^c* {d}`, nil},
		"punctuation dropped": {"reuniao * - \"", []string{"A"}},
		"nul byte":            {"reuniao\x00avaliacao", []string{"A"}},
		"only punctuation":    {`"" * ( `, nil},
		"empty":               {"", nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			require.ElementsMatch(t, tt.want, searchIDs(t, a, tt.query))
		})
	}
}

func hexSum(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func mediaFiles(t *testing.T, a *Archive) []string {
	t.Helper()

	var files []string

	err := filepath.WalkDir(filepath.Join(a.dir, "media"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}

		return err
	})
	require.NoError(t, err)

	return files
}

func TestStoreMedia(t *testing.T) {
	a := openTest(t)
	sum := hexSum("content")

	first, second, bad := textMessage(workChat, "A", 10, ""), textMessage(workChat, "B", 11, ""), textMessage(workChat, "C", 12, "")
	first.Media = &Media{Name: pdfName, SHA256: sum}
	second.Media = &Media{Name: "b.pdf"}
	bad.Media = &Media{Name: "c.pdf", SHA256: hexSum("other")}
	store(t, a, Batch{Messages: []Message{first, second, bad}})

	want := filepath.Join(a.dir, "media", sum[:2], sum)

	for _, m := range []Message{first, second} {
		require.NoError(t, a.StoreMedia(t.Context(), m.MessageKey, strings.NewReader("content")))

		got, ok, err := a.MediaOf(t.Context(), nil, m.MessageKey)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, Media{Name: m.Media.Name, Size: 7, SHA256: sum, Path: want, State: MediaStored}, got)
	}

	require.ErrorIs(t, a.StoreMedia(t.Context(), bad.MessageKey, strings.NewReader("content")), ErrHashMismatch)
	require.ErrorIs(t, a.StoreMedia(t.Context(), key(workChat, "none"), strings.NewReader("content")), ErrNoMedia)

	got, _, err := a.MediaOf(t.Context(), nil, bad.MessageKey)
	require.NoError(t, err)
	require.Equal(t, MediaPending, got.State)

	require.Equal(t, []string{want}, mediaFiles(t, a), "same bytes stored once, no temp file left")

	data, err := fs.ReadFile(os.DirFS(a.dir), "media/"+sum[:2]+"/"+sum)
	require.NoError(t, err)
	require.Equal(t, "content", string(data))
}

func TestSetMediaState(t *testing.T) {
	a := openTest(t)
	msg := textMessage(workChat, "A", 10, "")
	msg.Media = &Media{Name: pdfName}
	store(t, a, Batch{Messages: []Message{msg}})

	state := func() Media {
		got, _, err := a.MediaOf(t.Context(), nil, msg.MessageKey)
		require.NoError(t, err)

		return got
	}

	require.NoError(t, a.SetMediaState(t.Context(), msg.MessageKey, MediaUnavailable, "expired"))
	require.Equal(t, MediaUnavailable, state().State)
	require.Equal(t, "expired", state().Reason)

	require.NoError(t, a.StoreMedia(t.Context(), msg.MessageKey, strings.NewReader("x")))
	require.Equal(t, MediaStored, state().State)
	require.Empty(t, state().Reason)

	require.ErrorIs(t, a.SetMediaState(t.Context(), msg.MessageKey, MediaSkipped, ""), ErrNoMedia, "stored bytes stay stored")
	require.Equal(t, MediaStored, state().State)
}

func TestSyncStateAndCoverage(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{textMessage(workChat, "A", 10, ""), textMessage(workChat, "B", 20, "")}})

	got, err := a.LoadSync(t.Context(), workChat)
	require.NoError(t, err)
	require.Equal(t, SyncState{Chat: workChat}, got)

	want := SyncState{Chat: workChat, OldestTime: at(10), OldestID: "A", OldestSender: alice, OldestFromMe: true, LastRequestAt: at(50), Requests: 1}
	require.NoError(t, a.SaveSync(t.Context(), want))

	want.Complete = true
	want.Requests = 2
	require.NoError(t, a.SaveSync(t.Context(), want))

	got, err = a.LoadSync(t.Context(), workChat)
	require.NoError(t, err)
	require.Equal(t, want, got)

	coverage, err := a.Coverage(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, coverage, 1)
	require.Equal(t, 2, coverage[0].Messages)
	require.Equal(t, at(10), coverage[0].Oldest)
	require.Equal(t, at(20), coverage[0].Newest)
	require.Equal(t, want, coverage[0].Sync)

	coverage, err = a.Coverage(t.Context(), Classes{ClassPersonal})
	require.NoError(t, err)
	require.Equal(t, []ChatCoverage{{
		Chat: Chat{JID: personalChat, Kind: ChatOther, Classification: Classification{Class: ClassPersonal, ClassSource: ClassByRule}},
		Sync: SyncState{Chat: personalChat},
	}}, coverage)
}

func TestReopenKeepsData(t *testing.T) {
	dir := t.TempDir()

	a, err := Open(dir)
	require.NoError(t, err)
	require.NoError(t, a.SetClass(t.Context(), workChat, Classification{Class: ClassWork, ClassSource: ClassByOperator}))
	store(t, a, Batch{
		Messages: []Message{textMessage(workChat, "A", 10, "hello")},
		Deletes:  []Delete{{MessageKey: key(workChat, "B"), Time: at(30)}},
	})
	require.NoError(t, a.Close())

	a = openAt(t, dir)
	require.Equal(t, []string{"A"}, searchIDs(t, a, "hello"))

	store(t, a, Batch{Messages: []Message{textMessage(workChat, "B", 20, "late")}})
	require.Equal(t, at(30), readWork(t, a)[0].DeletedAt)
}

func TestModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "archive")
	database := filepath.Join(dir, databaseFile)
	require.NoError(t, os.Mkdir(dir, 0o750))
	require.NoError(t, os.WriteFile(database, nil, 0o600))

	for _, path := range []string{dir, database} { // Open must tighten both
		require.NoError(t, os.Chmod(path, fs.FileMode(0o777)))
	}

	a := openAt(t, dir)
	msg := textMessage(workChat, "A", 10, "")
	msg.Media = &Media{}
	store(t, a, Batch{Messages: []Message{msg}})
	require.NoError(t, a.StoreMedia(t.Context(), msg.MessageKey, strings.NewReader("x")))

	files := 0

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		} else {
			files++
		}

		require.Equal(t, want, info.Mode().Perm(), path)

		return nil
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, files, 3, "database, WAL and media file")
}
