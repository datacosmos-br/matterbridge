# Bridge parity matrix (baseline AI/search)

State on 2026-12-18 (`dc/main`). Method: per-bridge code inspection for the
baseline capabilities of the recovered parity plan (text, reply/quote, file,
delete/edit, threads, captions, reactions) plus the existing unit tests. It is a
code-presence audit, not a runtime proof: a checkmark means the capability is
implemented somewhere in the bridge, not that every path works.

- Text: every bridge implements `Send` for text; it is the contract minimum.
- Reply: `ParentID` is read or written by the bridge.
- File: handles `Extra["file"]` / `config.FileInfo`.
- Delete: emits or consumes `config.EventMsgDelete`.
- Edit: `EventMsgEdit` is emitted by discord, slack, telegram, matrix,
  mattermost, fluxer and whatsappmulti, and consumed (edited by ID) by
  discord, slack, telegram, matrix, mattermost, rocketchat, zulip, fluxer and
  whatsappmulti.
- Reactions: emits or consumes reaction events.
- Threads: thread/forum identifiers in the bridge code.
- Captions: the text/comment relayed together with the media (WhatsApp also
  reads native media captions).
- Tests: unit test files in the bridge package.

| Bridge | Reply | File | Delete | Threads | Captions | Reactions | Tests |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| api | ✓ | ✓ | ✓ | – | – | – | – |
| discord | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| fluxer | ✓ | ✓ | ✓ | ✓ | – | – | – |
| irc | – | ✓ | ✓ | ✓ | ✓ | – | ✓ |
| mastodon | ✓ | ✓ | ✓ | – | – | – | – |
| matrix | ✓ | ✓ | ✓ | – | ✓ | – | ✓ |
| mattermost | ✓ | ✓ | ✓ | ✓ | – | ✓ | – |
| msteams | ✓ | ✓ | – | ✓ | ✓ | – | ✓ |
| mumble | – | ✓ | – | – | – | – | ✓ |
| nctalk | ✓ | ✓ | ✓ | – | – | – | ✓ |
| rocketchat | – | ✓ | ✓ | – | – | – | – |
| slack | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| sshchat | – | ✓ | ✓ | – | – | – | – |
| stoat | – | ✓ | ✓ | – | – | – | – |
| telegram | ✓ | ✓ | ✓ | ✓ | ✓ | – | – |
| vk | ✓ | ✓ | ✓ | – | – | – | ✓ |
| whatsappmulti | ✓ | ✓ | ✓ | – | ✓ | ✓ | ✓ |
| xmpp | – | ✓ | ✓ | ✓ | ✓ | – | – |
| zulip | – | ✓ | ✓ | – | – | – | – |

## Gaps (tracked)

- **Edit protocol**: `EventMsgEdit` exists and is targeted through the message
  map. Bridges without edit support still post the new text as a message.
- **Reactions**: the gateway relays `EventReaction` to bridges that declare
  `bridgemap.ReactionSupport` (discord, slack, whatsappmulti, mattermost on the
  receive side). Reaction removals are not relayed. Upstream PR #189
  (Reactions) is still open and only covers XMPP.
- **Test coverage**: 9 of 19 bridges have unit tests (discord, irc, matrix,
  msteams, mumble, nctalk, slack, vk, whatsappmulti).
- **Reply**: api passes the JSON field through; nctalk and vk read/write native
  parents. irc, mumble, sshchat and zulip have no per-message reply (zulip
  threads by topic); the current stoat (lightning), rocketchat and xmpp
  (go-xmpp) SDKs do not expose one.
- **File**: msteams uploads to the channel files folder and references the
  item; live Graph proof needs Teams credentials.
- **Delete**: vk deletes conversation message IDs; mumble has no message
  delete operation in the protocol (documented in the bridge).
- **Threads**: whatsappmulti has none, the WhatsApp protocol has no thread
  concept; discord, slack and msteams map threads/replies.

Maintenance priority per the plan: Discord, Slack, WhatsApp, Teams, Meet.
