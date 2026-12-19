package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

// messageIDBytes is the random length of the IDs given to new API messages.
const messageIDBytes = 16

var errDeleteWithoutID = errors.New("a msg_delete event needs the id of the message to delete")

// assignMessageID gives a new API message an ID, so the client can later edit
// it (post again with the same id and new text) or delete it (post the id
// with event msg_delete). A message that already carries an id is an edit or
// delete of the message the API returned that id for.
func assignMessageID(message *config.Message) error {
	if message.ID != "" {
		return nil
	}

	if message.Event == config.EventMsgDelete {
		return errDeleteWithoutID
	}

	id := make([]byte, messageIDBytes)

	_, err := rand.Read(id)
	if err != nil {
		return fmt.Errorf("generating message id: %w", err)
	}

	message.ID = hex.EncodeToString(id)

	return nil
}
