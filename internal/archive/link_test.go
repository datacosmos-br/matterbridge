package archive

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// lidKey and phoneKey are the two forms of the same message of a direct chat.
var (
	lidKey   = MessageKey{Chat: aliceLID, Sender: aliceLID, ID: "A"}
	phoneKey = MessageKey{Chat: alice, Sender: alice, ID: "A"}
	everyone = Classes{ClassWork, ClassPersonal, ClassReview}
)

func under(key MessageKey, m Message) Message {
	m.MessageKey = key
	return m
}

func full(key MessageKey) Message {
	return under(key, textMessage("", "A", 10, budget))
}

func link(t *testing.T, a *Archive) {
	t.Helper()
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID, Person: alice, Name: aliceName}))
}

// onlyLinked returns the single message left, checking that both forms of its
// chat read it, that its key is canonical and that it has one FTS entry.
func onlyLinked(t *testing.T, a *Archive) Message {
	t.Helper()

	require.Equal(t, 1, count(t, a, "messages"))
	require.Equal(t, 1, count(t, a, "messages_fts"))
	require.Zero(t, count(t, a, "moves"))

	msgs, err := a.ReadChat(t.Context(), everyone, aliceLID, 0, 10)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, phoneKey, msgs[0].MessageKey)

	same, err := a.ReadChat(t.Context(), everyone, alice, 0, 10)
	require.NoError(t, err)
	require.Equal(t, msgs, same)

	return msgs[0]
}

func hits(t *testing.T, a *Archive, text string) int {
	t.Helper()

	msgs, err := a.Search(t.Context(), everyone, text, 10)
	require.NoError(t, err)

	return len(msgs)
}

func versions(t *testing.T, a *Archive) string {
	t.Helper()

	var all string
	require.NoError(t, a.db.QueryRowContext(t.Context(), `SELECT COALESCE(group_concat(
		printf('%s %s %d=%s', chat, sender, ts/1000, text), ', ' ORDER BY ts, text), '') FROM message_versions`).Scan(&all))

	return all
}

// inEveryOrder runs the steps with the link learned before, between and after them.
func inEveryOrder(t *testing.T, steps []Batch, check func(t *testing.T, a *Archive)) {
	t.Helper()

	for linkAt := range len(steps) + 1 {
		t.Run(fmt.Sprintf("link learned at step %d", linkAt), func(t *testing.T) {
			a := openTest(t)

			for i, step := range steps {
				if i == linkAt {
					link(t, a)
				}

				store(t, a, step)
			}

			link(t, a)
			check(t, a)
		})
	}
}

func TestBothFormsAreOneMessage(t *testing.T) {
	forms := map[string][]MessageKey{
		"hidden first": {lidKey, phoneKey},
		"phone first":  {phoneKey, lidKey},
		"mixed":        {{Chat: aliceLID, Sender: alice, ID: "A"}, {Chat: alice, Sender: aliceLID, ID: "A"}, lidKey, phoneKey},
	}
	for name, keys := range forms {
		t.Run(name, func(t *testing.T) {
			var steps []Batch
			for _, k := range keys {
				steps = append(steps, Batch{Messages: []Message{full(k)}})
			}

			inEveryOrder(t, steps, func(t *testing.T, a *Archive) {
				t.Helper()

				got := onlyLinked(t, a)
				require.Equal(t, budget, got.Text)
				require.Zero(t, got.EditedAt)
				require.Equal(t, 1, hits(t, a, budget))
				require.Empty(t, versions(t, a))

				chats, err := a.ListChats(t.Context(), Classes{ClassReview})
				require.NoError(t, err)
				require.Len(t, chats, 2, "the direct chat and the one of openTest")
			})
		})
	}
}

func TestGroupSenderIsLinked(t *testing.T) {
	a := openTest(t)
	hidden, phone := MessageKey{Chat: workChat, Sender: aliceLID, ID: "A"}, key(workChat, "A")
	other := MessageKey{Chat: workChat, Sender: aliceLID, ID: "B"}
	store(t, a, Batch{Messages: []Message{full(hidden), full(phone), full(other)}})
	link(t, a)

	msgs := readWork(t, a)
	require.Len(t, msgs, 2)
	require.Equal(t, []string{alice, alice}, []string{msgs[0].Sender, msgs[1].Sender})
	require.Equal(t, 2, hits(t, a, budget))
}

