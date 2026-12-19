discord: bridge threads of forum channels with ForumID

## Summary

Forum posts in Discord are threads, and webhooks can only live on the forum
channel itself. Bridging a forum post therefore needs the forum's webhook with
the thread passed as `thread_id` on every execute and edit call. Today,
`AutoWebhooks` tries to create a webhook on the thread and fails, and a
`WebhookURL` ending in `?thread_id=` does not work (the query string ends up
in the webhook token).

This adds a `ForumID` gateway channel option:

- When `ForumID` is set, `channel` is the thread ID and `ForumID` is the forum
  channel that owns the webhook.
- `transmitter.Send` and `transmitter.Edit` take a thread ID; sends use
  `WebhookThreadExecute`, edits add `?thread_id=` to the webhook message URL.
  An empty thread ID keeps today's behaviour for regular channels.
- Webhook registration moves out of `Connect` into `registerChannelWebhooks`:
  a `WebhookURL` is registered under the forum ID, and with `AutoWebhooks`
  several threads of one forum share one forum webhook.
- Docs (`docs/protocols/discord/settings.md`), `matterbridge.toml.sample` and
  the changelog are updated.

Receiving messages from a thread already works with the thread ID alone.

Ported from 42wim/matterbridge#1914 (thanks Tom Kunze, credited as co-author).

## Testing

- `go build -tags goolm ./...`
- `go test -count=1 -tags goolm ./bridge/discord/...`: new tests
  `TestForumThreadTarget`, `TestRegisterChannelWebhooksOfForumThreads`,
  `TestWebhookMessageURI` and `TestEditWithoutWebhook`.
- `golangci-lint run --build-tags=goolm`, both with the default config and
  with `-c .golangci-incremental.yaml`: 0 issues.
- Checked that the new tests fail with the non-test changes removed.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
