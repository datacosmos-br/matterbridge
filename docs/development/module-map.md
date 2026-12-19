# Mapa de módulos do matterbridge (D-MB-0001)

Inventário canônico por módulo: o que cada pacote é, o que faz e onde o detalhe
dele é documentado. Este documento é o índice; o detalhe pertence ao dono de
cada módulo (`docs/protocols/<bridge>`, `docs/api`, `docs/advanced`,
`docs/development/protocol.md`). Decisões: `A-MB-0001` e `A-MB-0002`.

## Visão de conjunto

```
matterbridge.go (main)
  └─ gateway.Router            um processo, N gateways
       ├─ gateway.Gateway      um gateway configurado (inout pairs)
       │    ├─ messages        mapa canônico <-> IDs por destino (LRU ou sqlite)
       │    ├─ transcript      histórico recente para resumos Dify
       │    └─ Tengo           modificadores de mensagem (entrada/saída)
       └─ bridge.Bridge        uma conta conectada por protocolo
            └─ Bridger          implementação do protocolo (bridge/<proto>)
```

Fluxo de entrada: handler do protocolo monta `config.Message` -> `b.Remote` ->
`Router.routeMessage` -> resolve o canônico -> `Gateway.handleMessage` por
destino -> `Gateway.SendMessage` (transforma, resolve ID alvo) -> `dest.Send`.

Fluxo de saída: `Send` do protocolo publica no serviço e devolve o ID nativo; o
gateway registra o par (canônico, destino) para que edits, deletes e reactions
posteriores resolvam a mensagem certa em cada lado.

## Núcleo

| Módulo | O que é | O que faz | Doc |
|---|---|---|---|
| `matterbridge.go` (main) | entrada do binário | lê flags (`-conf`, `-debug`, `-version`, `-gops`, `-nocolor`, identidades), carrega config, inicia o Router, trata SIGINT/SIGTERM e encerra com `Shutdown complete` | `docs/running.md`, `docs/config.md` |
| `bridge` | contrato de protocolo | define `Bridger` (Send, Connect, JoinChannel, Disconnect, NewHttpRequest, NewHttpClient, SanitizeNick), `Bridge` (instância: conta, protocolo, canais, log, config) e `Config` (Bridge + canal `Remote`) | `docs/development/protocol.md` |
| `bridge/config` | modelo compartilhado | `Message` e constantes de evento (join/leave/topic/failure/`msg_delete`/`msg_edit`/`reaction`/...), `ChannelInfo`, settings de `Protocol`, loader (viper) e valores de `BridgeValues` | `docs/settings.md`, `docs/config.md` |
| `gateway` | orquestração | `Router` (carrega configuração, constrói bridges/gateways, `Start`/`Stop`, `routeMessage`, `userStore`, eco de deletes, comandos Dify) e `Gateway` (mapa de mensagens, transcript, Tengo, `SendMessage`, resolução de ID alvo) | `docs/advanced/tengo.md`, `docs/advanced/tengo_settings.md` |
| `bridge/helper` | utilidades entre bridges | download autenticado de arquivos, tratamento de `Extra`/`FileInfo`, corte e divisão de mensagens, HTML->markdown, conversão de imagem | `docs/advanced/mediaserver.md` |

## Submódulos do gateway

| Módulo | O que é | O que faz |
|---|---|---|
| `gateway/bridgemap` | registro de protocolos | `FullMap` (factory por protocolo) e mapas de capacidade: `UserTypingSupport`, `SanitizeNickSupport`, `ReactionSupport`, `EditSupport`; um arquivo `b<proto>.go` por protocolo |
| `gateway/dify` | integração Dify | settings (`DifyURL`, `DifyAPIKey`, `DifyTriageAPIKey`, `IdentityStorePath`, `DifyTriageCommand`), cliente de workflow, identity store (chat user -> usuário corporativo), transcript e interceptação dos comandos de resumo/triagem |
| `gateway/samechannel` | mapeamento de canal | resolve gateways em que entrada e saída compartilham o mesmo canal |
| `gateway/sqlitedb` | persistência | wrapper sqlite usado pelo mapa de mensagens e pelo identity store |
| `gateway/messagemap.go` | mapa canônico | interface `messageMap` com implementação LRU e sqlite; registra fonte e cópias por destino (`BrMsgID`) |

