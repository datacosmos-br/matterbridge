# ADR-0002: Mapa de módulos e direção dos ponteiros entre superfícies

- Status: aceito
- Data: 2026-12-19
- Projeto: matterbridge (fork datacosmos-br)

## Contexto

O detalhe de cada módulo estava espalhado entre `docs/protocols/<bridge>`,
`docs/api`, `docs/advanced` e o próprio código, sem um inventário único que
diga o que cada módulo é e onde o detalhe dele mora. As mesmas informações
começaram a aparecer também em superfícies externas (Notion HQ, Jira,
Confluence), sem regra de direção, o que duplica SSOT e envelhece textos.

## Decisão

1. `docs/development/module-map.md` (`D-MB-0001`) é o inventário canônico por
   módulo. O detalhe permanece no dono de cada módulo; o mapa só indexa.
2. Ponteiros: o Notion HQ aponta para o código (GitHub) e para Jira/Confluence;
   Jira e Confluence nunca citam Notion nem beads; beads podem apontar para o
   Notion. O código nunca aponta para o Notion.
3. Atualização de superfície externa só depois do anúncio "de X para Y" e da
   confirmação do operador (`OP6`), exceto quando a própria ordem nomeia o
   destino.
4. Códigos `OP20`: `D-MB-0001` neste mapa e `A-MB-0002` neste ADR, listados em
   `docs/codes-index.md`; um código nunca é renumerado.

## Consequências

- O Notion é índice de navegação, nunca cópia do código.
- Documentação técnica nova entra em `docs/` no mesmo PR do código.
- Superfícies externas apontam umas para as outras na direção permitida.

## Evidência

- `go list ./...` lista os pacotes inventariados.
- `docs/protocols/` cobre 19 protocolos; `docs/development/protocol.md` define o
  checklist de um protocolo novo.
- `docs/codes-index.md` registra `D-MB-0001` e `A-MB-0002`.
