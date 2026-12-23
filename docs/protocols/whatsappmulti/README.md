# Whatsapp

- Status: ???
- Maintainers: ???
- Features: ???

> [!INFO]
> 
> As of 2026, this is the new default whatsapp bridge implementation, based on the [whatsmeow](https://github.com/tulir/whatsmeow) library. This backend was previously known as `whatsappmulti`, but has been renamed `whatsapp`. You do not need to change your settings: they will still use the `whatsapp` config key.

## Configuration

> [!TIP]
> For detailed information about whatsapp settings, see [settings.md](settings.md)

> [!WARNING]
> The SQLite store path is `SessionFile` **plus a `.db` suffix**: `SessionFile=/data/session-123`
> writes `/data/session-123.db`. Before connecting, check that the store actually holds a paired
> device (`sqlite3 <store>.db 'select jid from whatsmeow_device;'`); an empty store always prints
> a QR code. Never run two processes against the same store - WhatsApp logs the session out
> ("401 logged out from another device"). Pairing is one process and one scan.

**Basic configuration example:**

```toml
[whatsapp.mywhatsapp]
RemoteNickFormat="[{PROTOCOL}] @{NICK}: "
# Get a disposable SIM card
Number="+48111222333"
# See FAQ
SessionFile="/usr/share/matterbridge/session-48111222333.gob"
```

## Stickers

Stickers received from WhatsApp are relayed to other bridges as `.webp` image
attachments, using the same file handling as other media (see the general
[`MediaDownloadSize`](../../settings.md#mediadownloadsize) and
[`MediaServerDownload`](../../settings.md#mediaserverdownload) settings).

## Archive

With [`ArchiveDir`](settings.md#archivedir), the bridge keeps a private copy of every chat of the
account, relayed or not, and still relays only what the gateways say. It holds:

- received and sent messages, their edits and deletes. A replaced text is kept as a version;
- the history the phone sends after pairing. Each chunk is saved unchanged in `raw/` before it is
  indexed, because WhatsApp announces it only once;
- the documents, images and audios of the chats classified as `work`, up to
  [`MediaMaxMB`](settings.md#mediamaxmb) each. Videos, stickers, larger files and those WhatsApp no
  longer has are only listed, with the reason.

Every chat starts in the class `review`. Files are downloaded, and older messages requested, only
for `work` chats.

> [!WARNING]
> The directory is readable only by its owner, but the messages in it are not encrypted. Only one
> process may write to it: stop matterbridge before running another tool on it.

### Pairing with the full history

`FullHistorySync` only has effect while pairing, and the phone decides how much it sends. To get the
history of an account that is already paired:

1. Stop matterbridge and keep the old session store.
2. Set `ArchiveDir`, `FullHistorySync=true` and a **new** `SessionFile`.
3. Start one process. Scan the QR code once, or, with [`PairPhone=true`](settings.md#pairphone), type
   the code from the log on the phone within 2 minutes. Do not restart it to get another code: WhatsApp limits the requests.
4. Keep the phone online while the history arrives.
5. Once the new session works, remove the old linked device on the phone.

Afterwards, [`BackfillPerHour`](settings.md#backfillperhour) can ask slowly for what did not come.

### Indexing the history again

The saved chunks can be indexed again without a connection, for example after an upgrade that reads
more kinds of messages. Indexing a chunk twice does not duplicate anything:

```sh
go run -tags goolm ./cmd/matterbridge-archive -dir /var/lib/matterbridge/whatsapp-archive
```

## FAQ

### What is the QR-code about?

The QR-Code is created by matterbridge on the terminal: It's the way WhatsApp authenticates any WA-Web session (which the bridge is using). At startup, matterbridge will prompt a QR-code for about 1 minute that you have to scan from your WA-instance (on your phone or android-VM). To scan it, go to Settings > WhatsApp Web in your WA client (if you run a VM, you may need to connect your webcam, or make a virtual one, see link above):

![](https://user-images.githubusercontent.com/8722846/64077252-ae3be180-ccce-11e9-812e-6e8a1e833346.png)

### How to set the WA-channel in the configuration file of matterbridge?

To setup a gateway between two protocols in matterbridge, you need to specify a channel for WA that should be bridged. The chat/group titles you see in WA won't work (e.g. from the screenshot above, "Test" won't work). Fortunately, matterbridge will complain about improper channel names and suggest the correct ones to you. In my case, it was a string of mainly numbers including the phone number of who created the group chat. Maybe there is a way to get this out of WA?
(Currently, the WA example config does not explain this at all; it doesn't even mention the gateway part.)

### How to set a nice channel name?

Use `tengo`:

Save below snippet as `myremotenickformat.tengo`
```
if channel == "48111222333-1549986983@g.us" {
        result = "[CfP #Code for Pakistan] @"+nick
}
```
Add `RemoteNickFormat="{TENGO}"` to the specific bridge

and add the following in matterbridge.toml

```
[tengo]
RemoteNickFormat="myremotenickformat.tengo"
```

For context see: https://github.com/42wim/matterbridge/issues/725
