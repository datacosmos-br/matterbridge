# ADR-0002: Documentação de módulos e direção dos ponteiros

- Código: A-MB-0002 (índice local em `docs/codes-index.md`)
- Status: aceito
- Data: 2026-12-19
- Projeto: matterbridge (fork datacosmos-br)

## Contexto

A documentação por protocolo tinha deriva (links para `whatsapp/` e
`matterbridge/` que não existem, Twitch listado sem bridge no tree, Fluxer
ausente) e não havia uma visão de conjunto explicando cada módulo. As mesmas
decisões apareciam em superfícies diferentes sem direção declarada de ponteiro.

## Decisão

1. `docs/development/modules.md` é a visão de conjunto por módulo (núcleo,
   gateway, bridges, serviços auxiliares, deploy). O código é o SSOT de cada
   módulo e `docs/protocols/<protocolo>/` o detalhe de cada bridge.
2. `docs/codes-index.md` é o índice local dos códigos de artefato. Um código
   `A-MB-####` é atribuído uma vez e nunca renumerado; aliases históricos são
   preservados.
3. Direção dos ponteiros: Notion aponta para Jira, Confluence e GitHub; Jira e
   Confluence nunca citam Notion nem Beads; Beads pode apontar para Notion.
4. O tracker Beads vive na rig unificada do Gas City e é publicado em `origin`
   (`refs/dolt/data`), nunca só local.

## Consequências

- Documentação de protocolo é corrigida contra o código, não contra a memória.
- Novas superfícies entram no índice de códigos antes de serem referenciadas.
- Atualizações de Notion/Jira/Confluence seguem uma única direção de referência.

## Evidência

- `docs/development/modules.md`, `docs/protocols/README.md` corrigido,
  `docs/codes-index.md`.
- `gc rig list --city ~/gc` -> rig `matterbridge`; `git ls-remote origin
  'refs/dolt/*'` -> `refs/dolt/data`.
