package archive

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	alicePhone2 = "2@s.example"

	orderInputs = 4
	orderRuns   = 3
)

// orderStep is one thing that reaches the archive; its name makes a failing order readable.
type orderStep struct {
	name string
	run  func(t *testing.T, a *Archive) error
}

// orderInput is what happened to one person, and every text the archive must keep of it.
type orderInput struct {
	classes []Classification
	steps   []orderStep
	texts   []string
}

func pick[T any](src *rand.PCG, from ...T) T {
	return from[src.Uint64()%uint64(len(from))]
}

func shuffled(src *rand.PCG, steps []orderStep) []orderStep {
	steps = slices.Clone(steps)
	for rest := steps; len(rest) > 0; rest = rest[1:] {
		other := src.Uint64() % uint64(len(rest))
		rest[0], rest[other] = rest[other], rest[0]
	}

	return steps
}

// addressed gives a message of Alice one of the keys it may arrive under.
func addressed(src *rand.PCG, id string, senders ...string) MessageKey {
	chat := workChat
	if !strings.HasPrefix(id, "group") {
		chat = pick(src, aliceLID, alice, alicePhone2)
	}

	return MessageKey{Chat: chat, Sender: pick(src, append(senders, aliceLID, alice, alicePhone2)...), ID: id}
}

func batchStep(what string, k MessageKey, b Batch) orderStep {
	return orderStep{fmt.Sprintf("%s of %s from %q in %s", what, k.ID, k.Sender, k.Chat), func(t *testing.T, a *Archive) error {
		return a.Store(t.Context(), b)
	}}
}

// copySteps has the full message once, and three more copies that may have less of it.
func copySteps(src *rand.PCG, whole Message) []orderStep {
	keyed := keyOnly()
	keyed.Time = pick(src, whole.Time, fromMillis(0))

	text, raw := noRaw(whole), whole
	text.Media, raw.Media, raw.Text = nil, nil, ""

	k := addressed(src, whole.ID)
	steps := []orderStep{batchStep("full", k, Batch{Messages: []Message{under(k, whole)}})}

	if whole.Media != nil && whole.Media.State == "" {
		steps[0].name += ", downloaded"
		steps[0].run = func(t *testing.T, a *Archive) error {
			return errors.Join(a.Store(t.Context(), Batch{Messages: []Message{under(k, whole)}}),
				a.StoreMedia(t.Context(), k, strings.NewReader("content")))
		}
	}

	for range 3 {
		less := pick(src, orderCopy{"key", keyed}, orderCopy{"text only", text}, orderCopy{"raw", raw}, orderCopy{"full", whole})
		k := addressed(src, whole.ID, "")
		steps = append(steps, batchStep(less.name, k, Batch{Messages: []Message{under(k, less.message)}}))
	}

	return steps
}

type orderCopy struct {
	name    string
	message Message
}

// changeSteps has up to two edits and a delete, each arriving twice.
func changeSteps(src *rand.PCG, id string) ([]orderStep, []string) {
	var (
		steps []orderStep
		texts []string
	)

	for _, sec := range pick(src, nil, []int64{20}, []int64{20, 30}) {
		edit := Edit{Time: at(sec), Text: fmt.Sprintf("%s edited at %d", id, sec), Raw: fmt.Appendf(nil, "raw edit %d", sec)}
		texts = append(texts, edit.Text)

		for range 2 {
			edit.MessageKey = addressed(src, id, "")
			steps = append(steps, batchStep(fmt.Sprintf("edit at %d", sec), edit.MessageKey, Batch{Edits: []Edit{edit}}))
		}
	}

	if pick(src, true, false) {
		for range 2 {
			k := addressed(src, id, "")
			steps = append(steps, batchStep("delete", k, Batch{Deletes: []Delete{{MessageKey: k, Time: at(40)}}}))
		}
	}

	return steps, texts
}

