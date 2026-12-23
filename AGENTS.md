<!-- AIHUB-INVIOLABLE-LAW-PRELUDE v1 -->
# AIHUB Law — Prelude

Before acting in any new or resumed session, read `rules/law.md` from the AI Hub
governance catalog (installed by default at `~/.agents/rules/law.md`). Read the
applicable rules there and follow them throughout every task, in every project,
repository and worktree. The universal law is one page of outcomes,
ranked below only the operator's own words and above every other rule,
skill, ADR and document. Every other rule adds one tool or project fact and never
restates a law. When two paths are correct, take the shorter: less code, the native
tool called directly, the cause deleted rather than covered.
<!-- /AIHUB-INVIOLABLE-LAW-PRELUDE -->

Project AGENTS.md keeps its own scope below; a project rule never weakens this law.

## AGENTS.md — matterbridge

<!-- AIHUB-AGENTS-SCOPE-LOCAL-BEGIN -->
### Repository scope

Fork `datacosmos-br/matterbridge` of `matterbridge-org/matterbridge`, written in Go. The Python
codemods and `flext-*` libraries do not apply to this code; they apply to the `ai-hub` tool that
drives the lanes.

- **Integration tip:** pull requests go to `master`. `dc/main`, the branch of the primary checkout,
  receives `master` by `--no-ff` merge after each one.
- **Lanes, commits, pull requests and work items:** only through `ai-hub wip`, never `git`, `gh` or
  `bd` directly. The epic is `matterbridge-d8u`.
- **No commit hook runs the checks here.** Before saving, run in the lane
  `go fmt ./...`, `make lint`, `make test` and `make build`, and `make hub` when `contrib/matterbridge-hub` changes.
- **WhatsApp:** one process per session store and one pairing attempt per operator approval. Keep the
  old store and use a new `SessionFile` to pair again. Tests do not prove a pairing: a change to that
  path is only done after a real one.
- **Never commit** session stores, tokens, phone numbers or chat content. Use `trash-put`, not `rm`.

Start at the [plans hub](docs/plans/PLANS_HUB.md) and the [handoff](docs/plans/HANDOFF.md).
<!-- AIHUB-AGENTS-SCOPE-LOCAL-END -->
