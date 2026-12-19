# Plano refeito (2026-12-19): documentação, rastreabilidade e fechamento

Dono: sessão "Fork matterbridge para matterbridge-org". Substitui as fases 1 a 3 desta sessão
como sequência de execução. O estado de entrega está em [HANDOFF.md](HANDOFF.md).

## 1. Regras (códigos do operador; cite o código em cada artefato)

| Código | Regra |
|---|---|
| OP0 | operador > lei > outro texto; revalidar no dono; dúvida real: parar e perguntar, poucas por vez |
| OP1 | Notion só no workspace Datacosmos HQ; Home nunca; provar a conexão antes de escrever |
| OP2 | um SSOT por lugar: código, Beads, OpenViking, Notion HQ, Jira, Confluence, ADR |
| OP3 | sistema interno só no dono; Jira e Confluence nunca citam Notion nem Beads |
| OP4 | superado: fechar, marcar "superado por", arquivar; um a um; idade não decide |
| OP5/OP6 | agentes editam Notion/Jira/Confluence, mas anunciam "de X para Y" e só escrevem com confirmação |
| OP7 | passos pequenos e provados; sem stub/mock; adiar só com cursor |
| OP8 | superfícies canônicas; sem comando solto; agentsctl via ai-hub |
| OP9 | fix/forward/adopt; sem rollback; incidente = hotfix |
| OP10 | uma sessão = uma lane = bead + worktree; trabalho alheio se adota e termina |
| OP11 | pronto = PR integrado + CI verde + runtime vivo; comando > 2 min em segundo plano; até 4 agentes |
| OP12 | padrões de engenharia; FLEXT strict; fork segue upstream; teste real |
| OP13 | ciclo de contexto: ler, gravar no dono, atualizar cursor |
| OP14 | SOP DONE por fatia; runtime completo; produção por GMUD |
| OP15 | correção do operador vira regra global projetada |
| OP16 | Gas City suspenso (só beads/Dolt) até segunda ordem; alinhar com ccd |
| OP17/OP18 | sem desvio de foco; sem extrapolar; fase só fecha com PR integrado |
| OP19 | proibido bypass, sucesso inventado, status mentido |
| OP20 | códigos R/S/C/A no artefato e no índice; sem renumerar |

Direção das referências (OP3): Notion HQ aponta para Jira, Confluence e GitHub. Jira e Confluence
apontam só para GitHub e entre si. Docs e ADRs no GitHub não apontam para o Notion.

## 2. O que falhou nesta sessão e a correção

| # | Falha | Regra | Correção daqui em diante |
|---|---|---|---|
| F1 | Escrevi duas vezes na página Notion `matterbridge` sem provar que o workspace era o Datacosmos HQ e sem anunciar "de X para Y" | OP1, OP6 | Fase 0 prova o workspace; toda escrita externa passa pelo anúncio e espera confirmação |
| F2 | Nenhum bead reivindicado; não há `bd` neste container | OP10, lei 3 | Fase 0 mede se `bd` na rig unificada é alcançável; se não, parar e perguntar (não criar tracker substituto) |
| F3 | Usei `gh`, `go`, `ruff` e `python` soltos; `ai-hub` não está no PATH daqui | OP8 | Gates pelos verbos `make` do projeto; medir `ai-hub run` na Fase 0 |
| F4 | Integrei PRs no fork empurrando merge para `master`, sem CI (Actions desligado) e sem runtime | OP11, OP14 | Registrar como "integrado, não pronto"; pronto exige Actions ligado, imagem publicada e prova em dc-dese |
| F5 | Agentes estouraram contexto; um usou `git checkout -- arquivo` | OP7, guarda de git | Uma tarefa por agente, até 4, brief com gates; nunca comandos de descarte |
| F6 | Aceitei `replace` para fork pessoal de terceiro (`sh4sh/go-xmpp`) | OP12 | Fatia R3: fork sob controle da organização e troca do `replace` |
| F7 | Testes das correções do Telegram antigo saíram com o merge do #11 | OP19 (transparência) | Já declarado no HANDOFF; revalidar em conta real na fatia R5 |
| F8 | Parte A incompleta: mensagem do Makefile sem mise e erro antecipado sem versão elegível | OP18 | Fatia A2 em flext-infra, com regeneração |
| F9 | Planos e relatos longos demais | OP7 | Este plano: fatias pequenas, cada uma com prova |

## 3. Fatias (ordem fixa; cada uma fecha com PR integrado e prova)

Códigos: R = repositório, S = documentação/SSOT, C = conexão/prova, A = ai-hub.

