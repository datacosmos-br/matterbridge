# Mapa de módulos do matterbridge (D-MB-0001)

Inventário canônico por módulo: o que cada pacote é, o que faz, quem consome e
onde o detalhe dele é documentado. Este documento é o índice; o detalhe
pertence ao dono de cada módulo (`docs/protocols/<bridge>`, `docs/api`,
`docs/advanced`, `docs/development/protocol.md`). Decisões: `A-MB-0001` e
`A-MB-0002`. O código é o SSOT; este mapa é a visão de conjunto.

## Fluxo de uma mensagem

```
plataforma A -> bridge/<proto> (recebe, monta config.Message)
             -> Router.routeMessage (gateway/router.go)
             -> Gateway.handleMessage / SendMessage (gateway/gateway.go)
             -> bridge/<proto> de destino (Send) -> plataforma B
```

1. O bridge de origem traduz o evento nativo para `config.Message` e envia no
   canal `Remote` (o `Router.Message`).
2. O `Router` normaliza o protocolo, trata eventos especiais e comandos
   (opt-out, Dify) e, para cada `[[gateway]]`, aplica ignore/modificações,
   resolve o ID canônico no `messagemap` e distribui por bridge de destino.
3. `Gateway.SendMessage` escolhe o canal de destino, resolve o ID alvo de
   edit/delete, resolve `ParentID`, aplica avatar/nick/Tengo e chama `dest.Send`.
4. O bridge de destino converte `config.Message` para a API nativa.

Fluxo inverso: `Send` devolve o ID nativo e o gateway registra o par (canônico,
destino) para que edits, deletes e reactions posteriores resolvam a mensagem
certa em cada lado.

## Núcleo

| Módulo | Caminho | O que é / faz | Doc |
|---|---|---|---|
| Entrada | `matterbridge.go` | `main`: flags (`-conf`, `-debug`, `-version`, `-gops`, `-nocolor`, `-identity-link/unlink/list`), logger, config, `Router.Start()`, SIGINT/SIGTERM e `Stop()` (shutdown gracioso). | `docs/running.md`, `docs/config.md` |
| Framework de bridge | `bridge/bridge.go` | Contrato `Bridger` (`Send`, `Connect`, `JoinChannel`, `Disconnect`, `NewHttpRequest/Client`, `SanitizeNick`) e `Bridge` (identidade `protocol.name`, canais, membros, config). `Config` liga o bridge ao canal `Remote`. | `docs/development/protocol.md` |
| Contrato de mensagem | `bridge/config/` | `Message` (texto, canal, autor, `Event`, `ParentID`, `Reactions`, `Extra`), `Protocol` (settings do `[general]`), `Bridge`, `Gateway`, `ChannelInfo`, `FileInfo`; carrega TOML via Viper. | `docs/settings.md`, `docs/config.md` |
| Utilidades | `bridge/helper/` | Split/clip de mensagens, download/upload de arquivos, conversão de mídia e attachments, HTML->markdown. | `docs/advanced/mediaserver.md` |

## Gateway

| Módulo | Caminho | O que é / faz |
|---|---|---|
| Router | `gateway/router.go` | Dono do canal de entrada, dos bridges, dos gateways e dos stores. `Start`/`Stop`/`Close`, `routeMessage`, echo de deletes. |
| Gateway | `gateway/gateway.go` | Um bloco `[[gateway]]`: mapeia canais, resolve destino (`targetMsgID`), monta e envia (`SendMessage`), guarda o transcript Dify e os modificadores Tengo. |
| Handlers | `gateway/handlers.go` | Eventos por tipo, `skipDest`, `handleMessage`, arquivos, `ignoreEvent`. |
| Message map | `gateway/messagemap.go` | Mapa canônico (`protocolo ID`) <-> IDs de cada destino e da origem; LRU padrão ou sqlite persistente (`BrMsgID`). |
| Opt-out | `gateway/optout.go` | Comandos de opt-in/opt-out e redação de mensagens de quem optou por sair. |
| Dify | `gateway/summary.go`, `gateway/dify/` | Comandos `!summary`/`!triage`, cliente do workflow, settings (`DifyURL`, `DifyAPIKey`, `DifyTriageAPIKey`, `IdentityStorePath`), identity store sqlite e transcript. |
| Capacidades | `gateway/bridgemap/` | Registra factories por protocolo (build tags `no<protocol>`) e capacidades: `UserTypingSupport`, `ReactionSupport`, `EditSupport`, `SanitizeNickSupport`. |
| Same channel | `gateway/samechannel/` | Expande um gateway "same channel" em gateways por canal. |
| SQLite | `gateway/sqlitedb/` | Abre os bancos sqlite dos stores do gateway com o mesmo contrato. |

