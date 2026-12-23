package archive

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	otherText = "othertext"
	budget    = "budget"
	byName    = "name"
	pdfType   = "application/pdf"
	secret    = "secret"
	unknown   = "guess"
)

// allTexts returns every text the archive keeps of its messages.
func allTexts(t *testing.T, a *Archive) []string {
	t.Helper()

	texts, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
		var text string

		err := row.Scan(&text)

		return text, err
	}, `SELECT text FROM messages UNION SELECT text FROM message_versions UNION SELECT text FROM pending_changes`)
	require.NoError(t, err)

	return texts
}

// requireIndexInStep checks that messages_fts has the text of every message and nothing else.
func requireIndexInStep(t *testing.T, a *Archive) {
	t.Helper()

	require.Equal(t, count(t, a, "messages"), count(t, a, "messages_fts"))
	require.Zero(t, count(t, a, "messages m LEFT JOIN messages_fts f ON f.rowid = m.rowid WHERE f.text IS NOT m.text"))
}

func noRaw(m Message) Message {
	m.Raw = nil
	return m
}

// TestSecondCopyLosesNothing stores two copies of a message in every order.
func TestSecondCopyLosesNothing(t *testing.T) {
	untimed := keyOnly()
	untimed.Time = time.Time{}

	copies := map[string]Message{
		"key only": untimed,
		"text":     noRaw(textMessage(workChat, "A", 10, "plaintext")),
		"raw":      textMessage(workChat, "A", 10, ""),
		"full":     fullCopy(),
		"other":    textMessage(workChat, "A", 10, otherText),
	}

	for firstName, first := range copies {
		for secondName, second := range copies {
			t.Run(firstName+" then "+secondName, func(t *testing.T) {
				a := openTest(t)
				store(t, a, Batch{Messages: []Message{first}})
				store(t, a, Batch{Messages: []Message{second}})

				got := only(t, a)

				for _, m := range []Message{first, second} {
					if m.Text != "" {
						require.Contains(t, allTexts(t, a), m.Text)
						require.NotEmpty(t, got.Text, "a text is never replaced by an empty one")
					}

					if !m.Time.IsZero() {
						require.Equal(t, at(10), got.Time)
					}
				}

				if len(first.Raw)+len(second.Raw) > 0 {
					require.NotEmpty(t, rawOf(t, a, "messages"))
				}

				requireIndexInStep(t, a)

				before := dump(t, a)

				store(t, a, Batch{Messages: []Message{first, second}})
				require.Equal(t, before, dump(t, a), "storing again changes nothing")
			})
		}
	}
}

func TestDifferentTextIsAVersion(t *testing.T) {
	for name, linkFirst := range map[string]bool{"second copy": true, "fold": false} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			if linkFirst {
				link(t, a)
			}

			other := full(lidKey)
			other.Text = otherText
			store(t, a, Batch{Messages: []Message{full(phoneKey), other}})
			link(t, a)

			require.Equal(t, budget, onlyLinked(t, a).Text)
			require.Equal(t, alice+" "+alice+" 10="+otherText, versions(t, a))
		})
	}
}

func TestSecondCopyFillsMedia(t *testing.T) {
	first, second := keyOnly(), fullCopy()
	first.Media = &Media{Name: pdfName}
	second.Media = &Media{Name: "other.pdf", MIME: pdfType, Size: 7, SHA256: hexSum("content")}

	media := func(a *Archive) Media {
		got, found, err := a.MediaOf(t.Context(), nil, first.MessageKey)
		require.NoError(t, err)
		require.True(t, found)

		return got
	}

	a := openTest(t)
	store(t, a, Batch{Messages: []Message{first}})
	store(t, a, Batch{Messages: []Message{textMessage(workChat, "GOOD", 11, "innocent"), second}})
	require.Equal(t, Media{Name: pdfName, MIME: pdfType, Size: 7, SHA256: hexSum("content"), State: MediaPending}, media(a))
	require.Equal(t, []string{"GOOD"}, searchIDs(t, a, "innocent"))

	require.NoError(t, a.SetMediaState(t.Context(), first.MessageKey, MediaUnavailable, "expired"))
	store(t, a, Batch{Messages: []Message{second}})
	require.Equal(t, MediaUnavailable, media(a).State, "the same copy does not ask for the media again")

	require.NoError(t, a.StoreMedia(t.Context(), first.MessageKey, strings.NewReader("content")))
	stored := media(a)
	store(t, a, Batch{Messages: []Message{second, first}})
	require.Equal(t, stored, media(a))
}