func TestChangeUnderTheOtherForm(t *testing.T) {
	for name, keys := range map[string][2]MessageKey{"to phone": {phoneKey, lidKey}, "to hidden": {lidKey, phoneKey}} {
		target := Batch{Messages: []Message{full(keys[0])}}
		edit := Batch{Edits: []Edit{{MessageKey: keys[1], Time: at(20), Text: revised, Raw: []byte("raw edit")}}}
		del := Batch{Deletes: []Delete{{MessageKey: keys[1], Time: at(30)}}}

		t.Run(name, func(t *testing.T) {
			for order, steps := range map[string][]Batch{"after": {target, edit, del}, "before": {del, edit, target}} {
				t.Run(order, func(t *testing.T) {
					inEveryOrder(t, steps, func(t *testing.T, a *Archive) {
						t.Helper()

						got := onlyLinked(t, a)
						require.Equal(t, revised, got.Text)
						require.Equal(t, at(20), got.EditedAt)
						require.Equal(t, at(30), got.DeletedAt)
						require.Equal(t, alice+" "+alice+" 10=budget", versions(t, a))
						require.Zero(t, count(t, a, "pending_changes"))
						require.Equal(t, 1, hits(t, a, revised))
						require.Zero(t, hits(t, a, budget))
					})
				})
			}
		})
	}
}

func TestFoldKeepsEveryText(t *testing.T) {
	edit := func(k MessageKey, sec int64, text string) Edit {
		return Edit{MessageKey: k, Time: at(sec), Text: text, Raw: []byte("raw " + text)}
	}
	a := openTest(t)
	store(t, a, Batch{
		Messages: []Message{full(lidKey), full(phoneKey)},
		Edits:    []Edit{edit(lidKey, 20, "v2"), edit(lidKey, 40, "v4"), edit(phoneKey, 30, "v3")},
		Deletes:  []Delete{{MessageKey: lidKey, Time: at(60)}, {MessageKey: phoneKey, Time: at(50)}},
	})
	link(t, a)

	got := onlyLinked(t, a)
	require.Equal(t, "v4", got.Text)
	require.Equal(t, at(40), got.EditedAt)
	require.Equal(t, at(50), got.DeletedAt)

	p := alice + " " + alice
	require.Equal(t, fmt.Sprintf("%[1]s 10=budget, %[1]s 20=v2, %[1]s 30=v3", p), versions(t, a))
}

func TestFoldCompletesKeyOnlyCopy(t *testing.T) {
	blank := func(k MessageKey) Message { return under(k, keyOnly()) }
	edit := Edit{MessageKey: lidKey, Time: at(20), Text: revised, Raw: []byte("raw edit")}

	for name, batch := range map[string]Batch{
		"blank hidden":        {Messages: []Message{blank(lidKey), full(phoneKey)}},
		"blank phone":         {Messages: []Message{full(lidKey), blank(phoneKey)}},
		"edited blank hidden": {Messages: []Message{blank(lidKey), full(phoneKey)}, Edits: []Edit{edit}},
	} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			store(t, a, batch)
			link(t, a)

			text, kept := budget, ""
			if len(batch.Edits) > 0 {
				text, kept = revised, alice+" "+alice+" 10=budget"
			}

			for range 2 {
				got := onlyLinked(t, a)
				require.Equal(t, text, got.Text)
				require.Equal(t, "text", got.Kind)
				require.Equal(t, aliceName, got.SenderName)
				require.Equal(t, kept, versions(t, a))
				store(t, a, Batch{Messages: []Message{full(lidKey)}}) // storing again changes nothing
			}
		})
	}
}

func TestEmptySenderIsCompleted(t *testing.T) {
	blankKey := MessageKey{Chat: aliceLID, ID: "A"}
	blank := Batch{Messages: []Message{under(blankKey, keyOnly())}}
	change := Batch{Deletes: []Delete{{MessageKey: blankKey, Time: at(30)}}}
	copied := Batch{Messages: []Message{full(phoneKey)}}

	for name, steps := range map[string][]Batch{
		"blank first":        {blank, change, copied},
		"change first":       {change, blank, copied},
		"full first":         {copied, blank, change},
		"change before both": {change, copied, blank},
	} {
		t.Run(name, func(t *testing.T) {
			inEveryOrder(t, steps, func(t *testing.T, a *Archive) {
				t.Helper()

				got := onlyLinked(t, a)
				require.Equal(t, budget, got.Text)
				require.Equal(t, at(30), got.DeletedAt)
				require.Equal(t, 1, hits(t, a, budget))
				require.Empty(t, versions(t, a))
				require.Zero(t, count(t, a, "pending_changes"))
			})
		})
	}
}

