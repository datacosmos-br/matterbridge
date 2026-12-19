# Upstream tracking (datacosmos fork)

State on 2026-11-07, after PR #3 integrated everything into `master`; follow-ups
reconciled against `dc/main` on 2026-12-19. This file is the record of what is still
external: branches proposed (or proposable) to matterbridge-org/matterbridge,
related upstream issues, and known follow-ups.

## Upstream conversation

- matterbridge-org/matterbridge#270: our first-contact issue (AI usage disclosed).
  A maintainer replied that it "smells automated agent authored". The answer must come
  from a human maintainer of this fork; no upstream PR is opened before upstream agrees.

## Branches kept for upstream PRs

Each is one commit on upstream master, already merged into our `master`. Open a PR with
`gh pr create -R matterbridge-org/matterbridge --base master --head datacosmos-br:<branch>`
only if upstream accepts it. When upstream merges or rejects one, delete the branch.

| Branch | Change | Upstream reference |
|---|---|---|
| `upstream/config-stringslice2d-absent-v1` | stop logging unset 2D string settings as errors | #256 |
| `upstream/whatsappmulti-nil-contextinfo-v3` | fix nil-pointer panics in whatsappmulti | #264 |
| `upstream/discord-webhook-delete-v2` | delete webhook-sent messages with the webhook token | #42 |
| `upstream/discord-forum-threads-v6` | Discord forum threads via `ForumID` (stacked on the delete branch) | 42wim#1914 |
| `upstream/whatsappmulti-stickers-v2` | relay WhatsApp stickers | — |
| `upstream/whatsappmulti-reactions-v2` | relay WhatsApp reactions | #189 (draft) |

Fork-only (not proposed): persistent message map and opt-out (`gateway/messagemap.go`,
`gateway/optout.go`), cross-platform delete propagation, Dify summaries and identity
(`gateway/dify`, `docs/dify.md`), governance and `make` tooling.

Adopted from upstream ahead of merge: #139 (matrix), #170 (discord attachments). Drop the
duplicates when upstream merges them.

## Known follow-ups

Reconciled on 2026-12-19 against `dc/main`:

- Graceful shutdown: **resolved** (`739b3366`, bead matterbridge-d8u.4).
  `matterbridge.go` handles SIGINT/SIGTERM, stops the bridges and closes the stores;
  a local smoke run exits 0 after SIGTERM.
- Discord webhook file uploads: **resolved** (`a6b7f345`, bead matterbridge-d8u.5).
  `webhookSendFilesOnly` records the message IDs and `deleteMessage` deletes them
  through the webhook token.
- Teams meeting webhook and Google Meet: decided 2026-12-18 (bead matterbridge-d8u.6) **not to build for now**. No consumer code exists outside the frozen legacy branch, and both need external credentials (Graph app registration, Google Workspace). Revisit when a deployed matterbridge has those credentials; Meet has no general chat API, only transcription ingestion as a Dify fallback.
- Deployment: the Helm chart is in `deploy/helm/matterbridge` (validated with
  `helm lint` and `helm template`). The real deployment is blocked in
  matterbridge-d8u.24 on the cluster lane (cosmos-charts/cosmos-gitops), Dify
  credentials and a WhatsApp session. Owner: operator.
- Harvest source: informational. The 42wim-era contributor branches that still had
  unique commits are listed in the legacy record; their commits remain fetchable by
  SHA from the GitHub fork network, and the old fork is frozen as
  `legacy/datacosmos-2026-11` (tag `legacy-datacosmos-2026-11-07`).