// TestFullerCopyAsksForTheMediaAgain has a media given up on before its message was known in full.
func TestFullerCopyAsksForTheMediaAgain(t *testing.T) {
	blank := keyOnly()
	text := noRaw(fullCopy())
	rawOnly := fullCopy()
	rawOnly.Text = ""

	for name, tt := range map[string]struct {
		first, second Message
		state         MediaState
		want          MediaState
	}{
		"key then full":            {blank, fullCopy(), MediaUnavailable, MediaPending},
		"key then raw":             {blank, rawOnly, MediaUnavailable, MediaPending},
		"text then full":           {text, fullCopy(), MediaUnavailable, MediaPending},
		"key then key":             {blank, blank, MediaUnavailable, MediaUnavailable},
		"full then full":           {fullCopy(), fullCopy(), MediaUnavailable, MediaUnavailable},
		"full then key":            {fullCopy(), blank, MediaUnavailable, MediaUnavailable},
		"raw then full":            {rawOnly, fullCopy(), MediaUnavailable, MediaUnavailable},
		"key then full, stored":    {blank, fullCopy(), MediaStored, MediaStored},
		"key then full, by a skip": {blank, fullCopy(), MediaSkipped, MediaSkipped},
	} {
		t.Run(name, func(t *testing.T) {
			k := tt.first.MessageKey
			tt.first.Media = &Media{Name: pdfName}
			tt.second.Media = &Media{Name: pdfName, MIME: pdfType, Size: 7, SHA256: hexSum("content")}

			a := openTest(t)
			store(t, a, Batch{Messages: []Message{tt.first}})

			if tt.state == MediaStored {
				require.NoError(t, a.StoreMedia(t.Context(), k, strings.NewReader("content")))
			} else {
				require.NoError(t, a.SetMediaState(t.Context(), k, tt.state, "expired"))
			}

			store(t, a, Batch{Messages: []Message{tt.second}})

			got, found, err := a.MediaOf(t.Context(), nil, k)
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, tt.want, got.State)
			require.Equal(t, pdfType, got.MIME)
			require.Equal(t, tt.want == MediaPending || tt.want == MediaStored, got.Reason == "")
		})
	}

	t.Run("without a media", func(t *testing.T) {
		blank.Media = &Media{Name: pdfName}
		a := openTest(t)
		store(t, a, Batch{Messages: []Message{blank}})
		require.NoError(t, a.SetMediaState(t.Context(), blank.MessageKey, MediaUnavailable, "expired"))
		store(t, a, Batch{Messages: []Message{textMessage(workChat, "A", 10, budget)}})

		got, _, err := a.MediaOf(t.Context(), nil, blank.MessageKey)
		require.NoError(t, err)
		require.Equal(t, MediaUnavailable, got.State)
	})
}

func TestMalformedItemsAreSkipped(t *testing.T) {
	k := key(workChat, "GOOD")
	blankID, blankChat := textMessage(workChat, "", 10, secret), textMessage("", "Q", 10, secret)

	a := openTest(t)
	err := a.Store(t.Context(), Batch{
		Messages: []Message{blankID, blankChat, textMessage(workChat, "GOOD", 11, "innocent")},
		Edits: []Edit{
			{MessageKey: k, Text: secret},
			{MessageKey: key(workChat, ""), Time: at(12), Text: secret},
			{MessageKey: k, Time: at(13), Text: revised},
		},
		Deletes: []Delete{{MessageKey: k, Time: time.Unix(0, 0)}, {MessageKey: key("", "Q"), Time: at(13)}, {MessageKey: k, Time: at(14)}},
	})

	var skipped *SkippedError

	require.ErrorAs(t, err, &skipped)
	require.Equal(t, []SkippedItem{
		{blankID.MessageKey, itemMessage, noID},
		{blankChat.MessageKey, itemMessage, noChat},
		{k, changeEdit, noTime},
		{key(workChat, ""), changeEdit, noID},
		{k, changeDelete, noTime},
		{key("", "Q"), changeDelete, noChat},
	}, skipped.Items)
	require.ErrorContains(t, err, `delete: no time (id "GOOD")`)
	require.NotContains(t, err.Error(), secret)
	require.NotContains(t, err.Error(), workChat)
	require.NotContains(t, err.Error(), alice)

	got := only(t, a)
	require.Equal(t, revised, got.Text)
	require.Equal(t, at(14), got.DeletedAt)
	require.Zero(t, count(t, a, "pending_changes"))

	// A database failure is not a skipped item, and leaves nothing.
	bad := textMessage(workChat, "BAD", 10, "x")
	bad.Source = unknown
	err = a.Store(t.Context(), Batch{Messages: []Message{textMessage(workChat, "B", 10, "x"), blankID, bad}})
	require.Error(t, err)
	require.False(t, errors.As(err, &skipped))
	require.Equal(t, 1, count(t, a, "messages"))
}

