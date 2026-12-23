# Handoff: finishing the matterbridge rollout

State on 2026-12-21. This is what a later session (or a person) needs to finish the fork's
rollout for the Cosmos conversation robot and the ai-hub agents. Each item lists who can do it,
the exact step, and how to check it. Upstream work is tracked separately in
[UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md).

Update 2026-12-20: `dc/main` and `master` converged at `6d649b4c` (both pushed), so the image
tag must be cut from that tip, not from an older `master`. The local WhatsApp pairing was
reported done by the operator; the cluster session (`/data/whatsapp-pilot`, section 3) is still
pending, and no process was running at the time of this update. The MCP route is still declared
and disabled (`ai-hub mcp status`); the remaining work is tracked in epic `matterbridge-d8u`.

Update 2026-12-21 (end of day): `dc/main` = `master` = `origin/dc/main` at `22c3ca04`,
clean tree. PRs #34 (pairing by phone
code, one attempt per socket, whatsmeow upgrade) and #35 (nil-pointer panic in
`handleMessage` on a message without a protocol payload) are merged with CI green. The
Release `v1.26.1-dc2` is published: release page, Docker image and Development workflows
green (a published tag is never moved). The local WhatsApp pairing is done: device
`556196952011:73`, store `~/.local/share/matterbridge/session-20261221.db`, 389 groups, one
process; the WhatsApp -> API return was proven with a third-party group message read from
`GET http://127.0.0.1:4242/api/messages`. The store showed intermittent `SQLITE_BUSY` during
history sync (journal mode `delete`) that has not recurred since. The MCP route is still
declared and disabled (`ai-hub mcp status`). The cluster session (`/data/whatsapp-pilot`,
section 3) is still pending. `#270` remains closed and the operator decided to reopen it;
the reply must be written by a human maintainer.

