Branch: `upstream/gateway-brmsgid-delete-v1` (1 commit on master)

## Summary

Fixes #42 (upstream 42wim#1991): a message relayed from bridge A to B and C and then deleted on B was not deleted anywhere else, because the gateway looked up B's message ID as if it were the original and sent the delete with an empty ID.

- `BrMsgID` now holds plain exported values (`Protocol`, `DestName`, `ChannelID`, `ID`) instead of a `*bridge.Bridge`, so it can be serialized; the #342 lookup still matches on protocol, bridge name and channel ID.
- The in-memory LRU message cache now stores a `RelayedMsg` (`Source` plus `Copies`), so the gateway knows on which bridge and channel the original message lives.
- A delete of a relayed copy is resolved to its original via `FindCanonicalMsgID` and sent to the source message and to the other copies; a destination without a copy is skipped. Every other event, and a delete of the source message, keep the existing behaviour.

## Testing

- `go build -tags goolm ./...`
- `go test -tags goolm ./gateway/...`: the new `gateway/delete_test.go` relays through a real `Router` with three recording bridges. It checks that a delete on a copy reaches the source and the other copy, and that a delete on the source still reaches both copies. The first test fails without the change.
- `golangci-lint run --build-tags=goolm` and `-c .golangci-incremental.yaml`: 0 issues.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
