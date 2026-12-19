Branch: `upstream/config-stringslice2d-absent-v1` (1 commit on master)

## Summary

Fixes #256.

`GetStringSlice2D` logged `GetStringSlice2D: key ... should be an array of strings` for every relayed message when `ReplaceMessages`, `ReplaceNicks` or `ExtractNicks` were simply not configured, because viper returns `nil` for an absent key and the type assertion to `[]any` failed. The lookup happens at both the account and the `[general]` level, so an ordinary config without these settings produced a stream of error lines.

This change:

- returns `nil, false` quietly when the key is absent (the settings are optional);
- rejects a non-array inner entry (for example `[ ["a","b"], "c" ]`) with an error and `nil, false`, the same way a non-string value is already handled, instead of logging and appending an empty pair;
- adds a changelog entry under `# unreleased` / `## Bugfixes` / `general`.

Configured, well-formed values behave as before.

## Testing

- New `bridge/config/config_test.go` (`TestGetStringSlice2D`) covers a valid 2D value, an absent key (asserts no error is logged), a non-array inner entry, a non-string value and a non-array value, counting error log entries with logrus' test hook.
- Without the `config.go` change the test fails on the absent-key case (one error logged where zero are expected) and on the non-array inner entry.
- `go build -tags goolm ./...`
- `go test -tags goolm ./bridge/config/...`
- `golangci-lint run --build-tags=goolm` and `golangci-lint run --build-tags=goolm -c .golangci-incremental.yaml`: 0 issues.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