func TestLinkedChatClass(t *testing.T) {
	rule := func(c Class) Classification {
		return Classification{Class: c, ClassSource: ClassByRule, ClassReason: byName}
	}
	operator := func(c Class) Classification {
		return Classification{Class: c, Client: acme, ClassSource: ClassByOperator}
	}

	for name, tt := range map[string]struct{ hidden, phone, want Classification }{
		"operator on hidden": {operator(ClassPersonal), rule(ClassWork), operator(ClassPersonal)},
		"operator on phone":  {rule(ClassWork), operator(ClassPersonal), operator(ClassPersonal)},
		"operators disagree": {operator(ClassWork), operator(ClassPersonal), operator(ClassPersonal)},
		"unclassified phone": {rule(ClassWork), rule(ClassReview), rule(ClassWork)},
	} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			require.NoError(t, a.UpsertChat(t.Context(), aliceLID, aliceName, ChatDirect))
			require.NoError(t, a.UpsertChat(t.Context(), alice, "", ChatOther))
			require.NoError(t, a.SetClass(t.Context(), aliceLID, tt.hidden))
			require.NoError(t, a.SetClass(t.Context(), alice, tt.phone))
			link(t, a)

			// Under the hidden id the chat is now the canonical one.
			require.NoError(t, a.UpsertChat(t.Context(), aliceLID, "", ChatDirect))
			require.NoError(t, a.SetClass(t.Context(), aliceLID, Classification{Class: ClassReview, ClassSource: ClassByRule}))

			want := tt.want
			if want.ClassSource == ClassByRule {
				want = Classification{Class: ClassReview, ClassSource: ClassByRule}
			}

			chats, err := a.ListChats(t.Context(), everyone)
			require.NoError(t, err)
			require.Contains(t, chats, Chat{JID: alice, Name: aliceName, Kind: ChatDirect, Classification: want})
			require.False(t, slices.ContainsFunc(chats, func(c Chat) bool { return c.JID == aliceLID }))
		})
	}
}

func TestRuleClassReplacesReview(t *testing.T) {
	a := openTest(t)
	work := Classification{Class: ClassWork, Client: acme, ClassSource: ClassByRule}
	require.NoError(t, a.SetClass(t.Context(), aliceLID, work))
	require.NoError(t, a.UpsertChat(t.Context(), alice, "", ChatDirect))
	link(t, a)

	chats, err := a.ListChats(t.Context(), nil)
	require.NoError(t, err)
	require.Contains(t, chats, Chat{JID: alice, Kind: ChatDirect, Classification: work})
}

func TestStoredMediaIsKept(t *testing.T) {
	for name, keys := range map[string][2]MessageKey{"stored hidden": {lidKey, phoneKey}, "stored phone": {phoneKey, lidKey}} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			stored, pending := full(keys[0]), full(keys[1])
			stored.Media, pending.Media = &Media{Name: pdfName}, &Media{Name: "other.pdf"}
			store(t, a, Batch{Messages: []Message{stored, pending}})
			require.NoError(t, a.StoreMedia(t.Context(), keys[0], strings.NewReader("content")))

			_, err := a.db.ExecContext(t.Context(), `UPDATE media SET transcript = 'spoken', transcript_source = 'test' WHERE chat = ?`, keys[0].Chat)
			require.NoError(t, err)
			link(t, a)
			onlyLinked(t, a)

			for _, k := range keys {
				got, ok, err := a.MediaOf(t.Context(), everyone, k)
				require.NoError(t, err)
				require.True(t, ok)
				require.Equal(t, MediaStored, got.State)
				require.Equal(t, hexSum("content"), got.SHA256)
				require.NotEmpty(t, got.Path)
				require.Equal(t, "spoken", got.Transcript)
				require.Equal(t, "test", got.TranscriptSource)
				require.ErrorIs(t, a.SetMediaState(t.Context(), k, MediaSkipped, ""), ErrNoMedia)
			}

			require.Equal(t, 1, hits(t, a, pdfName))
			require.Equal(t, 1, hits(t, a, "spoken"))
			require.Zero(t, hits(t, a, "other.pdf"))
		})
	}
}

