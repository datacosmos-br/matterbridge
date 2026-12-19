whatsappmulti: relay stickers as webp image attachments

## Summary

Sticker messages received from WhatsApp were silently dropped: `handleMessage`
had no case for `StickerMessage`. This change downloads them like other media and
hands them to the gateway as file attachments.

- WhatsApp stickers are always static or animated WebP images, so the file is named
  `<message ID>.webp`. Stickers carry no caption.
- The sender, channel, avatar, message ID and reply parent are filled the same way as
  for image messages.
- The download (`handleStickerMessage`) and the gateway relay (`relaySticker`) are
  split, so the relay can be tested without a live WhatsApp client.
- Changelog line under `# unreleased` (whatsapp) and a short "Stickers" section in
  `docs/protocols/whatsappmulti/README.md`.

## Testing

- New `TestRelayStickerSendsWebpAttachment` in `bridge/whatsappmulti/handlers_test.go`:
  relays a sticker and checks that the gateway message carries one `<id>.webp` file
  with the downloaded bytes, no caption, and the sender's contact name.
- `go build -tags goolm ./...`
- `go test -count=1 -tags goolm ./bridge/whatsappmulti/...`
- `golangci-lint run --build-tags=goolm` with `.golangci.yaml` and with
  `.golangci-incremental.yaml`: 0 issues for both.

## LLM usage disclosure
This change was prepared with the help of an LLM coding assistant (Claude Code) and was reviewed, tested and is submitted by me. I can explain and maintain every line.
