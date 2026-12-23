# Handoff: finishing the matterbridge rollout

State on 2026-12-23. This is what a later session (or a person) needs to finish the fork's
rollout for the Cosmos conversation robot and the ai-hub agents. Each item lists who can do it,
the exact step, and how to check it. Upstream work is tracked separately in
[UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md), and the execution record is in epic `matterbridge-d8u`.

## Current state

- `master` is the integration tip. It holds the WhatsApp archive (PR #38, `5d9901be`). `dc/main`
  receives `master` by `--no-ff` merge; on 2026-12-23 that merge is still pending (`dc/main` = `1aca08d5`).
- Release `v1.26.1-dc2` is published, without the archive. A published tag is never moved.
- The local WhatsApp account is paired since 2026-12-21, with a store that does not keep the text of
  messages. The history the phone sent then was not saved, so the account needs one new pairing with
  the archive on.
- The first new pairing, on 2026-12-23, failed: the phone accepted the code, but the bridge closed
  the connection before the confirmation was sent. The previous session was restored; its store,
  `~/.local/share/matterbridge/session-20261221.db`, is kept (`SessionFile` is the path without `.db`).
  The fix is PR #39, **not merged**: it waits for a real pairing.
- The MCP route is declared and disabled in ai-hub (`ai-hub mcp status`). The archive API, the
  MCP tools that read the archive and the confirmed sending are not implemented.
- The cluster deploy (section 3) is still pending. The operator decided on 2026-12-23 that it goes to
  dc-prod: dc-dese is for development and is switched off. The ApplicationSet in `cosmos-gitops` still
  points to dc-dese and must be adjusted (Jira COSM206-453).
- matterbridge-org/matterbridge#270 is closed. The reply must be written by a human maintainer.

## WhatsApp archive and MCP: order to resume

One item at a time. An item is done when it is merged and proven in real use.

| Step | Bead | What proves it |
|---|---|---|
| 1. Pairing fix, PR #39 | `matterbridge-d8u.48` | a real pairing with a new `SessionFile`, done with the operator before the merge |
| 2. History in the archive | `matterbridge-d8u.46` | first date, last date and message count per chat, compared with the phone |
| 3. Read tools of the MCP, over the archive API | `matterbridge-d8u.32` | a real search from an agent; a `personal` or `review` chat never appears |
| 4. Confirmed sending | `matterbridge-d8u.47` | a refused message is not sent; an approved one arrives |
| 5. Route enabled in ai-hub | `matterbridge-d8u.32` | `ai-hub mcp doctor` and a query from two agents |
| 6. Round trip with the MCP tools | `matterbridge-d8u.33` | sent, received and answered through the tools |

Classification of the chats, file download and audio transcription come after step 2, and the daily
backup after them. The operator decided that every chat is kept, that agents only receive chats
classed as `work`, and that each message sent needs the operator's confirmation.

For the pairing: one process per session store, one attempt per approval, and the old store is kept.
See [Pairing with the full history](../protocols/whatsappmulti/README.md#pairing-with-the-full-history).

## Done and integrated

| Repository | PR | What it delivered |
|---|---|---|
| datacosmos-br/matterbridge | #19, #20, #21, #22, #23 | sync with matterbridge-org master; API edit/delete/gateways/stream; webhook bridge; `contrib/matterbridge-hub` (MCP, admin config API, dashboard); vulnerability fixes; non-root image with both binaries; goreleaser v2 config and a release workflow; Cosmos pilot sample config; 12 `upstream/*` branches with PR texts; hub module path `github.com/datacosmos-br/matterbridge/contrib/matterbridge-hub` |
| datacosmos-br/matterbridge | #34, #35, #38 | pairing by phone code, one attempt per socket; nil-pointer panic on a message without a protocol payload; local WhatsApp archive with history, edits, deletes and files |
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

### 1. Release binaries: `v1.26.1-dc2` is published, the next tag is pending

`v1.26.1-dc2` was tagged on 2026-12-21: its Release, Docker and Development workflows are
green and the release page lists the binaries. Do not move a published tag. A new tag is
pending: publish it after PR #39 is merged, so that it has the archive and the pairing fix. The image pin for the cluster lives in `cosmos-gitops` (section 3).

### 2. Create the Vault secret (operator only)

Path `secret/data/cosmos/conversation-robot/matterbridge`, keys `api_token`, `webhook_secret`,
`discord_token`, `hub_admin_token`. The `matterbridge-env` ExternalSecret maps them to the
container environment. Values are created by the operator in Vault, never typed into a repository,
chat or ticket.

Check: `kubectl -n conversation-robot get externalsecret matterbridge-env` shows `SecretSynced`.

### 3. Sync and pair on dc-prod (operator only)

1. After PR #39 is merged, publish a new release tag and pin its image in `cosmos-gitops`: the pinned
   `v1.26.1-dc1` has neither the archive nor the pairing fix. To keep the history, set `ArchiveDir` and
   `FullHistorySync=true` before pairing.
2. Point the ApplicationSet to dc-prod, then sync the conversation-robot application in Argo CD.
3. Both containers start: `kubectl -n conversation-robot get pods` shows `2/2 Running`.
4. Pair WhatsApp: the first start prints a QR code in the matterbridge container log; scan it with
   the pilot number. The session is kept at `/data/whatsapp-pilot`.
5. Invite the Discord bot to the Cosmos server with the permissions the
   [Discord bridge docs](../protocols/discord/README.md) list.
6. Send a message on each side and see it relayed, and see the signed webhook delivery arrive at
   `cosmos-hook`.

Promotion to dc-control follows cosmos-main's AGENTS.md.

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
exercised locally on 2026-12-21 (pairing and the return relay), not in the cluster. The new pairing
with the archive has not succeeded yet.
