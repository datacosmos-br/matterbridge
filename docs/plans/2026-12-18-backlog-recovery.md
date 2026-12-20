# Backlog recuperado dos planos antigos (Claude, Codex, OpenCode, Kilo)

## Contexto
Em 2026-12-18 os planos antigos de agente em `~/gpt/matterbridge` foram localizados,
lidos e adotados:

- `docs/plans/` (Claude): paridade IA (histórico), adoção do upstream (ativo),
  tracking upstream (ativo) e o plano mestre da sessão de 2026-11-07.
- `.kilo/plans/1794016694186-matterbridge-ai-parity-plan.md` (Kilo): recuperado do
  histórico git (`b18ba848`; apagado em `e0979b24`), idêntico ao plano de paridade.
- Sessões Kilo `ses_e4c45b05` (paridade IA), `ses_e4c44003` (levantamento técnico) e
  `ses_e4c36152` (merge/vendor/testes).
- Codex: nenhum plano de matterbridge em `~/.codex/plans` nem nas sessões.
- OpenCode: nenhum plano de matterbridge em `~/.opencode/plan` ou no storage.

## F0 executado (2026-12-18)
- `2d16d05e` integrate: merge da tip upstream `3b90c8d4` em `dc/main` (`--no-ff`).
- `c23105c2` dc: política global CRG absorvida no `.code-review-graphignore`.
- `e7369480` dc: harness (`.claude/.codex/.cursor/.agents`) fora do tracking; conteúdo
  recuperado em `~/.local/share/ai-hub/harness-archive/matterbridge/2026-12-18`
  (inclui o hook `bd prime` do HEAD); diretórios forçados no `.gitignore`.
- `4123a7bf` chore: integração beads regenerada para bd 1.4.0 (schema v74, roteamento
  explícito; DB v62 preservado em `.beads/backup/embeddeddolt-v62-2026-12-18`).

## Tracker
Epic `matterbridge-d8u` (backlog recuperado) com 19 filhos, 19/19 fechados em
18/12/2026; o epic foi fechado e reaberto na F1 (18/12/2026), que criou
`.20`-`.26`: `.20`-`.23` fechados; `.24` (cluster/credenciais), `.25` (instância
Dify) e `.26` (aceite humano upstream) bloqueados no operador. Prioridades:
- P2: `.4` shutdown gracioso, `.8` WhatsApp LID→PN, `.9` WhatsApp reactions/poll/sticker/status.
- P3: `.5` Discord upload delete, `.6` Teams meeting/Meet, `.7` adbenitez#2044,
  `.10` matriz de paridade, `.11` Dify plugin/CRUD/workflows, `.12` auditoria AI-parity,
  `.13` Helm Dify, `.14` deploy chart/gitops, `.15` harness golden/CI por tag.
- P4: `.3` saneamento do tracker (fechado nesta fase).

## Cursor
S1-S4 (19/12/2026): `JoinChannel` aceita JID direto (`dfc1187c`);
`InventoryFile` grava o inventário durável (`baf9bac4`, seed de 389 grupos em
`~/.local/share/matterbridge/whatsapp-inventory.json`); `HistoryFile`/
`HistoryThrottleMS` gravam o HistorySync em JSONL 0600 um a um (`205205b0`),
sem relayar histórico; `gateway/configgen` + `cmd/matterbridge-configgen`
expandem o inventário em um gateway por chat (wildcard/allow-deny, canal API =
JID estável, bloco marcado atômico, `-watch` + `-on-change` para reload
supervisionado, `29fe0d9e`). Pareamento WhatsApp PAUSADO por segurança: um
processo por sessão, sem reconexões concorrentes. Sweep: `dc/main` publicado;
branches wip `.17/.28/.29` e `upstream/config-stringslice2d-absent-v1` podadas
(todas contidas em `dc/main`); worktree `mb-merge` removido após o pouso.
Integração F4 (19/12/2026, decisão B do operador): `master` é a linha canônica;
`dc/main` foi mergeada nela (`--no-ff`, gate `make check` exit 0 em `d49b0cc1`,
publicada) e depois sincronizada de volta (`da46152c`), com os achados de lint do
merge corrigidos em `898c1026`; pendente com dono: PR #27 (outra sessão).
Próximo: S5 (token no keyring + MCP install/active/doctor) exige o deploy do
ai-hub; S6 (prova ponta a ponta) exige um único pareamento escaneado pelo
operador.

F2 executada em 18/12/2026 até o limite local: tip revalidada (`make check`
exit 0 em `ff6e5bdf`), `.24/.25/.26` marcados `blocked` + label `human` (nada
além do epic em `bd ready`), chart validado por `helm lint`/`helm template`,
smoke real do binário (SIGTERM -> `Shutdown complete`, exit 0) e tracker com
`sync.remote=origin`, publicado em `origin` (`refs/dolt/data`) e registrado como
rig `matterbridge` na cidade unificada do Gas City (`~/gc`).

Próximo comando exato (quando o operador desbloquear):

```
bd show matterbridge-d8u.24 matterbridge-d8u.25 matterbridge-d8u.26
```

Esperado: credenciais/lane do cluster, instância Dify e aceite humano em
upstream#270. Nada mais em `bd ready`; trabalho novo entra com `bd create ...`.

Verificado em 19/12/2026 07:33 (dc/main `50a2d7d8`, árvore limpa, `make check`
exit 0): os três seguem BLOQUEADOS no operador e o próximo comando continua o
mesmo. Resposta humana ao upstream#270 preparada em `.26`, não postada; nenhuma
branch publicada ou apagada sem autorização.