### C0. Provas de conexão e inventário (só leitura)
- Notion: identificar o workspace e provar que é Datacosmos HQ; listar a árvore de páginas do Cosmos.
- Jira e Confluence: listar projetos, espaços e as páginas e tarefas que tratam de matterbridge,
  robô de conversas, ai-hub, agents, flext-infra, cosmos-main, cosmos-gitops.
- Beads e OpenViking: medir se são alcançáveis daqui (rig unificada, nunca store local).
- Saída: inventário em tabela (sistema, item, dono, estado, link). Sem nenhuma escrita.
- Dúvida a levar ao operador se a prova falhar: qual workspace, qual projeto Jira, qual espaço.

### A1. ai-hub #2847 (aguarda ok do operador para merge)
- Prova: `ci` verde no SHA; depois do merge, `dev` verde.

### A2. Makefile sem mise e erro antecipado (flext-infra + ai-hub)
- Template `Makefile.j2`: dizer "mise não provisionado; rode make setup".
- ai-hub: erro próprio quando nenhuma versão é elegível, antes do `mise lock`.
- Prova: teste que falha sem a correção; regeneração sem diff na segunda execução.

### S1. Mapa de módulos do matterbridge (docs no fork)
- Um documento por módulo, gerado a partir do código: `bridge/<protocolo>`, `gateway`,
  `gateway/bridgemap`, `bridge/api`, webhook, `contrib/matterbridge-hub` (MCP, API de
  configuração, painel), imagem e release.
- Cada um diz: o que é, o que faz, entradas e saídas, configurações (lidas do código, nunca
  copiadas à mão; `anti-hardcode`), limites conhecidos, decisão que o originou.
- Skills: `architecture-documentation`, `documentation-criteria`, `doc-drift`,
  `technical-writing-style`. Prova: links verificados e revisão `code-review` do PR.

### S2. Decisões (ADRs) do fork
- Uma ADR por decisão desta sessão: transporte sem cérebro (ADR-145), Dify removido, hub como
  sidecar, Telegram MTProto, `replace` do go-xmpp, modelo de reações, política upstream (LLM).
- Cada ADR liga ao código e ao PR; consumidores ligam de volta.

### S3. Mesma estrutura nos outros repositórios que o Cosmos usa
- ai-hub, agents, flext-infra, cosmos-main, cosmos-gitops: só o que toca a integração
  (rota MCP, instalador do hub, manifests, runbook). Editar no dono de cada um, por PR.

### S4. Notion HQ (depois de C0 e de confirmação por item, OP6)
- Árvore: Cosmos > Robô de conversas > matterbridge (módulos, decisões, estado, rollout).
- Cada página aponta para GitHub (doc/ADR), Jira (tarefa) e Confluence (página). Conteúdo
  longo fica no dono; o Notion resume e liga.
- Páginas superadas: marcar "superado por" e arquivar, uma a uma (OP4).

### S5. Jira e Confluence (depois de C0 e de confirmação por item)
- Jira: uma tarefa por fatia aberta e por passo do operador; fechar as superadas.
- Confluence: página de operação do robô de conversas, ligada ao GitHub. Sem citar Notion
  nem Beads (OP3).

### S6. Beads e OpenViking
- Um bead por fatia na rig unificada; evidência (comando, exit code, saída) em cada um.
- OpenViking: gravar o contexto durável da integração no dono.

### R3. go-xmpp sob controle da organização
- Operador cria o fork; a sessão anexa, confirma o commit `485ad27aa55a` e troca o `replace`.

### R4. Publicação e runtime (passos do operador, já no HANDOFF)
- Ligar Actions, tag `v1.26.1-dc1`, segredo no Vault, Argo CD em dc-dese, QR e bot.

### R5. Prova em contas reais
- Telegram MTProto, XMPP, Matrix, WhatsApp, Discord: enviar, editar, apagar, reagir.
- Só depois disso os PRs #11, #13, #14, #18 contam como prontos (OP11).

### R6. Rota MCP no ai-hub
- Ligar `matterbridge` em `mcp.yaml` quando os hosts tiverem as duas credenciais.

## 4. Como cada fatia fecha (SOP DONE, OP14)
1. Bead reivindicado e lido. 2. Docs e ADR do dono alinhados antes do código. 3. Mudança pequena.
4. Gates nativos do projeto. 5. PR aberto, revisão tratada, CI verde no SHA. 6. PR integrado.
7. Prova de runtime. 8. Evidência no bead e cursor atualizado. Qualquer passo vermelho mantém a
fatia aberta; nada é adiado sem cursor.

## 5. Revisão do plano
Antes de executar: `implementation-plan-review` sobre este arquivo; `deep-research` só para S1
(fontes: código e docs do upstream). Perguntas ao operador ficam em C0, no máximo três por vez.