func TestMediaMovesToTheCopyWithoutIt(t *testing.T) {
	a := openTest(t)
	hidden := full(lidKey)
	hidden.Media = &Media{Name: pdfName}
	store(t, a, Batch{Messages: []Message{hidden, full(phoneKey)}})
	link(t, a)
	onlyLinked(t, a)

	require.Equal(t, 1, hits(t, a, pdfName))
	require.NoError(t, a.SetMediaState(t.Context(), lidKey, MediaUnavailable, "expired"))
	require.NoError(t, a.StoreMedia(t.Context(), lidKey, strings.NewReader("content")))
}

// linkOnRead learns the link while the content of a media is being read.
type linkOnRead struct {
	content io.Reader
	link    func()
}

func (r *linkOnRead) Read(p []byte) (int, error) {
	r.link()
	return r.content.Read(p)
}

func TestLinkLearnedDuringDownload(t *testing.T) {
	a := openTest(t)
	msg := full(lidKey)
	msg.Media = &Media{Name: pdfName}
	store(t, a, Batch{Messages: []Message{msg}})
	require.NoError(t, a.StoreMedia(t.Context(), lidKey, &linkOnRead{strings.NewReader("content"), func() { link(t, a) }}))

	got, _, err := a.MediaOf(t.Context(), everyone, phoneKey)
	require.NoError(t, err)
	require.Equal(t, MediaStored, got.State)
}

func TestLinkedSyncState(t *testing.T) {
	state := func(chat string, sec int64) SyncState {
		return SyncState{Chat: chat, OldestTime: at(sec), OldestID: strconv.FormatInt(sec, 10), OldestSender: chat, Requests: int(sec)}
	}
	none := SyncState{Chat: alice, Requests: 1}

	for name, tt := range map[string]struct {
		saved []SyncState
		want  int64
	}{
		"hidden older":   {[]SyncState{state(aliceLID, 10), state(alice, 20)}, 20},
		"phone older":    {[]SyncState{state(aliceLID, 20), state(alice, 10)}, 20},
		"hidden only":    {[]SyncState{state(aliceLID, 10)}, 10},
		"phone has none": {[]SyncState{state(aliceLID, 10), none}, 10},
	} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			for _, s := range tt.saved {
				require.NoError(t, a.SaveSync(t.Context(), s))
			}

			link(t, a)

			for _, chat := range []string{aliceLID, alice} {
				got, err := a.LoadSync(t.Context(), chat)
				require.NoError(t, err)
				require.Equal(t, state(alice, tt.want), got)
			}

			require.NoError(t, a.SaveSync(t.Context(), state(aliceLID, 5)))
			require.Equal(t, 1, count(t, a, "sync_state"))
		})
	}
}

// TestLinkedSyncResumesBeforeEveryGap joins two backfills, each being the older or the hidden one.
func TestLinkedSyncResumesBeforeEveryGap(t *testing.T) {
	sync := func(sec int64, complete bool) SyncState {
		return SyncState{OldestTime: at(sec), OldestID: strconv.FormatInt(sec, 10), Complete: complete, Requests: int(sec)}
	}
	untimed := SyncState{Requests: 1}

	for name, tt := range map[string]struct{ kept, dropped SyncState }{
		"newer incomplete":            {sync(20, false), sync(10, true)},
		"older incomplete":            {sync(10, false), sync(20, true)},
		"both incomplete":             {sync(20, false), sync(10, false)},
		"both complete":               {sync(10, true), sync(20, true)},
		"untimed, other complete":     {sync(10, true), untimed},
		"untimed, other incomplete":   {sync(10, false), untimed},
		"untimed and called complete": {sync(10, false), SyncState{Complete: true}},
	} {
		for _, chats := range [][2]string{{aliceLID, alice}, {alice, aliceLID}} {
			t.Run(name+", kept from "+chats[0], func(t *testing.T) {
				kept, dropped := tt.kept, tt.dropped
				kept.Chat, dropped.Chat = chats[0], chats[1]

				a := openTest(t)
				require.NoError(t, a.SaveSync(t.Context(), kept))
				require.NoError(t, a.SaveSync(t.Context(), dropped))
				link(t, a)

				got, err := a.LoadSync(t.Context(), aliceLID)
				require.NoError(t, err)

				kept.Chat, kept.Complete = alice, kept.Complete && dropped.Complete
				require.Equal(t, kept, got)
				require.Equal(t, 1, count(t, a, "sync_state"))
			})
		}
	}
}

