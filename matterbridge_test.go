package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/gateway/dify"
	"github.com/stretchr/testify/require"
)

func TestLinkIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identities.sqlite")

	require.NoError(t, linkIdentity(path, "api.local:user1=alice@corp"))

	store, err := dify.OpenIdentityStore(path)
	require.NoError(t, err)

	defer func() { require.NoError(t, store.Close()) }()

	corp, linked, err := store.Resolve("api.local", "user1")
	require.NoError(t, err)
	require.True(t, linked)
	require.Equal(t, "alice@corp", corp)

	require.ErrorContains(t, linkIdentity("", "api.local:user1=alice@corp"), "IdentityStorePath")
	require.Error(t, linkIdentity(path, "not-a-link"))
}

func TestUnlinkAndListIdentities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identities.sqlite")

	require.NoError(t, linkIdentity(path, "api.local:user1=alice@corp"))
	require.NoError(t, linkIdentity(path, "api.local:user2=bob@corp"))

	var out strings.Builder
	require.NoError(t, listIdentities(path, &out))
	require.Equal(t, "api.local:user1=alice@corp\napi.local:user2=bob@corp\n", out.String())

	removed, err := unlinkIdentity(path, "api.local:user1")
	require.NoError(t, err)
	require.True(t, removed)

	removed, err = unlinkIdentity(path, "api.local:user1")
	require.NoError(t, err)
	require.False(t, removed)

	out.Reset()
	require.NoError(t, listIdentities(path, &out))
	require.Equal(t, "api.local:user2=bob@corp\n", out.String())

	_, err = unlinkIdentity("", "api.local:user1")
	require.ErrorContains(t, err, "IdentityStorePath")

	_, err = unlinkIdentity(path, "not-a-ref")
	require.ErrorIs(t, err, dify.ErrInvalidLink)
}
