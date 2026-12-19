# api: list the gateways of the API account with GET /api/gateways

Branch: `upstream/api-gateways-v1` (2 commits on master)

## Summary
Clients had to know gateway names out of band. `GET /api/gateways` returns the enabled gateways that include this API account, with only gateway, account and channel identifiers and their direction (no other configuration, following the feedback on #211/#212). Channels are reported as the router builds them: api accounts on `api`, irc channels lowercased, a channel under several directions merged into one `inout` entry, and samechannel gateways included.

## Testing
- `go build -tags goolm ./...` and `go test -tags goolm -race ./bridge/api/`, `go test -tags goolm ./...`
- `golangci-lint run --build-tags=goolm` (default and `.golangci-incremental.yaml`): 0 issues
- The normalisation, merge and samechannel tests fail without the second commit's behaviour.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
