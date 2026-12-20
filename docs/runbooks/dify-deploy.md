# Dify deploy for matterbridge

Dify runs as a sidecar platform, not inside this repository. The Helm chart is
owned by `datacosmos-br/dify-helm` (a `cosmos-charts/dify` release, 0.36.1 at the
time of the parity plan); this repo never carries a copy of it. This runbook is
the matterbridge-side contract: what the bridge needs, how to verify it, and how
to roll back.

## Prerequisites

- A Kubernetes cluster with the Dify chart installed and reachable from the
  matterbridge pod (in-cluster URL or HTTPS ingress).
- A Dify workflow application with inputs `channel`, `transcript`,
  `requested_by` and output `text` (see `docs/dify.md`).
- The workflow API key and the path of the identity database.

## Matterbridge settings

```toml
[general]
DifyURL="https://dify.example.com"
DifyAPIKey="app-xxxxxxxx"
IdentityStorePath="/var/lib/matterbridge/identities.sqlite"
```

`DifyURL` must be an absolute http(s) URL; the bridge refuses to start when the
key or the identity path is missing (`docs/dify.md`).

## Verify

Reuse existing evidence before running anything again: check `.reports/` for a
recent receipt of the same gate and the same inputs (`incremental-gate-evidence`:
a receipt is only valid for the exact input digest).

1. `curl -fsS <DifyURL>/health` (or the chart's readiness endpoint).
2. In a bridged channel, link a user and send the summary command:
   `matterbridge -conf matterbridge.toml -identity-link 'api.local:u1=alice@corp'`,
   then `!summary` from that user. A reply with the workflow text proves the
   path.
3. Check the matterbridge log for `dify` errors; a 4xx means key/URL, a decode
   error means the workflow output is not `outputs.text`.

## Rollback

- Dify side: `helm rollback <release> <revision>` in the cluster lane, then
  re-run step 1.
- Matterbridge side: revert the settings commit and restart; summaries are
  disabled when `DifyURL` is empty, no data migration is involved.
- Identity data: `IdentityStorePath` is a sqlite file; take a copy before
  upgrades (`sqlite3 identities.sqlite ".backup /path/backup.sqlite"`).

## Cost discipline

Do not re-run the full verification for every change. The summary path is
covered by `gateway/dify` unit tests; run `go test ./gateway/dify/` between
edits and the full `make check` once at the phase boundary.
