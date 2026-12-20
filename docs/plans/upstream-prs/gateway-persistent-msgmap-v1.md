gateway: optionally persist the message map in sqlite (#142)

## Summary

Depends on `gateway-brmsgid-delete-v1` (serializable `BrMsgID`, `RelayedMsg{Source, Copies}`); review that PR first, this branch is stacked on it.

The message map (which relayed copy on each destination belongs to which source message) only lives in an in-memory LRU, so after a restart edits, deletes and replies to earlier messages are no longer relayed (#142).

- New general setting `PersistentMessageStorePath`: each gateway keeps its map in `<dir>/<gateway name>.sqlite` (WAL mode). The directory is created if needed; matterbridge refuses to start if a database cannot be opened.
- New general setting `PersistentMessageStoreSize` (default 5000, like the LRU): the messages added longest ago are deleted beyond it. A negative value is rejected at startup.
- When `PersistentMessageStorePath` is empty, the gateway uses the same 5000-entry in-memory LRU as before.
- The gateway reads the map through a small `messageMap` interface (LRU or sqlite). The sqlite map stores the JSON-encoded `RelayedMsg` (source and copies) and indexes every copy ID, so `FindCanonicalMsgID` does not need a full scan.
- Driver: `modernc.org/sqlite`, pure Go (no cgo). It is already a direct dependency (whatsappmulti), so `go.mod` is unchanged.
- Documented in `docs/settings.md` (General) and `matterbridge.toml.sample`, with a changelog entry.

## Testing

- `go build -tags goolm ./...`
- `go test -count=1 -tags goolm ./gateway/...`: new tests show that a delete of a copy relayed before a gateway restart still reaches the source and the other copy, that without the setting the map is the in-memory LRU, that the size bound keeps only the newest messages, and that a negative size is rejected. The restart test fails when the sqlite map is replaced by the LRU.
- `golangci-lint run --build-tags=goolm` with the default config and with `.golangci-incremental.yaml`: 0 issues.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
