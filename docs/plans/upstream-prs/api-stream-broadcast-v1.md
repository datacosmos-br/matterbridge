# api: broadcast every message to every /api/stream client

Branch: `upstream/api-stream-broadcast-v1` (2 commits on master)

## Summary
Connected `/api/stream` clients took turns reading one shared buffer, so each saw only part of the traffic, and a stream emptied the buffer read by `/api/messages`. Each stream client now has its own queue of 100 messages and receives every message sent after it connected. A slow client drops its oldest queued message, so it keeps the newest 100. The stream subscribes before sending its greeting, so no message is lost right after connecting, and the shared line buffer race reported by `go test -race` is gone. `msg_delete` events are not sent to API consumers (unchanged, now documented).

## Testing
- `go build -tags goolm ./...` and `go test -tags goolm -race ./bridge/api/`, `go test -tags goolm ./...`
- `golangci-lint run --build-tags=goolm` (default and `.golangci-incremental.yaml`): 0 issues
- Each new test fails without its fix.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