## Bridges (`bridge/<protocolo>`)

Cada diretório implementa `Bridger` para um protocolo; o nome de conta é
`<protocolo>.<nome>` e a chave em `bridgemap.FullMap` é a do init.

| Protocolo | Pacote | Observações |
|---|---|---|
| `api` | `bridge/api` | Superfície HTTP/WebSocket genérica; terceiros conectam por ela (`docs/api`). |
| `discord` | `bridge/discord` | Typing, reactions e edits; transmissor de webhook em `bridge/discord/transmitter`. |
| `fluxer` | `bridge/fluxer` | Edits. |
| `irc` | `bridge/irc` | Sanitização de nick. |
| `mastodon` | `bridge/mastodon` | - |
| `matrix` | `bridge/matrix` | Edits. |
| `mattermost` | `bridge/mattermost` | Edits; cliente em `matterclient`/módulo externo. |
| `msteams` | `bridge/msteams` | Graph API; threads/replies e upload de arquivos. |
| `mumble` | `bridge/mumble` | Sem operação de delete no protocolo. |
| `nctalk` | `bridge/nctalk` | Replies (`ReplyTo`). |
| `rocketchat` | `bridge/rocketchat` | Edits. |
| `slack` / `slack-legacy` | `bridge/slack` | RTM (legacy) ou Events API via socket mode; typing, reactions e edits. |
| `sshchat` | `bridge/sshchat` | - |
| `stoat` | `bridge/stoat` | Plugin `lightning`. |
| `telegram` | `bridge/telegram` | Edits. |
| `vk` | `bridge/vk` | Delete e replies. |
| `whatsapp` | `bridge/whatsappmulti` | whatsmeow; reactions, edits, captions, replies. |
| `xmpp` | `bridge/xmpp` | - |
| `zulip` | `bridge/zulip` | Edits. |

## Serviços auxiliares e operação

| Módulo | Caminho | O que é / faz |
|---|---|---|
| Mattermost webhook | `matterhook/` | Cliente de webhooks de entrada/saída do Mattermost. |
| Rocket.Chat webhook | `hook/rockethook/` | Cliente de webhook do Rocket.Chat. |
| Assets | `internal/` | Assets embutidos (`bindata.go`) e o script Tengo `internal/tengo/outmessage.tengo`. |
| Versão | `version/` | `Release` e `GitHash` (este injetado no build). |
| Cliente Mattermost | `matterclient/` | Apenas README: o cliente é o módulo externo `github.com/matterbridge/matterclient`. |
| Deploy | `deploy/helm/matterbridge/` | Chart Helm (Deployment, Service, ConfigMap, ServiceAccount, PVC, probes). |
| Operação | `contrib/`, `docker/`, `.github/workflows/` | Unit systemd, imagens e CI. |
| Documentação | `docs/` | Protocolos, planos, ADRs, runbooks, API. |

## Eventos do contrato

`config.Message.Event` carrega o evento quando a mensagem não é texto novo:
`msg_delete`, `msg_edit`, `reaction`, `user_typing`, `join`, `leave`,
`topic_change`, `file_delete`, `get_channel_members`, `failure`,
`rejoin_channels`, `avatar_download`, `user_action`, `notice_irc`.

- Um evento que cria mensagem nova tem `ID` próprio.
- Edit/delete usam `ID` como o alvo.
- Uma reação usa `ParentID` como alvo e `Reactions`, sem `ID`.
- Um edit usa `ID` como alvo e `Text` como novo conteúdo.

## Capacidades declaradas

Só os bridges listados em `gateway/bridgemap` recebem cada evento: typing,
reaction e edit são filtrados por `skipDest` quando o protocolo não declara a
capacidade. Os demais eventos seguem o caminho genérico.

## Pontos de extensão

- Novo protocolo: `docs/development/protocol.md` (criar `bridge/<proto>/` com
  `yourbridge.go`, `handlers.go`, `helpers.go`; registrar em `bridgemap`;
  documentar em `docs/protocols/<proto>/` e `matterbridge.toml.sample`).
- Novo evento de gateway: constante em `bridge/config`, tratamento no
  `SendMessage`, registro no mapa apropriado de `bridgemap`, teste no gateway e
  no bridge que emite/consome.
- Nova persistência: `gateway/sqlitedb` (nunca abrir sqlite solto no bridge).
