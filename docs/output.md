# Output contract

This document is the contract between `whts` and the programs (and people) that read its
output. Field names, types and exit codes listed here change only with a new
`schema_version`. Anything not listed here, including the whole `text` format, is not
part of the contract.

Status: **draft for v0.1** (schema version 1).

## Streams

- **stdout** carries the requested result and nothing else.
- **stderr** carries errors and warnings. They hold metadata only: an error code, a fixed
  message, a hint, and numbers or schema identifiers. They never hold message text,
  chat or contact names, phone numbers, JIDs, media file names or paths, and they never
  echo a command-line argument back (a bad chat name or an unknown flag is reported as
  "invalid argument", not repeated).
- The **exit code** is authoritative. When it is not 0, treat stdout as incomplete.

## Formats

Select with `--format json|jsonl|text`. The default is `json`.

### json (default)

One JSON object per run. List commands stream it: items are written as they are read, so
memory stays bounded for very large chats, and the closing fields come after the items.

```json
{"schema_version":1,"command":"chats","items":[
{"id":"15550001111@s.whatsapp.net","name":"Alex Example","kind":"direct","last_message_at":"2026-11-30T18:04:11Z","message_count":42},
{"id":"120363000000000001@g.us","name":"Book Club","kind":"group","last_message_at":"2026-11-29T07:15:00Z","message_count":1280}
],"count":2,"truncated":false,"complete":true}
```

Envelope fields:

| Field | Type | Meaning |
|---|---|---|
| `schema_version` | integer | Version of this contract. `1` for v0.1. |
| `command` | string | `chats`, `messages`, `search`, `export-media` or `doctor`. |
| `items` | array | The records (list commands only). |
| `result` | object | The single record (`doctor` only, instead of `items`). |
| `count` | integer | Number of items written. |
| `truncated` | boolean | `true` when `--max` stopped the listing and more items exist. |
| `complete` | boolean | `true` when the run finished. |
| `error` | object | Present only when a run fails after output started: `{"code": "..."}`. `complete` is then `false`. |

If a run fails after the envelope was opened, `whts` still tries to close the JSON with
`"complete":false` and an `error` member so a parser sees valid JSON, and it exits
non-zero. If the run fails before any output, stdout is empty.

### jsonl

One record per line, the same objects as `items` in `json`, with no envelope, header or
trailer. Lines are flushed as they are written. Completeness is known only from the exit
code. `doctor` prints its `result` object as a single line.

### text

For people. Aligned, one line per record, local-time timestamps. Not a stable
interface: do not parse it. Terminal control characters from any stored value (C0 and
C1 controls other than tab, DEL, and invalid UTF-8) are replaced with visible
escapes such as `\x1b`, so a message cannot move the cursor, change colours or rewrite
earlier lines. Newlines inside a message are kept and the continuation lines indented.

## Conventions

- **Timestamps**: RFC 3339, UTC, whole seconds: `2026-11-30T18:04:11Z`. The source
  stores seconds since 2001-01-01 UTC; the fraction is dropped.
- **Ids**: always JSON strings, even when they look numeric. Treat them as opaque.
- **Absent values**: a field that is listed is always present; an unknown value is
  `null`, never an omitted key. Empty text is `null`, not `""`.
- **Booleans** are JSON booleans, never 0/1.
- **Enums** are lowercase strings. New enum values may appear in a minor release;
  consumers must accept unknown values (and fall back to `other` / `unknown` handling).
- **Order**: `chats` by `last_message_at` newest first; `messages` oldest first
  (time, then id); `search` newest first.
- Keys inside an object are written in the order documented here, but consumers must not
  depend on key order.

## Records (proposed)

### Chat (`chats`)

| Field | Type | Notes |
|---|---|---|
| `id` | string | The chat JID, e.g. `15550001111@s.whatsapp.net`, `120363000000000001@g.us`. Stable across runs and across re-links. Accepted as the `<chat>` argument. |
| `name` | string or null | Display name as stored by the app (contact or group subject). |
| `kind` | string | `direct`, `group`, `channel`, `broadcast`, `other`. Derived from the JID domain. |
| `last_message_at` | string or null | Time of the newest message. |
| `message_count` | integer | Messages in the chat, system rows included. |

### Message (`messages`, `search`)

| Field | Type | Notes |
|---|---|---|
| `id` | string | Message id. Accepted by `export-media`. Valid for one installation: a reinstall or re-link of WhatsApp renumbers messages. |
| `chat_id` | string | The chat's `id`. |
| `time` | string | When the message was sent. |
| `from_me` | boolean | Sent from this account. |
| `sender` | object or null | `null` when `from_me` is true or the sender is unknown; else a Sender. |
| `type` | string | `text`, `image`, `video`, `audio`, `document`, `gif`, `sticker`, `contact`, `location`, `poll`, `system`, `deleted`, `unknown`. |
| `text` | string or null | Message text, or the caption of a media message. `null` for system rows. |
| `attachment` | object or null | An Attachment when the message has a media item. |

