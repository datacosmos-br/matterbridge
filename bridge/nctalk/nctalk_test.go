package nctalk

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReplyTo(t *testing.T) {
	assert.Equal(t, 42, replyTo("42"))

	// No parent, or a parent that is not a Talk message ID.
	assert.Equal(t, 0, replyTo(""))
	assert.Equal(t, 0, replyTo("msg-parent-not-found"))
	assert.Equal(t, 0, replyTo("other-protocol 42"))
}
