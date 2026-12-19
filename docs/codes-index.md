# Códigos dos artefatos do matterbridge

Índice local dos artefatos deste repositório (OP20). O esquema do operador é
global (`R` regra, `S` skill, `C` comando, `A` ADR, `D` documento/índice); aqui os
códigos levam o escopo `MB` para nunca colidir com o catálogo do ai-hub.

| Código | Artefato | Descrição |
|---|---|---|
| `A-MB-0001` | [docs/adr/0001-baseline-tracker-and-harness.md](adr/0001-baseline-tracker-and-harness.md) | `dc/main` é a linha de base; tracker no rig do Gas City e publicado em `origin`; harness fora do tracking. |
| `A-MB-0002` | [docs/adr/0002-module-docs-and-pointer-direction.md](adr/0002-module-docs-and-pointer-direction.md) | Mapa de módulos em `docs/development/modules.md`; código SSOT por módulo; ponteiros Notion -> Jira/Confluence/GitHub. |
| `A-MB-0002` | [docs/adr/0002-module-map-and-surface-pointers.md](adr/0002-module-map-and-surface-pointers.md) | O mapa de módulos é o inventário canônico; Notion aponta para código/Jira/Confluence, nunca o inverso, e Jira/Confluence não citam Notion nem beads. |
| `D-MB-0001` | [docs/development/module-map.md](development/module-map.md) | Inventário por módulo (núcleo, gateway, bridges, auxiliares, modelo de mensagem e pontos de extensão). |

Regras globais citadas pelo projeto (não redefinidas aqui): `R-CTX` (ciclo de
contexto), `R-NOT` (Notion HQ SSOT), `R-LANE` (uma sessão = uma lane),
`R-ADM` (admissão de mudança), `S-OPL` (op-learning), `D-IDX` (índice de
códigos).

Regra de numeração: um código novo é atribuído uma vez e nunca renumerado; um
alias histórico é preservado.
