package transmitter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeleteWithoutWebhook(t *testing.T) {
	tr := New(nil, "guild", "title", false)

	err := tr.Delete("unknown-channel", "1234")
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}
