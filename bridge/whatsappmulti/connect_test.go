package bwhatsapp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

// Regression for the nil-pointer panic in Connect after the QR channel closed
// without a scan (matterbridge-d8u.35): without a paired device the code must
// stop with an error instead of reconnecting and dereferencing the nil store.
func TestRequirePairedAfterQRRefusesUnpairedStore(t *testing.T) {
	b := newTestBridge()
	b.wc = &whatsmeow.Client{Store: &store.Device{}}

	err := b.requirePairedAfterQR()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "before the deadline")
}

func TestRequirePairedAfterQRAcceptsPairedStore(t *testing.T) {
	b := newTestBridge()
	paired := types.NewJID("556196952011", types.DefaultUserServer)
	b.wc = &whatsmeow.Client{Store: &store.Device{ID: &paired}}

	assert.NoError(t, b.requirePairedAfterQR())
}

func TestWaitForQRConsumesFirstItem(t *testing.T) {
	ch := make(chan whatsmeow.QRChannelItem, 1)
	ch <- whatsmeow.QRChannelItem{Event: "code"}

	assert.True(t, waitForQR(ch, time.Second))
}

func TestWaitForQRNilChannel(t *testing.T) {
	assert.False(t, waitForQR(nil, 10*time.Millisecond))
}

func TestWaitForQRClosedChannel(t *testing.T) {
	ch := make(chan whatsmeow.QRChannelItem)
	close(ch)

	assert.False(t, waitForQR(ch, time.Second))
}

func TestWaitForQRTimeout(t *testing.T) {
	assert.False(t, waitForQR(make(chan whatsmeow.QRChannelItem), 10*time.Millisecond))
}
