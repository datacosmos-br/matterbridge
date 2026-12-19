# webhook: add an outbound bridge that POSTs signed messages

Branch: `upstream/webhook-bridge-v1` (1 commit on master)

## Summary
A new `webhook` bridge delivers every message of its gateways as JSON (the api bridge's fields) to one URL. With `Secret` set (`whsec_...`), each delivery carries `Webhook-Id`, `Webhook-Timestamp` and `Webhook-Signature` per [Standard Webhooks](https://www.standardwebhooks.com/); the signer is checked against the specification's test vector. Settings: `URL` (required, absolute http/https), `Secret`, `Timeout` (default 10s). The delivery client is derived from the gateway's, so `http_proxy` is honoured. Failed deliveries are returned to the gateway and logged; nothing is retried. It can be excluded with the `nowebhook` build tag.

## Testing
- `go build -tags goolm ./...`, `go test -tags goolm ./...`
- `golangci-lint run --build-tags=goolm` (default and `.golangci-incremental.yaml`): 0 issues

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
