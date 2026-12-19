# Handoff: finishing the matterbridge rollout

State on 2026-12-19. This is what a later session (or a person) needs to finish the fork's
rollout for the Cosmos conversation robot and the ai-hub agents. Each item lists who can do it,
the exact step, and how to check it. Upstream work is tracked separately in
[UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md).

## Done and integrated

| Repository | PR | What it delivered |
|---|---|---|
| datacosmos-br/matterbridge | #19, #20, #21, #22, #23 | sync with matterbridge-org master; API edit/delete/gateways/stream; webhook bridge; `contrib/matterbridge-hub` (MCP, admin config API, dashboard); vulnerability fixes; non-root image with both binaries; goreleaser v2 config and a release workflow; Cosmos pilot sample config; 12 `upstream/*` branches with PR texts; hub module path `github.com/datacosmos-br/matterbridge/contrib/matterbridge-hub` |
| datacosmos-br/cosmos-gitops | #358 | `manifests/conversation-robot/`: image `ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1`, `matterbridge-hub` sidecar on port 8090, `matterbridge-env` ExternalSecret, TCP probes |
| datacosmos-br/cosmos-main | #495, #497 | conversation-robot runbook; `apps/cosmos-gitops` pointer at `d65af8c` |
| datacosmos-br/ai-hub | #2841, #2843 | dormant `matterbridge` MCP route in `config/mcp.yaml`; two red tests on `dev` fixed |

Open: **datacosmos-br/ai-hub#2845** adds the `matterbridge-hub` mise tool (Go backend,
installed from source, gated on `MATTERBRIDGE_API_TOKEN`). The route stays disabled.

## Remaining work, in order

### 1. Publish the image `v1.26.1-dc1` (blocks the cluster rollout)

The Deployment pins `ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1`, which does not exist yet.
GitHub Actions is disabled on the fork, and an agent session cannot create tags, releases or
packages through its proxy. Do one of these:

- **Enable Actions** on datacosmos-br/matterbridge (Settings, Actions, General), then push the
  tag from a workstation:
  `git tag -a v1.26.1-dc1 -m "matterbridge v1.26.1-dc1" 247f53ce && git push origin v1.26.1-dc1`.
  `docker-publish.yml` builds and pushes the image, tagged with the git tag name
  (`type=ref,event=tag`, so `v1.26.1-dc1` as the Deployment pins; the semver rule alone would
  drop the `v`); `release.yml` runs goreleaser for the binaries.
  The tag goes on the `master` merge commit that contains the hub rename (`247f53ce`, PR #23), or
  on a later `master` commit.
- **Or build and push by hand** from a workstation that is logged in to GHCR:
  `docker build -t ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1 . && docker push ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1`.

Check: `docker run --rm ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1 -version` prints the version,
and `docker run --rm --entrypoint /bin/matterbridge-hub ghcr.io/datacosmos-br/matterbridge:v1.26.1-dc1 -h`
prints the hub's usage.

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

### 4. Merge ai-hub#2845, then enable the MCP route

1. Merge #2845 when its CI is green. The agent container could not run `make lints` or the
   mise-backed tests (no managed mise binary there); CI runs them.
2. Open question #2845 leaves to CI or a host: the hub module has no tags, so mise's `latest` for
   the Go backend must fall back to `go list -m <module>@latest`. On a host:
   `mise install go:github.com/datacosmos-br/matterbridge/contrib/matterbridge-hub@latest`.
   If mise refuses an untagged module, the fix is a module tag
   `contrib/matterbridge-hub/v0.1.0` on `master` (same tag permission as step 1), not a pinned
   pseudo-version: a pinned Go version would need a checksum that a source build does not have.
3. Once the deploy provides `MATTERBRIDGE_API_URL` (the API bridge's URL, reachable from the
   agents' host) and `MATTERBRIDGE_API_TOKEN` (`api_token` above) to the ai-hub hosts, set
   `enabled: true` on the `matterbridge` entry of `src/ai_hub/config/mcp.yaml`, update
   `test_matterbridge_route_projects_its_operator_variables` (it asserts the route is disabled)
   and `docs/mcp.md`, and land it as an ai-hub PR. Both credentials are required, and enabling the
   route before they exist fails the gateway on every host.

Check: `ai-hub mcp` lists the `matterbridge` route as available, and an agent can call its
`gateways` tool.

### 5. Upstream (a person only)

Answer matterbridge-org/matterbridge#270 in your own words and, once upstream agrees, open the
prepared PRs. See [UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md). Upstream does not accept PRs written
by an LLM and asks for disclosure of any LLM use.

## Not verified anywhere yet

The image build (Docker Hub rate limits blocked the base image pull in the agent container), the
cluster, Vault, Argo CD, real WhatsApp and Discord accounts, a real `mise install` of the hub, and
the MCP route on a host.
