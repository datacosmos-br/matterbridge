package bwhatsapp

import (
	"testing"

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
	assert.Contains(t, err.Error(), "before a device was paired")
}

func TestRequirePairedAfterQRAcceptsPairedStore(t *testing.T) {
	b := newTestBridge()
	paired := types.NewJID("556196952011", types.DefaultUserServer)
	b.wc = &whatsmeow.Client{Store: &store.Device{ID: &paired}}

	assert.NoError(t, b.requirePairedAfterQR())
}