func newOrderInput(src *rand.PCG) orderInput {
	source := pick(src, ClassByRule, ClassByOperator)
	in := orderInput{classes: []Classification{
		{Class: ClassWork, ClassSource: source, ClassReason: byName},
		{Class: ClassWork, ClassSource: source, ClassReason: byName},
		{Class: ClassWork, ClassSource: source, ClassReason: byName},
	}}
	in.classes[src.Uint64()%3].Class = ClassPersonal

	document := textMessage("", "document", 10, "see the document")
	document.Media = &Media{Name: pdfName}
	skipped := textMessage("", "skipped", 11, "see the video")
	skipped.Media = &Media{Name: "b.mp4", State: MediaSkipped, Reason: "size"}
	reaction := textMessage("", "reaction", 12, "+1")
	reaction.Kind, reaction.ReplyTo = "reaction", document.ID
	group := textMessage("", "group document", 13, "for everyone")
	group.Media = &Media{Name: "c.pdf", State: MediaPending}

	for _, m := range []Message{document, skipped, reaction, group} {
		changes, texts := changeSteps(src, m.ID)
		in.steps = slices.Concat(in.steps, copySteps(src, m), changes)
		in.texts = append(append(in.texts, m.Text), texts...)
	}

	for _, p := range []Person{
		{JID: aliceLID, Person: alice}, {JID: aliceLID, Person: alicePhone2},
		pick(src, Person{JID: alicePhone2, Person: aliceLID}, Person{JID: alicePhone2, Person: alice}, Person{JID: aliceLID, Person: alice}),
	} {
		in.steps = append(in.steps, orderStep{"link " + p.JID + " to " + p.Person, func(t *testing.T, a *Archive) error {
			return a.UpsertPerson(t.Context(), p)
		}})
	}

	return in
}

// orderState lists all that may not depend on the order. The canonical address does, so it is left out.
func orderState(t *testing.T, a *Archive) []string {
	t.Helper()

	state, err := queryAll(t.Context(), a.db, func(row scanner) (string, error) {
		var line string

		err := row.Scan(&line)

		return line, err
	}, `SELECT printf('%s: %s %d text=%s raw=%s edited=%d deleted=%d media=%s %s %s', m.id, m.kind, m.ts, m.text, m.raw,
			m.edited_at, m.deleted_at, f.name, f.state, f.reason)
		FROM messages m LEFT JOIN media f ON f.chat = m.chat AND f.sender = m.sender AND f.id = m.id
		UNION ALL SELECT printf('%s: version %d text=%s raw=%s', id, ts, text, raw) FROM message_versions WHERE text <> ''
		UNION ALL SELECT printf('class %s by %s', class, class_source) FROM chats WHERE jid IN (?, ?, ?)
		ORDER BY 1`, aliceLID, alice, alicePhone2)
	require.NoError(t, err)

	return state
}

func requireWhole(t *testing.T, a *Archive, in orderInput) {
	t.Helper()

	require.Equal(t, 4, count(t, a, "messages"), "one row per message")
	require.Subset(t, allTexts(t, a), in.texts)
	require.Zero(t, count(t, a, "moves"))
	require.Zero(t, count(t, a, "pending_changes"))
	require.Equal(t, 3, count(t, a, "media f JOIN messages m USING (chat, sender, id)"))

	const orphans = " WHERE (chat, sender, id) NOT IN (SELECT chat, sender, id FROM messages)"
	require.Zero(t, count(t, a, "media"+orphans))
	require.Zero(t, count(t, a, "message_versions"+orphans))

	requireIndexInStep(t, a)
	require.Zero(t, count(t, a, `messages_fts x JOIN messages m ON m.rowid = x.rowid
		LEFT JOIN media f ON f.chat = m.chat AND f.sender = m.sender AND f.id = m.id WHERE x.media_name <> COALESCE(f.name, '')`))
	require.Equal(t, 1, count(t, a, "chats WHERE jid IN ('"+aliceLID+"', '"+alice+"', '"+alicePhone2+"') AND class = 'personal'"))
}

// TestAnyOrderEndsTheSame stores the same input in random orders, with the
// addresses of the person linked at random moments. The seeds are fixed.
func TestAnyOrderEndsTheSame(t *testing.T) {
	for seed := range uint64(orderInputs) {
		src := rand.NewPCG(seed, 0)
		in := newOrderInput(src)

		var want []string

		for run := range orderRuns {
			a := openTest(t)
			log := make([]string, 0, len(in.steps))

			// Waiting for the disk at each step is most of the time, and nothing here crashes.
			_, err := a.db.ExecContext(t.Context(), "PRAGMA synchronous = OFF")
			require.NoError(t, err)

			for i, jid := range []string{aliceLID, alice, alicePhone2} {
				require.NoError(t, a.SetClass(t.Context(), jid, in.classes[i]))
			}

			for _, step := range shuffled(src, in.steps) {
				log = append(log, step.name)
				require.NoError(t, step.run(t, a), "seed %d, run %d:\n%s", seed, run, strings.Join(log, "\n"))
			}

			if run == 0 {
				want = orderState(t, a)
			}

			if !t.Run(fmt.Sprintf("seed %d, run %d", seed, run), func(t *testing.T) {
				requireWhole(t, a, in)
				require.Equal(t, want, orderState(t, a))
			}) {
				t.Log(strings.Join(log, "\n"))
			}
		}
	}
}
