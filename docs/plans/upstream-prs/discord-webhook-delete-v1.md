Branch: `upstream/discord-webhook-delete-v1` (1 commit on master)

## Summary

Fixes #42 for the Discord bridge: when a delete event arrives, messages the bridge sent through a webhook are now deleted with the webhook token (`DELETE /webhooks/{id}/{token}/messages/{msg}`), so the bot no longer needs the "Manage Messages" permission for them. Messages whose webhook ID is no longer in the cache (after a restart or an eviction) are still deleted by the bot user, which keeps needing "Manage Messages".

- `transmitter.Delete` deletes a message through the channel's webhook (mirrors the existing `Edit`).
- The bridge remembers the IDs it sent through webhooks in a bounded LRU cache (5000 entries).
- Delete events are routed per message part: a split message is stored as `;`-joined IDs, so each part is deleted through the path that sent it (webhook or bot user). Previously the joined string was passed whole to `ChannelMessageDelete`, and replies, which are sent by the bot user even in webhook mode, still go through the bot user.
- Failures of single parts do not stop the remaining parts; all errors are returned together.

Messages with file uploads still discard their webhook message ID, so they are not deleted through the webhook (unchanged).

## Testing

- `go build -tags goolm ./...`
- `go test -tags goolm ./bridge/discord/...` (new `TestPartitionDeleteIDs`, `TestDeleteWithoutWebhook`)
- `golangci-lint run --build-tags=goolm` and with `-c .golangci-incremental.yaml`: 0 issues

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