// TestLinkedSyncResumesBeforeUnsyncedSide has one complete side and one with
// messages that was never synced: what is older than those is still missing.
func TestLinkedSyncResumesBeforeUnsyncedSide(t *testing.T) {
	for name, keys := range map[string][2]MessageKey{"phone": {lidKey, phoneKey}, "hidden": {phoneKey, lidKey}} {
		t.Run(name+" never synced", func(t *testing.T) {
			a := openTest(t)
			synced, unsynced := keys[0], keys[1]
			unsynced.ID = "unsynced"
			message := full(unsynced)
			store(t, a, Batch{Messages: []Message{message}})
			require.NoError(t, a.SaveSync(t.Context(), SyncState{
				Chat: synced.Chat, OldestTime: at(1), OldestID: "synced", Complete: true, Requests: 3,
			}))
			link(t, a)

			got, err := a.LoadSync(t.Context(), alice)
			require.NoError(t, err)
			require.Equal(t, unsynced.ID, got.OldestID)
			require.True(t, message.Time.Equal(got.OldestTime))
			require.False(t, got.Complete)
			require.Equal(t, 3, got.Requests)
		})
	}
}

// TestLinkedSyncIsCompleteOnBothSides has one side whose sync state is complete
// and older, so its row is the one kept.
func TestLinkedSyncIsCompleteOnBothSides(t *testing.T) {
	sync := func(sec int64, complete bool) *SyncState {
		return &SyncState{OldestTime: at(sec), Complete: complete}
	}

	for name, tt := range map[string]struct {
		other    *SyncState
		messages bool
		want     bool
	}{
		"both complete":                    {sync(20, true), true, true},
		"other incomplete":                 {sync(20, false), true, false},
		"other incomplete, no messages":    {sync(20, false), false, false},
		"other never synced":               {nil, true, false},
		"other never synced, no messages":  {nil, false, true},
		"other older and incomplete":       {sync(5, false), true, false},
		"other older, complete, not empty": {sync(5, true), true, true},
	} {
		for side, keys := range map[string][2]MessageKey{"hidden": {lidKey, phoneKey}, "phone": {phoneKey, lidKey}} {
			t.Run(name+", complete "+side, func(t *testing.T) {
				a := openTest(t)
				store(t, a, Batch{Messages: []Message{full(keys[0])}})

				if tt.messages {
					store(t, a, Batch{Messages: []Message{full(keys[1])}})
				}

				for i, s := range []*SyncState{sync(10, true), tt.other} {
					if s != nil {
						s := *s
						s.Chat = keys[i].Chat
						require.NoError(t, a.SaveSync(t.Context(), s))
					}
				}

				link(t, a)

				got, err := a.LoadSync(t.Context(), alice)
				require.NoError(t, err)
				require.Equal(t, tt.want, got.Complete)
				require.Equal(t, 1, count(t, a, "sync_state"))
			})
		}
	}
}

