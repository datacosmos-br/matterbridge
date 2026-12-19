# matterbridge-hub

An [MCP](https://modelcontextprotocol.io) server in front of matterbridge's
[HTTP API bridge](../../docs/api/README.md), so AI agents can read and write
the chats matterbridge relays. It is a separate Go module and binary; it only
talks to one API account over HTTP.

Incoming messages are read from `GET /api/stream` by a background consumer
into a bounded in-memory ring. The hub never calls `GET /api/messages`, so it
does not drain that buffer for other clients. When the stream ends (for
example because matterbridge restarted), the consumer logs it and reconnects
with backoff (1s doubling to 30s); this is the hub's only retry.

## Environment

Read once at startup. A missing or invalid value stops the hub with an error.

| Variable                  | Required | Meaning                                              |
| ------------------------- | -------- | ---------------------------------------------------- |
| `MATTERBRIDGE_API_URL`    | yes      | API bridge base URL, e.g. `http://127.0.0.1:4242`    |
| `MATTERBRIDGE_API_TOKEN`  | no       | Token of the API account, sent as `Bearer`           |
| `MATTERBRIDGE_HUB_BUFFER` | no       | Messages kept for `read_messages`, positive, default 1000 |
| `MATTERBRIDGE_HUB_ADMIN_TOKEN` | no  | Enables the config API and dashboard; admin `Bearer` token, separate from the API account `Token` |
| `MATTERBRIDGE_HUB_CONFIG` | with admin token | Absolute path of matterbridge's TOML file |

Without `MATTERBRIDGE_HUB_ADMIN_TOKEN` the admin routes are not registered
(404) and the hub logs that they are disabled. With it, a missing, relative,
unreadable or unparsable `MATTERBRIDGE_HUB_CONFIG` stops startup with a
non-zero exit.

## Run

```sh
make hub                          # from the repository root: test and build ./matterbridge-hub

# or install from source, no release needed (Go 1.26.12+)
go install github.com/datacosmos-br/matterbridge/contrib/matterbridge-hub@master

# stdio (default), for MCP clients that spawn the server
MATTERBRIDGE_API_URL=http://127.0.0.1:4242 ./matterbridge-hub

# Streamable HTTP (stateless) at http://127.0.0.1:8090/mcp
MATTERBRIDGE_API_URL=http://127.0.0.1:4242 ./matterbridge-hub -http 127.0.0.1:8090
```

Logs go to stderr; with stdio, stdout carries MCP.

## Tools

| Tool             | Arguments                                         | Result                         |
| ---------------- | ------------------------------------------------- | ------------------------------ |
| `health`         | none                                              | `status` of `/api/health`      |
| `list_gateways`  | none                                              | `gateways` with their channels |
| `send_message`   | `gateway`, `text`, `username` (default `agent`), `channel` | `id`                  |
| `edit_message`   | `id`, `gateway`, `text`                           | `id`                           |
| `delete_message` | `id`, `gateway`                                   | `id`                           |
| `read_messages`  | `gateway` (optional filter), `limit` (default 50, max 500) | `messages`, oldest first |

`send_message`, `edit_message` and `delete_message` all use `POST /api/message`:
an edit resends the id with new text, a delete resends it with event
`msg_delete`.

## MCP client configuration

```json
{
  "mcpServers": {
    "matterbridge": {
      "command": "/path/to/matterbridge-hub",
      "env": { "MATTERBRIDGE_API_URL": "http://127.0.0.1:4242" }
    }
  }
}
```

For the HTTP transport, point the client at `http://127.0.0.1:8090/mcp`.

## Admin API and dashboard (`-http` only)

Every route below requires `Authorization: Bearer <MATTERBRIDGE_HUB_ADMIN_TOKEN>`
(compared in constant time) and answers 401 otherwise.

| Route | Purpose |
| ----- | ------- |
| `GET /` | Dashboard: gateways, API health, recent messages, config editor |
| `GET /config` | `{"toml": "...", "restart_required": false}` with secrets masked |
| `PUT /config` | Replace the file with the TOML body; answers `{"restart_required": bool}` |
| `GET /dash/gateways` | Gateways from matterbridge `GET /api/gateways` |
| `GET /dash/health` | `{"status": ...}` from matterbridge `GET /api/health` |
| `GET /dash/messages?limit=N` | Newest N (default 50) messages of the hub's inbox buffer |

The dashboard is one embedded static page with no external resources. A
browser cannot send a bearer token on navigation, so an unauthenticated
`GET /` returns the same static page with status 401; the page asks for the
token once, keeps it in `sessionStorage` and sends it on every data request.
Message text from chat users is rendered with `textContent` only.

### Secrets

`GET /config` replaces the value of every key whose name ends, case-insensitively,
with `token`, `password`, `secret`, `apikey`, `key`, `webhookurl` or
`credentials` by `"***"`. The output is re-encoded from the parsed file, so
comments and key order are not preserved. A `PUT` containing `"***"` as any
value is rejected: put secrets in matterbridge's environment overrides,
`MATTERBRIDGE_<SECTION>_<NAME>_<KEY>` (for example
`MATTERBRIDGE_SLACK_WORK_TOKEN`), and leave them out of the file.

### Validation and atomic write

A `PUT` is rejected with 400 and the first defect when the body is not valid
TOML, contains `"***"`, has a `[[gateway]]` without `name`, an `inout`/`in`/`out`
entry without `account` or `channel`, or references an account `proto.name`
with no `[proto.name]` table. An accepted body is written to a synced
temporary file in the same directory, with the original file mode, and
renamed over the original. On any failure the original file is unchanged.

### Restart semantics

matterbridge calls `viper.WatchConfig()` (`bridge/config/config.go`), which
only refreshes values read later through its getters; it does not rebuild
bridges or gateways. `restart_required` is therefore `true` when the set of
accounts or the `[[gateway]]`/`[[samechannelgateway]]` definitions changed,
and matterbridge must be restarted to apply them. There is no reload
endpoint: matterbridge has none, so the hub does not offer one.