func TestCompletionWhenTheVersionExists(t *testing.T) {
	k := key(workChat, "A")

	a := openTest(t)
	store(t, a, Batch{Messages: []Message{keyOnly()}, Edits: []Edit{
		{MessageKey: k, Time: at(10), Text: budget, Raw: []byte("e1")}, {MessageKey: k, Time: at(20), Text: "v2", Raw: []byte("e2")},
	}})
	store(t, a, Batch{Messages: []Message{fullCopy()}})
	require.Equal(t, "v2", only(t, a).Text)
	require.Equal(t, "text", only(t, a).Kind)
	require.Equal(t, workChat+" "+alice+" 10=budget", versions(t, a))
}

// TestEditAtTheTimeOfTheMessage has an edit that repeats the content it replaces.
func TestEditAtTheTimeOfTheMessage(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{fullCopy()}, Edits: []Edit{{MessageKey: key(workChat, "A"), Time: at(10), Text: budget}}})
	store(t, a, Batch{Edits: []Edit{{MessageKey: key(workChat, "A"), Time: at(20), Text: revised}}})
	require.Equal(t, revised, only(t, a).Text)
	require.Equal(t, workChat+" "+alice+" 10=budget", versions(t, a))
}

func TestEmptyCopyOfAnEditKeepsItsText(t *testing.T) {
	edit := Edit{MessageKey: key(workChat, "A"), Time: at(20), Text: revised, Raw: []byte("raw edit")}
	empty := edit
	empty.Text, empty.Raw = "", nil

	a := openTest(t)
	store(t, a, Batch{Messages: []Message{fullCopy()}, Edits: []Edit{edit, empty}})
	require.Equal(t, revised, only(t, a).Text)
}

func TestCompletionTakesTheTime(t *testing.T) {
	blank, copied := keyOnly(), fullCopy()
	blank.Time = time.Time{}
	copied.FromMe = true

	for name, edits := range map[string][]Edit{
		"not edited": nil,
		"edited":     {{MessageKey: blank.MessageKey, Time: at(20), Text: revised}},
	} {
		t.Run(name, func(t *testing.T) {
			// The copy without raw has a text, which becomes a version when edited.
			blank := blank
			blank.Text = "early"

			a := openTest(t)
			store(t, a, Batch{Messages: []Message{blank}, Edits: edits})
			store(t, a, Batch{Messages: []Message{copied}})

			got := only(t, a)
			require.Equal(t, at(10), got.Time)
			require.True(t, got.FromMe)

			want := workChat + " " + alice + " 10=early"
			if edits != nil {
				want = workChat + " " + alice + " 10=budget, " + want
			}

			require.Equal(t, want, versions(t, a))
		})
	}
}

func TestChangeReachesTheBlankSender(t *testing.T) {
	blank := keyOnly()
	blank.Sender = ""

	message := Batch{Messages: []Message{blank}}
	changes := Batch{
		Edits:   []Edit{{MessageKey: key(workChat, "A"), Time: at(20), Text: revised}},
		Deletes: []Delete{{MessageKey: key(workChat, "A"), Time: at(30)}},
	}

	for name, steps := range map[string][]Batch{"after": {message, changes}, "before": {changes, message}} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			for _, step := range steps {
				store(t, a, step)
			}

			got := only(t, a)
			require.Equal(t, key(workChat, "A"), got.MessageKey)
			require.Equal(t, revised, got.Text)
			require.Equal(t, at(30), got.DeletedAt)
			require.Zero(t, count(t, a, "pending_changes"))
		})
	}

	t.Run("link", func(t *testing.T) {
		a := openTest(t)
		hidden := under(MessageKey{Chat: aliceLID, ID: "A"}, blank)
		store(t, a, Batch{Messages: []Message{hidden}, Edits: []Edit{{MessageKey: phoneKey, Time: at(20), Text: revised}}})
		link(t, a)
		require.Equal(t, revised, onlyLinked(t, a).Text)
		require.Zero(t, count(t, a, "pending_changes"))
	})
}

