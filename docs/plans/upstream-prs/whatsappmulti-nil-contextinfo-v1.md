Branch: `upstream/whatsappmulti-nil-contextinfo-v1` (1 commit on master)

## Summary

whatsappmulti: stop panicking on nil protobuf fields. Fixes #264.

Several code paths dereferenced optional protobuf fields or indexed an empty slice, which crashed the event handler or the whole process:

- `handleDelete` dereferenced `Key.Participant`, which WhatsApp only sets when a group admin revokes someone else's message. Every revoke in a direct chat, and every group member deleting their own message, panicked. The author of the revoked message is now taken from the participant when present and from the revoke's sender otherwise. The deletion is relayed on the chat the event arrived in, because the key's `RemoteJID` names the chat from the sender's point of view (our own JID in a direct chat). An invalid revoke is logged instead of being relayed with a bogus ID.
- `handleMessage` dereferenced `ProtocolMessage.Type` without a nil check.
- `getParentIdFromCtx` dereferenced `ContextInfo.Participant` when only the stanza ID was set. Such a quote has no known author, so it now yields no parent.
- The text, image, video, audio and document handlers now read the context participant through the nil-safe getters.
- `Send` indexed `Extra["file"][0]` whenever the key was present, but some bridges (stoat, for example) send an empty attachment list with every text message.

## Testing

- `go build -tags goolm ./...`
- `go test -tags goolm ./bridge/whatsappmulti/...`: new table tests in `helpers_test.go` cover `getParentIdFromCtx` with nil/partial `ContextInfo` and the revoked-message ID derivation (with and without a participant, direct chat and group, missing ID, invalid participant).
- `golangci-lint run --build-tags=goolm` and `golangci-lint run --build-tags=goolm -c .golangci-incremental.yaml`: 0 issues.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
