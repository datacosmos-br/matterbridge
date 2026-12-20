gateway: add per-user opt-out commands behind UserStorePath

## Summary

Adds an optional `[general] UserStorePath` setting: a sqlite database of user relay preferences, keyed by account and user ID. When it is set, users can send these commands in any bridged channel; the command is answered in that channel and not relayed:

- `!optout`: relay their messages as `[Opt-out User]` with text and attachments redacted
- `!optoutmedia`: relay their text but redact attachments (attachment comments are kept, on their own lines)
- `!optin`: relay their messages normally again

When `UserStorePath` is empty (the default), no command is intercepted and no message is redacted (other settings still apply as usual): the router hook returns immediately when no store is configured.

A store that cannot be opened makes `NewRouter` fail at startup. A message whose sender's preference cannot be read is dropped and logged, so opted-out content never leaks. Bridges that do not report user IDs get an explanatory reply to the commands.

The change is self-contained in `gateway/optout.go` plus a small hook in `gateway/router.go`. It uses the `modernc.org/sqlite` driver already in `go.mod` (no new dependency). The setting and commands are documented in `docs/settings.md` and `matterbridge.toml.sample`, and there is a changelog entry under `# unreleased`.

## Testing

- `go build -tags goolm ./...`
- `go test -count=1 -tags goolm ./gateway/...`: new `gateway/optout_test.go` covers store round-trip and persistence across reopen, per-account isolation, redaction for each status, redaction through `Router.handleUserPreferences`, and that nothing is intercepted or modified without `UserStorePath`
- `golangci-lint run --build-tags=goolm` with the default and `.golangci-incremental.yaml` configs: 0 issues

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