// strictness orders the classes a chat may be given; the untouched default is the weakest.
var strictness = []Classification{
	{Class: ClassReview, ClassSource: ClassByRule},
	{Class: ClassWork, ClassSource: ClassByRule, ClassReason: byName},
	{Class: ClassReview, ClassSource: ClassByRule, ClassReason: "doubt"},
	{Class: ClassPersonal, ClassSource: ClassByRule, ClassReason: byName},
	{Class: ClassWork, Client: acme, ClassSource: ClassByOperator},
	{Class: ClassReview, ClassSource: ClassByOperator},
	{Class: ClassPersonal, ClassSource: ClassByOperator},
}

func classOf(t *testing.T, a *Archive, jid string) Classification {
	t.Helper()

	chats, err := a.ListChats(t.Context(), everyone)
	require.NoError(t, err)

	for _, c := range chats {
		if c.JID == jid {
			return c.Classification
		}
	}

	require.Fail(t, "no chat "+jid)

	return Classification{}
}

func TestStricterClassWins(t *testing.T) {
	for i, hidden := range strictness {
		for j, phone := range strictness {
			a := openTest(t)
			require.NoError(t, a.SetClass(t.Context(), aliceLID, hidden))
			require.NoError(t, a.SetClass(t.Context(), alice, phone))
			link(t, a)
			require.Equal(t, strictness[max(i, j)], classOf(t, a, alice), "hidden %v, phone %v", hidden, phone)
		}
	}
}

func TestSecondPhoneJoinsThePerson(t *testing.T) {
	const phone2, lid2 = "9@s.example", "9@lid"

	for name, owned := range map[string]bool{"unknown phone": false, "phone of another person": true} {
		t.Run(name, func(t *testing.T) {
			a := openTest(t)
			store(t, a, Batch{Messages: []Message{full(lidKey)}})
			link(t, a)

			moved := full(MessageKey{Chat: phone2, Sender: phone2, ID: "B"})
			store(t, a, Batch{Messages: []Message{moved}})
			require.NoError(t, a.SetClass(t.Context(), alice, strictness[4]))
			require.NoError(t, a.SetClass(t.Context(), phone2, strictness[6]))

			forms := []string{aliceLID, alice, phone2}
			if owned {
				require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: lid2, Person: phone2}))

				forms = append(forms, lid2)
			}

			for range 2 {
				require.NoError(t, a.UpsertPerson(t.Context(), Person{JID: aliceLID, Person: phone2}))
			}

			store(t, a, Batch{Messages: []Message{full(lidKey), moved}})
			require.Equal(t, 2, count(t, a, "messages"))
			require.Equal(t, strictness[6], classOf(t, a, alice))

			for _, form := range forms {
				msgs, err := a.ReadChat(t.Context(), everyone, form, 0, 10)
				require.NoError(t, err)
				require.ElementsMatch(t, []string{"A", "B"}, ids(msgs), form)

				msgs, err = a.ReadChat(t.Context(), nil, form, 0, 10)
				require.NoError(t, err)
				require.Empty(t, msgs, form)
			}
		})
	}
}

