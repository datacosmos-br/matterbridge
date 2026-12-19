# Webhook (outbound)

The `webhook` bridge POSTs every message of its gateways to one HTTP endpoint. It only
sends: to post into a gateway, use the [api bridge](../../api/README.md).

Each delivery is one JSON message, with the same fields as the api bridge (`text`,
`username`, `gateway`, `channel`, `event`, `id`, ...), and these headers, as specified by
[Standard Webhooks](https://www.standardwebhooks.com/):

- `Webhook-Id`: unique id of the delivery (`msg_<hex>`). Use this header as the delivery
  identifier: the payload `id` is the original message id, empty for a new message and,
  for an edit or delete, the `Webhook-Id` of the original message's delivery
- `Webhook-Timestamp`: Unix seconds when it was sent
- `Webhook-Signature`: `v1,<base64 HMAC-SHA256>` of `<id>.<timestamp>.<body>`, present
  only when `Secret` is set

Verify deliveries with any Standard Webhooks library, using the same `Secret`.

A delivery that fails (network error, timeout or a non-2xx answer) is logged by the
gateway and not retried.

## Settings

### URL

Endpoint that receives the deliveries.

Setting: **REQUIRED** \
Format: string \
Example: `URL="https://hooks.example.com/matterbridge"`

### Secret

Signing secret, `whsec_` followed by base64. Keep it out of the file: set it with the
environment variable `MATTERBRIDGE_WEBHOOK_<NAME>_SECRET` (for `[webhook.hub]`:
`MATTERBRIDGE_WEBHOOK_HUB_SECRET`). Without it, deliveries are unsigned.

Setting: OPTIONAL \
Format: string \
Example: `Secret="whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"`

### Timeout

Seconds before one delivery is abandoned.

Setting: OPTIONAL (default 10) \
Format: integer \
Example: `Timeout=10`

## Gateway

Add the account to a gateway as `out`; the channel name is free text and is sent as the
message `channel`:

```toml
[webhook.hub]
URL="https://hooks.example.com/matterbridge"

[[gateway.out]]
account="webhook.hub"
channel="hub"
```
