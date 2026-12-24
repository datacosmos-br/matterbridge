package bwhatsapp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Regression for the pairing lost on 2026-12-23: whatsmeow sets the device ID
// before it sends the pairing confirmation, so the ID alone must not end the wait.
func TestAwaitPairingWaitsForTheConfirmation(t *testing.T) {
	paired := types.NewJID("5511999990000", types.DefaultUserServer)
	b := newTestBridge()
	b.wc = &whatsmeow.Client{Store: &store.Device{ID: &paired}}

	qrChan := make(chan whatsmeow.QRChannelItem, 2)
	outcome := make(chan error, 1)

	go func() { outcome <- b.awaitPairing(qrChan, time.Minute) }()

	select {
	case err := <-outcome:
		t.Fatalf("stopped waiting before the confirmation was sent: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}

	qrChan <- whatsmeow.QRChannelSuccess

	close(qrChan)

	select {
	case err := <-outcome:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the pairing succeeded")
	}
}

// A pairing that failed, or that nobody completed, must stop with an error
// instead of going on with an unpaired store (matterbridge-d8u.35).
func TestAwaitPairingReportsTheFailure(t *testing.T) {
	failed := whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventError, Error: whatsmeow.ErrNotConnected}

	for name, test := range map[string]struct {
		items []whatsmeow.QRChannelItem
		cause error
		text  string
	}{
		"not completed":       {[]whatsmeow.QRChannelItem{whatsmeow.QRChannelTimeout}, nil, "timeout"},
		"failed":              {[]whatsmeow.QRChannelItem{failed}, whatsmeow.ErrNotConnected, "error"},
		"failed, then closed": {[]whatsmeow.QRChannelItem{failed, whatsmeow.QRChannelTimeout}, whatsmeow.ErrNotConnected, "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			qrChan := make(chan whatsmeow.QRChannelItem, len(test.items))
			for _, item := range test.items {
				qrChan <- item
			}

			close(qrChan)

			err := newTestBridge().awaitPairing(qrChan, time.Minute)

			require.ErrorIs(t, err, errNotPaired)
			assert.Contains(t, err.Error(), test.text)

			if test.cause != nil {
				assert.ErrorIs(t, err, test.cause)
			}
		})
	}
}

// whatsmeow leaves the channel open when another client replaces this one.
func TestAwaitPairingStopsWithoutAnOutcome(t *testing.T) {
	err := newTestBridge().awaitPairing(make(chan whatsmeow.QRChannelItem), 10*time.Millisecond)

	require.ErrorIs(t, err, errNotPaired)
	assert.ErrorIs(t, err, errPairingTimeout)
}

// The login is reported after the pairing, and only its own events end the wait.
func TestFinishPairingWaitsForTheLogin(t *testing.T) {
	b := newTestBridge()
	login := make(chan error, 1)
	handle := b.pairingEvents(login)
	outcome := make(chan error, 1)

	qrChan := make(chan whatsmeow.QRChannelItem, 1)
	qrChan <- whatsmeow.QRChannelSuccess

	close(qrChan)

	go func() { outcome <- b.finishPairing(qrChan, login) }()

	handle(&events.PairSuccess{})

	select {
	case err := <-outcome:
		t.Fatalf("stopped waiting before the login: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	handle(&events.Connected{})
	handle(&events.Connected{}) // a second login must not block the client

	select {
	case err := <-outcome:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the login")
	}
}

// WhatsApp can refuse the connection before or after the pairing: both report why.
func TestPairingReportsARefusal(t *testing.T) {
	for want, evt := range map[string]any{
		"logged out":      &events.LoggedOut{Reason: events.ConnectFailureLoggedOut},
		"banned":          &events.TemporaryBan{Code: events.TempBanSentToTooManyPeople, Expire: time.Hour},
		"some message":    &events.ConnectFailure{Reason: events.ConnectFailureGeneric, Message: "some message"},
		"outdated":        &events.ClientOutdated{},
		"another process": &events.StreamReplaced{},
	} {
		for stage, last := range map[string]whatsmeow.QRChannelItem{
			"before": whatsmeow.QRChannelErrUnexpectedEvent,
			"after":  whatsmeow.QRChannelSuccess,
		} {
			t.Run(want+" "+stage, func(t *testing.T) {
				b := newTestBridge()
				login := make(chan error, 1)
				b.pairingEvents(login)(evt)

				qrChan := make(chan whatsmeow.QRChannelItem, 1)
				qrChan <- last

				close(qrChan)

				err := b.finishPairing(qrChan, login)

				require.ErrorIs(t, err, errLoginRefused)
				assert.Contains(t, err.Error(), want)
			})
		}
	}
}

func TestAwaitLoginTimeout(t *testing.T) {
	assert.ErrorIs(t, awaitLogin(make(chan error), 10*time.Millisecond), errNoLoginAfterPairing)
}

// No pairing code is asked for unless the first item is a QR code.
func TestAwaitFirstCode(t *testing.T) {
	closed := make(chan whatsmeow.QRChannelItem)
	close(closed)

	first := func(item whatsmeow.QRChannelItem) chan whatsmeow.QRChannelItem {
		qrChan := make(chan whatsmeow.QRChannelItem, 1)
		qrChan <- item

		return qrChan
	}

	b := newTestBridge()

	require.NoError(t, b.awaitFirstCode(first(whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode}), time.Second))

	err := b.awaitFirstCode(first(whatsmeow.QRChannelClientOutdated), time.Second)
	require.ErrorIs(t, err, errNotPaired)
	assert.Contains(t, err.Error(), whatsmeow.QRChannelClientOutdated.Event)

	require.ErrorIs(t, b.awaitFirstCode(closed, time.Second), errNoFirstCode)
	assert.ErrorIs(t, b.awaitFirstCode(make(chan whatsmeow.QRChannelItem), 10*time.Millisecond), errNoFirstCode)
}