`search` adds `chat_name` (string or null) to each message so results across chats can
be read without a second call.

Sender:

| Field | Type | Notes |
|---|---|---|
| `id` | string or null | Sender JID: `<phone>@s.whatsapp.net` or `<id>@lid`. |
| `phone` | string or null | E.164 digits without `+`, when known directly or through `LID.sqlite`. |
| `name` | string or null | Group-member contact name, else the sender's push name, else `null`. |

### Attachment

| Field | Type | Notes |
|---|---|---|
| `kind` | string | `image`, `video`, `audio`, `document`, `gif`, `sticker`, `other`. |
| `status` | string | `available` (a regular file inside the media root), `pending` (row exists, file not downloaded), `missing` (no file and none expected), `refused` (the stored path is absolute, escapes the media root or is not a regular file). |
| `file_name` | string or null | Base name of the stored file. Never a path. |
| `mime_type` | string or null | When the store holds a MIME-shaped value. |
| `size_bytes` | integer or null | Size recorded in the store. |
| `title` | string or null | Document title, when stored. |

The absolute path of a media file is deliberately not part of the record. Use
`export-media` to get copies in a directory you choose.

### Export result (`export-media`)

| Field | Type | Notes |
|---|---|---|
| `message_id` | string | |
| `chat_id` | string | |
| `status` | string | `copied`, `exists` (same file already in the target), `pending`, `missing`, `refused`. |
| `output_path` | string or null | Path of the copy, under the directory the user named. |
| `size_bytes` | integer or null | Bytes copied. |

### Doctor (`doctor`)

`result` object; states and counts only, no content and no identifiers. The store's own
identity is reported only as present or not, because people paste doctor output into
public issues.

| Field | Type | Notes |
|---|---|---|
| `access` | boolean | The folder could be read. |
| `chat_storage` | boolean | `ChatStorage.sqlite` is present and readable. |
| `lid` | string | `ok`, `absent`, `unrecognised` (present but not the expected format) or `unreadable`. A problem here alone is never an error: senders then stay `@lid` ids. |
| `schema_ok` | boolean | Every required table and column was found. |
| `missing_required` | array of strings | Sorted, never null. `TABLE` or `TABLE.COLUMN`. |
| `missing_optional` | array of strings | Sorted, never null. Same form. |
| `chats` | integer | Number of chats. |
| `messages` | integer | Number of messages. |
| `has_store_id` | boolean | The store records an identity (`Z_METADATA.Z_UUID`). |

`doctor` prints its report on stdout even when it exits non-zero (no access, schema not
recognised, unstable snapshot), with whatever it could establish; the error still goes to
stderr and sets the exit code. In `json` the envelope then has `"complete":false` and the
`error` member.

## Exit codes

| Exit | Error codes | Meaning |
|---|---|---|
| 0 | | Success. Also used when the reader closed stdout early (`whts chats \| head`): `whts` stops, cleans up and exits quietly. |
| 1 | `internal`, `io` | Unexpected failure (`internal`: a bug, please report the code and version), or a read or write failure such as a full disk while copying (`io`). |
| 2 | `usage`, `invalid_argument` | Bad command line: unknown command or flag, bad value, missing argument. |
| 3 | `no_access`, `source_missing` | The WhatsApp folder or database is missing, or reading it was denied (grant Full Disk Access to the terminal app). |
| 4 | `schema_unrecognised` | A required table or column is missing; the app may have changed its format. |
| 5 | `snapshot_unstable` | The database kept changing while it was copied; retry, or quit WhatsApp. |
| 6 | `not_found`, `ambiguous` | The chat or message selector matched nothing, or more than one chat. |
| 7 | `not_implemented` | The command is not built yet. |
| 130 | `interrupted` | Stopped by Ctrl-C (SIGINT) or SIGTERM after cleaning up. |

Error object on stderr. With `--format json` or `jsonl` it is one JSON line:

```json
{"error":{"code":"no_access","exit_code":3,"message":"cannot read the WhatsApp folder","hint":"grant Full Disk Access to the app that runs whts, then retry"}}
```

With `--format text` it is `whts: no_access: cannot read the WhatsApp folder` followed
by a `hint:` line. `details` may add numbers or schema identifiers (for example
`{"missing":"ZWAMESSAGE.ZTEXT"}`), never user data.
