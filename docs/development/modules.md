# Módulos do matterbridge

Mapa dos módulos do repositório: o que cada um é, o que faz e quem consome.
O código é o SSOT; este documento é a visão de conjunto (ADR `A-MB-0002`).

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
   (opt-out, Dify), e para cada `[[gateway]]` aplica ignore/modificações,
   resolve o ID canônico no `messagemap` e distribui por bridge de destino.
3. `Gateway.SendMessage` escolhe o canal de destino, resolve o ID alvo de
   edit/delete, resolve `ParentID`, aplica avatar/nick/Tengo e chama `dest.Send`.
4. O bridge de destino converte `config.Message` para a API nativa.

## Núcleo

| Módulo | Caminho | O que é / faz |
|---|---|---|
| Entrada | `matterbridge.go` | `main`: flags (`-conf`, `-debug`, `-version`, `-identity-link/unlink/list`), carrega config, abre o `Router`, `Start()`, trata SIGINT/SIGTERM e chama `Stop()` (shutdown gracioso). |
| Framework de bridge | `bridge/bridge.go` | Contrato `Bridger` (`Send`, `Connect`, `JoinChannel`, `Disconnect`, `NewHttpRequest/Client`, `SanitizeNick`) e `Bridge` (identidade `protocol.name`, canais, membros, config). `Config` liga o bridge ao canal `Remote`. |
| Contrato de mensagem | `bridge/config/` | `Message` (o denominador comum: texto, canal, autor, `Event`, `ParentID`, `Reactions`, `Extra`), `Protocol` (settings do `[general]`), `Bridge`, `Gateway`, `ChannelInfo`, `FileInfo`; carrega TOML via Viper. |
| Utilidades | `bridge/helper/` | Split/clip de mensagens, download/upload de arquivos, conversão de mídia e attachments. |

## Gateway

| Módulo | Caminho | O que é / faz |
|---|---|---|
| Router | `gateway/router.go` | Dono do canal de entrada, dos bridges, dos gateways e dos stores. `Start`/`Stop`/`Close`, `routeMessage`, echo de deletes. |
| Gateway | `gateway/gateway.go` | Um bloco `[[gateway]]`: mapeia canais, resolve destino (`targetMsgID`), monta e envia (`SendMessage`). |
| Handlers | `gateway/handlers.go` | Eventos por tipo, `skipDest`, `handleMessage`, arquivos, `ignoreEvent`. |
| Message map | `gateway/messagemap.go` | Mapa canônico (`protocolo ID`) <-> IDs de cada destino e da origem; LRU padrão ou sqlite persistente. |
| Opt-out | `gateway/optout.go` | Comandos de opt-in/opt-out e redação de mensagens de quem optou por sair. |
| Dify | `gateway/summary.go`, `gateway/dify/` | Comandos `!summary`/`!triage`, cliente do workflow (blocking), settings, identity store sqlite e transcript. |
| Capacidades | `gateway/bridgemap/` | Registra factories por protocolo (build tags `no<protocol>`) e capacidades: `UserTypingSupport`, `ReactionSupport`, `EditSupport`, `SanitizeNickSupport`. |
| Same channel | `gateway/samechannel/` | Expande um gateway "same channel" em gateways por canal. |
| SQLite | `gateway/sqlitedb/` | Abre os bancos sqlite dos stores do gateway com o mesmo contrato. |

## Bridges (`bridge/<protocolo>`)

Cada diretório implementa `Bridger` para um protocolo; o nome de conta é
`<protocolo>.<nome>` e a chave em `bridgemap.FullMap` é a do init.

| Protocolo | Pacote | Observações |
|---|---|---|
| `api` | `bridge/api` | Superfície HTTP/WebSocket genérica; terceiros conectam por ela. |
| `discord` | `bridge/discord` | Typing, reactions e edits. |
| `fluxer` | `bridge/fluxer` | Edits. |
| `irc` | `bridge/irc` | Sanitização de nick. |
| `mastodon` | `bridge/mastodon` | - |
| `matrix` | `bridge/matrix` | Edits. |
| `mattermost` | `bridge/mattermost` | Edits. |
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
| Versão | `version/` | `GitHash` injetado no build. |
| Cliente Mattermost | `matterclient/` | Apenas README: o cliente é o módulo externo `github.com/matterbridge/matterclient`. |
| Deploy | `deploy/helm/matterbridge/` | Chart Helm (Deployment, Service, ConfigMap, ServiceAccount, PVC, probes). |
| Operação | `contrib/`, `docker/`, `.github/workflows/` | Unit systemd, imagens e CI. |
| Documentação | `docs/` | Protocolos, planos, ADRs, runbooks, API. |

## Eventos do contrato

`config.Message.Event` carrega o evento quando a mensagem não é texto novo:
`msg_delete`, `msg_edit`, `reaction`, `user_typing`, `join`, `leave`,
`topic_change`, `file_delete`, `get_channel_members`, `failure`,
`rejoin_channels`, `avatar_download`, `user_action`, `notice_irc`.

Um evento que cria mensagem nova tem `ID` próprio; edit/delete usam `ID` como o
alvo; uma reação usa `ParentID` como alvo e `Reactions`, sem `ID`; um edit usa
`ID` como alvo e `Text` como novo conteúdo.

## Capacidades declaradas

Só os bridges listados em `gateway/bridgemap` recebem cada evento: typing,
reaction e edit são filtrados por `skipDest` quando o protocolo não declara a
capacidade. Os demais eventos seguem o caminho genérico.
