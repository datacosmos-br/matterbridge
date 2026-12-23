# WhatsApp settings

> [!TIP]
> This page contains the details about whatsapp settings. More general information about whatsapp support in matterbridge can be found in [README.md](README.md).

## Number

Number you will use as a relay bot. Tip: Get some disposable sim card, don't rely on your own number.

- Setting: **REQUIRED**
- Format: *string*
- Example:
  ```toml
  Number="+48111222333"
  ```

## PairPhone

Pair with a code typed on the phone instead of a QR code. The code is written to the log and is valid
for the account in `Number`. On the phone: WhatsApp > Linked devices > Link with phone number.
Default false.

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  PairPhone=true
  ```

## SessionFile

First time that you login you will need to scan QR code, then credentials will
be saved in a session file. If you do not set a `SessionFile`, you will need
to scan your QR code on every restart.

Unless this option is set, the Whatsapp login session is stored only in memory
until restarting matterbridge.

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  SessionFile="/usr/share/matterbridge/session-48111222333.gob"
  ```

## ArchiveDir

Directory of the private [archive](README.md#archive) of every chat, relayed or not. Empty, the
default, archives nothing.

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  ArchiveDir="/var/lib/matterbridge/whatsapp-archive"
  ```

## FullHistorySync

Ask the phone for its whole history instead of the recent part. It only has effect while pairing,
so set it, with `ArchiveDir`, before the first login. Default `false`.

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  FullHistorySync=true
  ```

## MediaPauseMS

With `ArchiveDir`, the pause in milliseconds between two file downloads. Default 3000, also used for 0.

- Setting: **OPTIONAL**
- Format: *integer*
- Example:
  ```toml
  MediaPauseMS=3000
  ```

## MediaMaxMB

With `ArchiveDir`, files over this size in MB are not downloaded. Default 100, also used for 0.

- Setting: **OPTIONAL**
- Format: *integer*
- Example:
  ```toml
  MediaMaxMB=100
  ```

## BackfillPerHour

With `ArchiveDir`, the most requests for older messages sent to the phone in an hour, 50 messages
each, only for chats classified as `work` and one chat at a time. Keep it low: WhatsApp may restrict
an account that asks too much. Default 0, which turns it off.

- Setting: **OPTIONAL**
- Format: *integer*
- Example:
  ```toml
  BackfillPerHour=10
  ```
