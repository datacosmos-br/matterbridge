# api: edit and delete posted messages by id

Branch: `upstream/api-edit-delete-v1` (2 commits on master)

## Summary
The API cleared the id of every incoming message, so a message posted through it could never be edited or deleted. A new message now gets a random id, returned in the POST response and echoed to the websocket sender. Posting that id again with new text edits every relayed copy; posting it with `"event":"msg_delete"` deletes them. A `msg_delete` without an id is rejected with 400. Edits and deletes use the gateway's existing in-memory message map, so they work while the original is still in it.

## Testing
- `go build -tags goolm ./...` and `go test -tags goolm -race ./bridge/api/`, `go test -tags goolm ./...`
- `golangci-lint run --build-tags=goolm` (default and `.golangci-incremental.yaml`): 0 issues
- The edit/delete and websocket echo tests fail without their changes.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
