# Upstream tracking (datacosmos fork)

State on 2026-12-20. This file is the
record of what is still external: branches proposed (or proposable) to
matterbridge-org/matterbridge, related upstream issues, and known follow-ups.

## Upstream conversation

- matterbridge-org/matterbridge#270: our first-contact issue (AI usage disclosed).
  A maintainer replied that it "smells automated agent authored". The answer must come
  from a human maintainer of this fork; no upstream PR is opened before upstream agrees.
- Status 2026-12-21: #270 was **closed on 2026-12-19 13:15Z without an acceptance**. The
  operator reaffirmed on 2026-12-21 the decision to reopen the conversation. Reopening needs a
  reply written by a human maintainer of the fork (upstream asked for a human answer); the
  draft lives in bead `matterbridge-d8u.26`. The branches below stay until the upstream
  outcome; none is deleted before it.

## Branches kept for upstream PRs

Each branch is based on upstream master `3b90c8d4` (the three `api-*` branches carry two
commits, and `gateway-persistent-msgmap-v1` is stacked on `gateway-brmsgid-delete-v1`), with its
PR text, including the LLM usage disclosure, in `docs/plans/upstream-prs/<branch>.md`.
A human maintainer of this fork reviews each one, sets the author, and opens the PR
(`gh pr create -R matterbridge-org/matterbridge --base master --head datacosmos-br:upstream/<branch>`)
only once upstream agrees in #270. When upstream merges or rejects one, delete the branch.

| Branch | Change | Upstream reference |
|---|---|---|
| `upstream/config-stringslice2d-absent-v1` | stop logging unset 2D string settings as errors | #256 |
| `upstream/whatsappmulti-nil-contextinfo-v1` | fix nil-pointer panics in whatsappmulti | #264 |
| `upstream/whatsappmulti-stickers-v1` | relay WhatsApp stickers as webp | — |
| `upstream/discord-webhook-delete-v1` | delete webhook-sent messages with the webhook token | #42 |
| `upstream/discord-forum-threads-v1` | Discord forum threads via `ForumID` (send and edit) | 42wim#1914 |
| `upstream/gateway-brmsgid-delete-v1` | serializable `BrMsgID`; a delete on any copy reaches the source and the other copies | #42 |
| `upstream/gateway-persistent-msgmap-v1` | optional sqlite message map (`PersistentMessageStorePath`); stacked on `gateway-brmsgid-delete-v1` | #142 |
| `upstream/gateway-optout-v1` | `!optout`, `!optoutmedia`, `!optin` behind `UserStorePath` | — |
| `upstream/api-gateways-v1` | `GET /api/gateways` | — |
| `upstream/api-edit-delete-v1` | edit and delete through the api bridge by `id` | — |
| `upstream/api-stream-broadcast-v1` | `/api/stream` gives every client its own copy of each message (100-message queue per client, oldest dropped when full; deletes are not streamed) | — |
| `upstream/webhook-bridge-v1` | outbound `webhook` bridge with Standard Webhooks signatures | — |

Not split out: WhatsApp reactions (upstream #284, adopted below, covers them) and the
fork's delete echo suppression (`DeleteEchoWindow`), a follow-up to the brmsgid branch.

The embedded Dify summaries and identity store were removed on 2026-12-19: per
cosmos-main ADR-145 matterbridge is transport only, and summaries/identity belong to an
external agent that reaches the bridge through its API, webhooks and MCP. The MCP sidecar
lives in `contrib/matterbridge-hub`.

Adopted from upstream ahead of merge: #139 (matrix), #170 (discord attachments), #283,
#176, #177, #217, #229, #284. Drop the duplicates when upstream merges them.

Reviewed on 2026-12-19 and not adopted: #135 (conflicts with this fork); skipped: #174,
#223, #134, #288.

## Known follow-ups

Reconciled on 2026-12-20 against `dc/main`:

- Integration line: **converged** on 2026-12-20. `dc/main` and `master` are both
  `6d649b4c`; the image tag must be cut from this tip so it contains `.29-.31`.
- Dify runtime (matterbridge-d8u.25): **closed as superseded** on 2026-12-19. Embedded
  Dify was removed (cosmos-main ADR-145); summaries and identity belong to an external
  agent over the API, webhooks or MCP.
- Graceful shutdown: **resolved** (`739b3366`, bead matterbridge-d8u.4):
  `matterbridge.go` handles SIGINT/SIGTERM, stops the bridges and closes the
  stores; a local smoke run exits 0 after SIGTERM.
- Discord webhook file uploads: **resolved** (`a6b7f345`, bead
  matterbridge-d8u.5): `webhookSendFilesOnly` records the message IDs and
  `deleteMessage` deletes them through the webhook token.
- Teams meeting webhook and Google Meet: decided 2026-12-18 (bead
  matterbridge-d8u.6) **not to build for now**. No consumer code exists outside
  the frozen legacy branch, and both need external credentials (Graph app
  registration, Google Workspace).
- Deployment: the Cosmos pilot is described in `docs/deploy/cosmos-pilot/` and
  deployed by cosmos-gitops `manifests/conversation-robot/`; it still needs the
  published image, the Vault secret, an Argo CD application and a WhatsApp
  session in the cluster (the local pairing is separate). Tracked in matterbridge-d8u.24;
  owner: operator.
- Harvest source: the 42wim-era contributor branches that still had unique
  commits are listed in the legacy record; their commits remain fetchable by SHA
  from the GitHub fork network, and the old fork is frozen as
  `legacy/datacosmos-2026-11` (tag `legacy-datacosmos-2026-11-07`).
