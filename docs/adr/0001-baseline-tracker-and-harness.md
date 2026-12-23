# ADR-0001: Linha de base, tracker e harness

- Código: A-MB-0001 (índice local em `docs/codes-index.md`; o índice global do
  operador é o SSOT dos artefatos de governança do ai-hub)
- Status: aceito
- Data: 2026-12-19 (decisões de 18/12 consolidadas)
- Projeto: matterbridge (fork datacosmos-br)

## Contexto

O fork acumulou beads recuperados de planos antigos (Claude, Codex, OpenCode,
Kilo), três famílias de branches `upstream/*` já integradas, configuração de
harness de vários agentes dentro do repositório e um tracker beads inicialmente
local. Sessões concorrentes no mesmo checkout duplicaram trabalho, e o gate
`make check` chegou a ser rodado antes do commit, quando o verbo `fmt` exige
árvore limpa.

## Decisão

1. `dc/main` é a linha de base de integração. Lanes sincronizam com
   `merge --no-ff` nos dois sentidos; nenhuma lane de trabalho fica à frente
   dela. `legacy/datacosmos-2026-11` fica congelada.
2. O tracker beads pertence à cidade unificada do Gas City (`~/gc`, rig
   `matterbridge`) e é publicado em `origin` (`refs/dolt/data`). Nunca fica só
   local.
3. Configuração de harness (`.claude/`, `.codex/`, `.cursor/`, `.agents/`,
   `.opencode/`) não pertence ao projeto: fica fora do tracking e é gerenciada
   pelo ai-hub/Gas City. O hook `bd prime` não é restaurado no projeto.
4. Um bead por vez, com preflight de lane (`git worktree list`, divergência
   `dc/main...wip/<bead>`, `bd ready`). O gate `make check` roda no fecho,
   depois do commit.

## Consequências

- Novas sessões leem o rig no Gas City e o tracker publicado antes de
  reivindicar um bead.
- Trabalho que não cabe em `dc/main` abre lane própria e reconcilia por merge,
  nunca por rebase, stash ou force-push.
- Configuração de agente não volta a ser versionada no projeto.

## Emenda de 2026-12-23

Substitui os itens 1, 2 e 4 da decisão no que diferem do texto abaixo:

1. `master` é a ponta de integração e recebe os PRs, como o operador já havia definido em 07/11/2026
   (ver "Branch model" em `docs/plans/2026-11-07-upstream-adoption.md`) e como no PR #38. `dc/main`
   recebe `master` por `merge --no-ff`. `legacy/datacosmos-2026-11` continua congelada.
2. Lanes, commits, PRs e itens do tracker passam só pelo `ai-hub wip`, nunca por `git`, `gh` ou `bd`
   diretos (ordem do operador de 05/12/2026).
3. O repositório não tem hook de commit que rode os testes. Antes de gravar, a lane roda os verbos do
   `Makefile` citados no `AGENTS.md`.

## Evidência

- `gc rig list --city ~/gc` -> rig `matterbridge` (prefixo `matterbridge`,
  default `dc/main`, beads initialized).
- `git ls-remote origin 'refs/dolt/*'` -> `refs/dolt/data`.
- `git status` limpo em `dc/main`; `make check` exit 0.
