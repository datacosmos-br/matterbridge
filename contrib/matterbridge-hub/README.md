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

## Run

```sh
make hub                          # from the repository root: test and build ./matterbridge-hub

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