func TestLinksAreFlat(t *testing.T) {
	const second = "2@lid"

	a := openTest(t)
	store(t, a, Batch{Messages: []Message{full(MessageKey{Chat: second, Sender: second, ID: "A"})}})
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: second, Person: aliceLID}))
	link(t, a)
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: alice, Person: second}), "a loop keeps the first link")
	onlyLinked(t, a)

	var others int
	require.NoError(t, a.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM people WHERE person <> ?`, alice).Scan(&others))
	require.Zero(t, others)
}

func TestRelinkWritesNothing(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{full(lidKey), full(phoneKey)}})
	link(t, a)

	changes := func() int {
		var n int
		require.NoError(t, a.db.QueryRowContext(t.Context(), `SELECT total_changes()`).Scan(&n))

		return n
	}
	before := changes()

	link(t, a)
	require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID}))
	require.Equal(t, before, changes())
}

// dump returns every row of the archive.
func dump(t *testing.T, a *Archive) []string {
	t.Helper()

	var all []string

	for _, query := range []string{
		`SELECT concat_ws('|', jid, name, kind, class, client, class_source, class_reason) FROM chats`,
		`SELECT concat_ws('|', jid, person, name, company) FROM people`,
		`SELECT concat_ws('|', rowid, chat, sender, id, ts, from_me, sender_name, kind, text, reply_to, edited_at, deleted_at, source, raw)
			FROM messages`,
		`SELECT concat_ws('|', chat, sender, id, ts, text, raw) FROM message_versions`,
		`SELECT concat_ws('|', chat, sender, id, change, ts, text, raw) FROM pending_changes`,
		`SELECT concat_ws('|', chat, sender, id, name, mime, size, sha256, path, state, reason, transcript, transcript_source) FROM media`,
		`SELECT concat_ws('|', chat, oldest_ts, oldest_id, oldest_sender, oldest_from_me, complete, last_request_at, requests)
			FROM sync_state`,
		`SELECT concat_ws('|', rowid, text, media_name, transcript) FROM messages_fts`,
		`SELECT concat_ws('|', chat, sender, id, to_chat, to_sender) FROM moves`,
	} {
		rows, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
			var line string

			err := row.Scan(&line)

			return line, err
		}, query)
		require.NoError(t, err)

		all = append(all, strings.Join(rows, "\n"))
	}

	return all
}

func TestFailedLinkLeavesEverything(t *testing.T) {
	a := openTest(t)
	msg := full(lidKey)
	msg.Media = &Media{Name: pdfName}
	store(t, a, Batch{
		Messages: []Message{msg, full(phoneKey)},
		Edits:    []Edit{{MessageKey: lidKey, Time: at(20), Text: revised}},
		Deletes:  []Delete{{MessageKey: MessageKey{Chat: aliceLID, Sender: aliceLID, ID: "B"}, Time: at(30)}},
	})
	require.NoError(t, a.SaveSync(t.Context(), SyncState{Chat: aliceLID, OldestTime: at(10)}))

	// The chat is the last row to go.
	_, err := a.db.ExecContext(t.Context(), `CREATE TRIGGER refuse BEFORE DELETE ON chats BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	require.NoError(t, err)

	before := dump(t, a)
	require.ErrorContains(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID, Person: alice}), "refused")
	require.Equal(t, before, dump(t, a))
}

// TestLinkUsesIndexes keeps the cost of a link proportional to the rows it moves.
func TestLinkUsesIndexes(t *testing.T) {
	a := openTest(t)

	for _, query := range slices.Concat([]string{seedSync, joinSync}, selectMoves, foldMoves, moveChat) {
		args := []any{aliceLID, alice}

		switch {
		case !strings.Contains(query, "?"):
			args = nil
		case !strings.Contains(query, "?2"):
			args = args[:1]
		}

		plan, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
			var (
				id, parent, unused int
				detail             string
			)

			err := row.Scan(&id, &parent, &unused, &detail)

			return detail, err
		}, "EXPLAIN QUERY PLAN "+query, args...)
		require.NoError(t, err, query)

		for _, step := range plan {
			scan := strings.HasPrefix(step, "SCAN") && !strings.HasPrefix(step, "SCAN moves") &&
				!strings.HasPrefix(step, "SCAN keyless") && !strings.Contains(step, "messages_fts VIRTUAL TABLE INDEX 0:=")
			require.False(t, scan, "%s in %s", step, query)

			if strings.HasPrefix(step, "SEARCH f ") {
				require.Contains(t, step, "(chat=? AND id=?", "one chat may have many messages")
			}
		}
	}
}

// TestLinkedPendingEditKeepsRaw links two copies of an edit whose message has
// not arrived, of which only the one under the hidden address has its raw.
func TestLinkedPendingEditKeepsRaw(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Edits: []Edit{{MessageKey: phoneKey, Time: at(20), Text: revised}}})
	store(t, a, Batch{Edits: []Edit{{MessageKey: lidKey, Time: at(20), Text: revised, Raw: []byte("raw edit")}}})
	link(t, a)
	store(t, a, Batch{Messages: []Message{full(phoneKey)}})
	require.Equal(t, "raw edit", rawOf(t, a, "messages"))
}