Update 2026-12-23: with `ArchiveDir` set, the WhatsApp bridge keeps a private archive of every chat (also
`FullHistorySync` and `BackfillPerHour`; see [the protocol docs](../protocols/whatsappmulti/README.md#archive)).
It replaces `HistoryFile` and `HistoryThrottleMS`, which are removed. The history of the running
account was not saved at its pairing of 2026-12-21, so it needs one new pairing with a new
`SessionFile`, the archive on and the operator holding the phone. `session-20261221.db` is kept.
The MCP tools that read the archive and the confirmed sending are not implemented yet.

## Done and integrated

| Repository | PR | What it delivered |
|---|---|---|
| datacosmos-br/matterbridge | #19, #20, #21, #22, #23 | sync with matterbridge-org master; API edit/delete/gateways/stream; webhook bridge; `contrib/matterbridge-hub` (MCP, admin config API, dashboard); vulnerability fixes; non-root image with both binaries; goreleaser v2 config and a release workflow; Cosmos pilot sample config; 12 `upstream/*` branches with PR texts; hub module path `github.com/datacosmos-br/matterbridge/contrib/matterbridge-hub` |
| datacosmos-br/cosmos-gitops | #358 | `manifests/conversation-robot/`: image `ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1`, `matterbridge-hub` sidecar on port 8090, `matterbridge-env` ExternalSecret, TCP probes |
| datacosmos-br/cosmos-main | #495, #497 | conversation-robot runbook; `apps/cosmos-gitops` pointer at `d65af8c` |
| datacosmos-br/matterbridge | #11, #13, #14, #17, #18 | the five copies of upstream PRs that were open on the fork, with their review findings fixed: Telegram over MTProto, reaction bridging, attachment handling, discordgo 0.29.0, XMPP replies and reactions |
| datacosmos-br/ai-hub | #2841, #2843, #2845 | dormant `matterbridge` MCP route in `config/mcp.yaml`; two red tests on `dev` fixed; the `matterbridge-hub` mise tool (Go backend, installed from source, gated on `MATTERBRIDGE_API_TOKEN`) |

Both ai-hub PRs are now merged: **#2845** (2026-12-19 16:29Z) and **#2847** (2026-12-19 17:41Z,
merge `6c941128`). The MCP route stays disabled until the deploy provides its two credentials
and the route is enabled in `src/ai_hub/config/mcp.yaml`, as described in section 4.

### What changed for operators on 2026-12-19

- **Telegram is a breaking change** (PR #11). The bridge now connects over MTProto. Every
  telegram account needs `ApiID` and `ApiHash` (from <https://my.telegram.org/apps>) and should
  set `SessionFile`. `Token` and channel IDs are unchanged. See
  [docs/protocols/telegram](../protocols/telegram/README.md). The Cosmos pilot has no telegram
  account, so its deployment does not change.
- **XMPP uses a forked library** (PR #18). `go.mod` replaces `github.com/xmppo/go-xmpp` with
  `github.com/sh4sh/go-xmpp` at `485ad27aa55a`, a personal fork, because replies (XEP-0461) and
  reactions (XEP-0444) are not in a go-xmpp release. Planned: fork it to
  `marlon-costa-dc/go-xmpp` (a person must click Fork, with "Copy the master branch only"
  unticked) and point the `replace` there; drop the `replace` when go-xmpp releases the types.
- **Reactions** are bridged when a bridge sets `Reactions=true` (PR #13); see `docs/settings.md`.

## Remaining work, in order

### 1. Release binaries: done with `v1.26.1-dc2`

`v1.26.1-dc2` was tagged on 2026-12-21: its Release, Docker and Development workflows are
green and the release page lists the binaries. Do not move a published tag; the next release
is a new tag. The image pin for the cluster lives in `cosmos-gitops` (section 3).

### 2. Create the Vault secret (operator only)

Path `secret/data/cosmos/conversation-robot/matterbridge`, keys `api_token`, `webhook_secret`,
`discord_token`, `hub_admin_token`. The `matterbridge-env` ExternalSecret maps them to the
container environment. Values are created by the operator in Vault, never typed into a repository,
chat or ticket.

Check: `kubectl -n conversation-robot get externalsecret matterbridge-env` shows `SecretSynced`.

### 3. Sync and pair on dc-dese (operator only)

1. Sync the conversation-robot application in Argo CD on dc-dese.
2. Both containers start: `kubectl -n conversation-robot get pods` shows `2/2 Running`.
3. Pair WhatsApp: the first start prints a QR code in the matterbridge container log; scan it with
   the pilot number. The session is kept at `/data/whatsapp-pilot`.
4. Invite the Discord bot to the Cosmos server with the permissions the
   [Discord bridge docs](../protocols/discord/README.md) list.
5. Send a message on each side and see it relayed, and see the signed webhook delivery arrive at
   `cosmos-hook`.

Promote to dc-prod and dc-control only after dc-dese is accepted, as cosmos-main's AGENTS.md describes.

### 4. Enable the MCP route (ai-hub#2845 and #2847 are merged)

1. The hub installer is on `dev`; nothing else is pending on the ai-hub side for the module.
2. Settled in CI: mise resolves the untagged hub module to a pseudo-version of the newest
   `master` commit, so no module tag is needed.
3. Once the deploy provides `MATTERBRIDGE_API_URL` (the API bridge's URL, reachable from the
   agents' host) and `MATTERBRIDGE_API_TOKEN` (`api_token` above) to the ai-hub hosts, set
   `enabled: true` on the `matterbridge` entry of `src/ai_hub/config/mcp.yaml`, update
   `test_matterbridge_route_projects_its_operator_variables` (it asserts the route is disabled)
   and `docs/mcp.md`, and land it as an ai-hub PR. Both credentials are required, and enabling the
   route before they exist fails the gateway on every host.

Check: `ai-hub mcp` lists the `matterbridge` route as available, and an agent can call its
`gateways` tool.

### 5. Upstream (a person only)

Reopen matterbridge-org/matterbridge#270 (it was closed on 2026-12-19 without an acceptance)
in your own words and, once upstream agrees, open the prepared PRs. See
[UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md). Upstream does not accept PRs written by an LLM
and asks for disclosure of any LLM use.

## Not verified anywhere yet

Not verified: the cluster, Vault, Argo CD, the MCP route on a host, and the real chat accounts
other than WhatsApp - Discord, Telegram over MTProto (needs `ApiID`/`ApiHash` and a bot), XMPP
replies and reactions, and Matrix reactions - were only exercised by unit tests. WhatsApp was
exercised locally on 2026-12-21 (pairing and the return relay), not in the cluster.