Upstream (19/12/2026 15:04, dc/main `ef315de9`, `make check` exit 0):
`matterbridge-org/matterbridge#270` foi FECHADO em 19/12/2026 sem aceite (o
último comentário segue sendo o de poVoq em 07/11). Nenhum PR upstream será
aberto; as branches `upstream/*` ficam preservadas até autorização de poda. O PR
#27 (docs, base `master`) foi aberto por outra sessão e não foi tocado.

Feitos até aqui: F0 completo; `.4` shutdown gracioso (`739b3366`); `.8` LID→PN
(`8dd949ed`); `.9` poll/status/reactions auditados (`9c1fc30d`); `.5` delete de
uploads via webhook (`a6b7f345`); `.6` decisão Teams/Meet; `.7` adoção do
adbenitez#2044 com prova de regressão (`e4e47bc7`); `.10` matriz de paridade;
`.11` CRUD de identidades e setup Dify (triagem em `.19`); `.12` auditoria
AI-parity (`6a622bca`); `.13` runbook de deploy do Dify; `.14` chart Helm do
matterbridge; `.15` harness golden de isolamento por destino + CI por tag ja
coberto; `.16` reactions entre Discord, Slack e WhatsApp (`240b17a9`, make check
exit 0); `.17` protocolo de edit `EventMsgEdit` roteado e consumido por 9 bridges
(`c513280c`, make check exit 0); `.19` comando de triagem Dify com testes
httptest (`2f898aad`, make check exit 0); `.18` teste de relay do msteams
(`2315c686`) e correções da lane `wip/matterbridge-d8u.17` portadas
(`d4be173b`: `EditSupport`, guarda de edit órfão, refactor do Discord), com
`make check` exit 0 na tip.

F1 (18/12/2026): `.20` upload de arquivo no msteams (`964b5b54`); `.21` delete no
vk e impossibilidade documentada no mumble (`bf82146a`); `.22` ParentID nativo em
nctalk/vk, api pass-through e demais documentados (`4b46ab8c`); `.23` decisões de
captions/threads na matriz (`f0ae4db1`). Gates verdes em cada fatia. Abertos e
bloqueados: `.24`, `.25`, `.26`.
Docs de módulos (19/12/2026): `docs/development/module-map.md` (`D-MB-0001`)
mapeia todos os módulos e `ADR-0002`/`A-MB-0002` (`docs/codes-index.md`) fixa a
organização e a direção dos ponteiros; `docs/protocols/README.md` corrigido (whatsappmulti,
mattermost, Fluxer, Twitch sem bridge no tree). `dc/main` publicado em `origin`
(`0dcd16a8`). Superfícies: Notion (página matterbridge com o mapa e links),
Jira COSM206-453 (comentários 176403/176435), Confluence 2873065505 (filha do
índice Cosmos), beads no rig do Gas City publicado.

## Notas
- Operação (19/12/2026, OP16): Gas City suspenso até segunda ordem - só
  beads/Dolt e `gc mail` para comunicação entre atores, sem agentes ou
  orquestração. O padrão de comunicação é `gc mail`; o padrão `ccd` vale apenas
  no Claude Code (`R-BEADS`, `R-MAIL`).
- Sync de lanes (18/12/2026): `wip/matterbridge-d8u.17` e `dc/main` sincronizadas
  nos dois sentidos com `merge --no-ff` (`57512b8f`, `25a36f36`, `7eb68d43`); as
  correções da lane foram portadas em `d4be173b` e não há delta pendente. Linha
  de base unificada: `dc/main`.
- O DB local do beads estava em schema v62 com `routing.contributor` apontando para
  `~/.beads-planning`; escritas eram desviadas para lá. `routing.mode: explicit` no
  `.beads/config.yaml` mantém o tracker no DB do projeto.
- `bd config list` mostra `sync.remote = upstream` no config do DB, enquanto o
  `.beads/config.yaml` aponta `origin` (`d4cb7de8`; antes a URL
  `git+ssh://git@github.com/datacosmos-br/matterbridge`). O tracker foi publicado
  com `bd dolt push` em 19/12/2026 (`refs/dolt/data` em `origin`), após a ordem
  do operador de nunca ficar só local.
- Fechamento (18/12/2026): `bd config get sync.remote` e `bd config get
  routing.mode` provam que o `config.yaml` tem precedência sobre a camada
  `database`; o remoto Dolt é `origin` para `datacosmos-br/matterbridge`. O
  resíduo `upstream` na camada database é inerte (o CLI não tem flag para essa
  camada); limpar quando o `bd` expuser essa seleção.
- Branches históricas fora da linha ativa: `master` (linha antiga), `upstream/*`
  (já ancestrais de `dc/main`) e `legacy/datacosmos-2026-11` (linha legada
  congelada, preservada de propósito). Nenhum PR aberto em
  `datacosmos-br/matterbridge`.
- Sincronização de superfícies (19/12/2026): Notion - página `matterbridge`
  `4396cfaa-aa1e-81b6-b30e-dfebe093c73a` recebeu o estado de F2 e o link do Jira
  `COSM206-453`; Jira - comentário em `COSM206-453`; beads - `bd dolt push` para
  `origin` (`refs/dolt/data`); Gas City - rig `matterbridge` registrada em
  `~/gc` (prefixo `matterbridge`, default `dc/main`) e ignores de harness em
  `7ab39129`. O projeto não tem catálogo de ADRs próprio; decisões duráveis
  ficam em `docs/plans/`, beads e OpenViking.
