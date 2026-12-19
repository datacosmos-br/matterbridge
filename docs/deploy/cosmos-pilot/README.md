# Cosmos conversation-robot pilot

Deployment notes for the Cosmos pilot: one gateway linking a WhatsApp group and a
Discord channel, with an `api` account for agents and a `webhook` account that sends
every message, signed, to `cosmos-hook`. The Kubernetes manifests live in
`cosmos-gitops` (`manifests/conversation-robot/`); this directory holds only what the
image needs.

## Image

`ghcr.io/datacosmos-br/matterbridge:<tag>`, published by `.github/workflows/docker-publish.yml`
for each `v*` tag. Pin a tag; never use `latest`. The image contains:

- `/bin/matterbridge`, the entrypoint, reading `/etc/matterbridge/matterbridge.toml`
- `/bin/matterbridge-hub`, the sidecar (MCP, configuration API and dashboard), run as a
  second container of the same pod with `MATTERBRIDGE_API_URL=http://127.0.0.1:8080`.
  With `MATTERBRIDGE_HUB_ADMIN_TOKEN` set it also needs `MATTERBRIDGE_HUB_CONFIG`, the
  absolute path of the mounted `matterbridge.toml` (it exits at startup otherwise). In
  Kubernetes that file is the read-only Secret mount owned by GitOps, so the dashboard
  shows the configuration and its writes fail: change the configuration through Vault.

Both run as `10001:10001`, so the data volume holding the WhatsApp session must be
writable by that user (`fsGroup: 10001`).

## Configuration

Start from [`matterbridge.toml.sample`](matterbridge.toml.sample) and replace every
`CHANGE-ME`. The file holds no secret. The secrets are environment variables, created by
External Secrets from Vault:

| Variable | Used by |
|---|---|
| `MATTERBRIDGE_API_HUB_TOKEN` | `api.hub` token; also `MATTERBRIDGE_API_TOKEN` of the sidecar |
| `MATTERBRIDGE_WEBHOOK_HOOK_SECRET` | signing secret of `webhook.hook` (`whsec_` + base64), shared with `cosmos-hook` |
| `MATTERBRIDGE_DISCORD_COSMOS_TOKEN` | Discord bot token |
| `MATTERBRIDGE_HUB_ADMIN_TOKEN` | sidecar admin token (configuration API and dashboard) |

`/api/health` requires the API token like every other route, so liveness and readiness
probes check the TCP port `8080` instead.

## Manual steps

- WhatsApp: on first start, scan the QR code printed in the matterbridge log with the
  pilot phone; the session is then kept in `SessionFile` on the volume.
- Discord: invite the bot to the server with the permissions listed in
  [the Discord docs](../../protocols/discord/README.md).

## Local check

Copy the sample, delete the `whatsapp.pilot` and `discord.cosmos` accounts and their two
`[[gateway.inout]]` entries, and set `URL` and `BindAddress` to local values. Run it with
only the `api` and `webhook` accounts, then check
`GET /api/gateways` with the token, post a message to `/api/message`, and verify the
`Webhook-Signature` of the delivery against the secret.
