package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
)

// TestHandleFilesKeepsSanitizedAttachments checks that an attachment survives
// sanitation: a valid file stays on the message with its sanitized name and is
// placed on the media server, and only a malicious one is dropped.
func TestHandleFilesKeepsSanitizedAttachments(t *testing.T) {
	dir := t.TempDir()
	general := fmt.Sprintf("MediaDownloadPath=%q\nMediaServerDownload=\"https://media.test\"", dir)
	r, _ := newDeleteRouter(t, general)
	gw := r.Gateways["gw"]

	data := []byte("picture")
	tooLong := make([]byte, 300)

	for i := range tooLong {
		tooLong[i] = 'a'
	}

	const fileKey = "file"

	msg := config.Message{Extra: map[string][]any{fileKey: {
		config.FileInfo{Name: "my photo!.png", Data: &data},
		config.FileInfo{Name: string(tooLong), Data: &data},
	}}}

	gw.handleFiles(&msg)

	require.Len(t, msg.Extra[fileKey], 1)

	fi, ok := msg.Extra[fileKey][0].(config.FileInfo)
	require.True(t, ok)
	require.Equal(t, "my_photo_.png", fi.Name)
	require.Equal(t, "https://media.test/"+fi.SHA+"/my_photo_.png", fi.URL)

	media, err := os.OpenRoot(dir)
	require.NoError(t, err)

	defer func() { require.NoError(t, media.Close()) }()

	stored, err := media.ReadFile(filepath.Join(fi.SHA, fi.Name))
	require.NoError(t, err)
	require.Equal(t, data, stored)
}