// TestRawWithMediaIsKept stores a copy without its attachment, such as a
// placeholder, and the one that describes the file: that raw is what downloads it.
func TestRawWithMediaIsKept(t *testing.T) {
	placeholder := textMessage(workChat, "A", 10, "")
	placeholder.Raw = []byte("placeholder")
	whole := textMessage(workChat, "A", 10, "")
	whole.Raw = []byte("whole")
	whole.Media = &Media{Name: pdfName}

	edit := Edit{MessageKey: whole.MessageKey, Time: at(20), Text: otherText, Raw: []byte("edit")}

	for name, steps := range map[string][]Batch{
		"two copies":  {{Messages: []Message{placeholder}}, {Messages: []Message{whole}}},
		"with a text": {{Messages: []Message{placeholder}}, {Messages: []Message{textMessage(workChat, "A", 10, otherText)}}, {Messages: []Message{whole}}},
		"edited":      {{Messages: []Message{placeholder}}, {Edits: []Edit{edit}}, {Messages: []Message{whole}}},
	} {
		t.Run(name, func(t *testing.T) {
			for first := range steps {
				for _, order := range [][]Batch{
					slices.Concat(steps[first:], steps[:first]),
					slices.Concat(steps[:first], steps[first+1:], steps[first:first+1]),
				} {
					a := openTest(t)
					for _, step := range order {
						store(t, a, step)
					}

					next, found, err := a.NextMedia(t.Context(), nil)
					require.NoError(t, err)
					require.True(t, found)
					require.Contains(t, next.Raws, whole.Raw)
				}
			}
		})
	}
}

// TestUntimedSyncKeepsItsGap links a chat whose incomplete sync has no time to a complete one.
func TestUntimedSyncKeepsItsGap(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{textMessage(alice, "A", 9000, budget)}})
	require.NoError(t, a.SaveSync(t.Context(), SyncState{Chat: alice, Requests: 1}))
	require.NoError(t, a.SaveSync(t.Context(), SyncState{Chat: aliceLID, OldestTime: at(100), OldestID: "B", Complete: true}))
	link(t, a)

	got, err := a.LoadSync(t.Context(), alice)
	require.NoError(t, err)
	require.Equal(t, "A", got.OldestID)
	require.False(t, got.Complete)
}

// TestUntimedSyncBesideUnsyncedChat links it to a chat that was never synced and has older messages.
func TestUntimedSyncBesideUnsyncedChat(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{textMessage(alice, "A", 9000, budget), textMessage(aliceLID, "B", 100, budget)}})
	require.NoError(t, a.SaveSync(t.Context(), SyncState{Chat: alice, Requests: 1}))
	link(t, a)

	got, err := a.LoadSync(t.Context(), alice)
	require.NoError(t, err)
	require.Equal(t, "A", got.OldestID)
	require.False(t, got.Complete)
}

// TestCoverageIgnoresUntimedMessages gives a chat a message without a time.
func TestCoverageIgnoresUntimedMessages(t *testing.T) {
	a := openTest(t)
	untimed := textMessage(workChat, "B", 0, budget)
	untimed.Time = time.Time{}
	store(t, a, Batch{Messages: []Message{textMessage(workChat, "A", 10, budget), untimed}})

	coverage, err := a.Coverage(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, at(10), coverage[0].Oldest)
}

// TestChangeKeepsRawAndEarliestDelete repeats an edit, first without its raw,
// and deletes a message twice, before and after the message arrives.
func TestChangeKeepsRawAndEarliestDelete(t *testing.T) {
	message := Batch{Messages: []Message{textMessage(workChat, "A", 10, budget)}}
	edit := Edit{MessageKey: message.Messages[0].MessageKey, Time: at(20), Text: otherText}
	whole := edit
	whole.Raw = []byte("edit")
	changes := []Batch{
		{Edits: []Edit{edit}, Deletes: []Delete{{MessageKey: edit.MessageKey, Time: at(40)}}},
		{Edits: []Edit{whole}, Deletes: []Delete{{MessageKey: edit.MessageKey, Time: at(30)}}},
	}

	for arrives := range 3 {
		a := openTest(t)
		for _, step := range slices.Insert(slices.Clone(changes), arrives, message) {
			store(t, a, step)
		}

		require.Equal(t, "edit", rawOf(t, a, "messages"), arrives)
		require.Equal(t, at(30), only(t, a).DeletedAt, arrives)
	}
}

// TestStoredStateNeedsBytes refuses to mark a media as stored without its file.
func TestStoredStateNeedsBytes(t *testing.T) {
	a := openTest(t)
	store(t, a, Batch{Messages: []Message{withMedia(workChat, "A", 10)}})
	require.Error(t, a.SetMediaState(t.Context(), key(workChat, "A"), MediaStored, ""))
	require.Equal(t, "A", nextID(t, a))
}