## Bridges (protocolos)

Cada bridge implementa `Bridger`; o detalhe de configuração fica em
`docs/protocols/<proto>/`. Todos entram em `gateway/bridgemap`.

| Protocolo | Tipo | O que faz |
|---|---|---|
| `api` | `bridge/api` | expõe HTTP + WebSocket para clientes externos injetarem/lerem mensagens (`docs/api`) |
| `discord` | `Bdiscord` | Discord via discordgo; transmissor de webhook em `bridge/discord/transmitter` |
| `fluxer` | `Bfluxer` | integração com o serviço Fluxer |
| `irc` | `Birc` | IRC |
| `mastodon` | `Bmastodon` | Mastodon |
| `matrix` | `Bmatrix` | Matrix via mautrix |
| `mattermost` | `Bmattermost` | Mattermost via `matterclient` |
| `msteams` | `Bmsteams` | Microsoft Teams |
| `mumble` | `Bmumble` | Mumble |
| `nctalk` | `Btalk` | Nextcloud Talk |
| `rocketchat` | `Brocketchat` | Rocket.Chat |
| `slack` | `Bslack`/`BLegacy` | Slack via socket mode e legado via RTM |
| `sshchat` | `Bsshchat` | SSH-chat |
| `stoat` | `Bstoat` | Stoat |
| `telegram` | `Btelegram` | Telegram |
| `vk` | `Bvk` | VK |
| `whatsappmulti` | `Bwhatsapp` | WhatsApp multi-device via whatsmeow |
| `xmpp` | `Bxmpp` | XMPP |
| `zulip` | `Bzulip` | Zulip |

## Módulos auxiliares

| Módulo | O que é | O que faz |
|---|---|---|
| `matterclient` | cliente Mattermost | REST + WebSocket usado pelo bridge mattermost |
| `matterhook` | webhooks Mattermost | entrada/saída de webhooks no formato Mattermost/Slack |
| `hook/rockethook` | webhook Rocket.Chat | cliente HTTP do webhook de saída do Rocket.Chat |
| `internal` | scripts embutidos | scripts Tengo (`outmessage.tengo`) embutidos com go-bindata |
| `version` | versão | `Release` e `GitHash` (este carimbado pelo build) |

## Modelo de mensagem e eventos

`config.Message` carrega `Text`, `Channel`, `Username`, `UserID`, `Avatar`,
`Account`, `Event`, `Protocol`, `Gateway`, `ParentID`, `Timestamp`, `ID`,
`Extra` e `Reactions`. Eventos especiais trafegam com semântica própria:

- `msg_delete`: `ID` é a mensagem a apagar (o gateway resolve o ID por destino).
- `msg_edit`: `ID` é a mensagem editada e `Text` o novo conteúdo.
- `reaction`: `ParentID` é a mensagem reagida e `Reactions` os emojis.
- `user_typing`, `join/leave`, `topic_change`, `avatar_download`, `failure`:
  tratados pelos capabilities maps e pelas opções de gateway.

## Pontos de extensão

- Novo protocolo: `docs/development/protocol.md` (criar `bridge/<proto>/` com
  `yourbridge.go`, `handlers.go`, `helpers.go`; registrar em `bridgemap`;
  documentar em `docs/protocols/<proto>/` e `matterbridge.toml.sample`).
- Novo evento de gateway: constante em `bridge/config`, tratamento no
  `SendMessage`, registro no mapa apropriado de `bridgemap`, teste no gateway e
  no bridge que emite/consome.
- Nova persistência: `gateway/sqlitedb` (nunca abrir sqlite solto no bridge).
