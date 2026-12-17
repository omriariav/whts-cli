# whts-cli: workstream brief

## Goal

A public, open-source command-line tool for macOS that reads the local database of the
WhatsApp Desktop app and prints chats and messages as structured output (JSON by
default), so a person or an AI agent can list chats, read and search messages, and
export attachments from their own account on their own Mac.

It is a reader. It never talks to WhatsApp's servers and never changes anything.

## Hard rules (not negotiable)

1. **Strictly read-only toward WhatsApp.** Never send a message, never mark anything
   read, never write to, lock, or open for writing any file under WhatsApp's folders.
   SQLite only ever sees a private copy (a snapshot) of the database.
2. **No unofficial WhatsApp client libraries**, no protocol code, no network calls to
   WhatsApp. The only input is the local files the official desktop app already wrote.
3. **No telemetry and no network access at all** in the tool itself.
4. **Logs and error messages carry metadata only**: never message text, sender names,
   phone numbers, JIDs, file names or paths of media. Message content goes only to
   stdout (or the file the user named) as the requested output.
5. **No personal data in the repository**: code, tests, fixtures, docs, issues and
   commit messages use invented names, numbers and messages only. Tests build their own
   small SQLite fixtures; nobody commits a real database or a dump of one.
6. Not affiliated with WhatsApp or Meta; say so in the README. Schema knowledge is
   documented as observed and may change with app updates.

## What is known about the data (observed on macOS, WhatsApp Desktop)

- Folder: `~/Library/Group Containers/group.net.whatsapp.WhatsApp.shared`. Reading it
  needs Full Disk Access for the terminal (or the binary) that runs the tool. A clear,
  data-free error must explain this when access is denied.
- Main database: `ChatStorage.sqlite` with its `-wal` and `-shm` files (Core Data).
  Snapshot all three into a private temp dir (mode 0700; APFS `clonefile` when
  possible, else a plain copy; retry when the trio changes underneath; remove stale
  temp dirs), then open the copy. Never open the original with SQLite, not even
  read-only: opening can touch `-shm`.
- Tables and columns that matter (introspect the schema, require the first two tables,
  treat the rest as optional and degrade gracefully):
  - `ZWACHATSESSION`: `Z_PK`, `ZCONTACTJID`, `ZPARTNERNAME`, `ZSESSIONTYPE`
  - `ZWAMESSAGE`: `Z_PK`, `ZCHATSESSION`, `ZTEXT`, `ZMESSAGEDATE`, `ZISFROMME`,
    optional `ZMESSAGETYPE`, `ZMEDIAITEM`, `ZGROUPMEMBER`, `ZFROMJID`, `ZSTANZAID`
  - `ZWAMEDIAITEM`: `ZMEDIALOCALPATH`, `ZTITLE`, `ZVCARDSTRING`, `ZFILESIZE`
  - `ZWAGROUPMEMBER`: `ZMEMBERJID`, `ZCONTACTNAME`
  - `ZWAPROFILEPUSHNAME`: `ZJID`, `ZPUSHNAME`
  - `Z_METADATA`: `Z_UUID` (store identity; changes on reinstall or re-link)
- Timestamps are Core Data time: seconds since 2001-01-01 UTC (add 978307200 for
  unix time).
- Identities: direct chats `<phone>@s.whatsapp.net`, groups `...@g.us`, and many group
  senders appear only as `<id>@lid` with no phone number. `LID.sqlite` in the same
  folder maps the two (`ZWAZACCOUNT`: `ZPHONENUMBER`, `ZIDENTIFIER`); read it through
  the same snapshot method; it may be missing.
- Media files live under `<folder>/Message/<ZMEDIALOCALPATH>`. Resolve the path and
  refuse anything that is not a regular file inside that root (no absolute paths, no
  `..`, no symlink that leaves it). A media row can exist before its file is
  downloaded: report it as pending, do not fail.
- Only whitelisted identifiers are ever interpolated into SQL; every value is a bound
  parameter.

## First release (v0.1) scope

- `whts doctor`: checks the folder, access, schema and reports counts (no content).
- `whts chats`: list chats (id, name, kind, last message time, message count), with
  filters and `--max`.
- `whts messages <chat>`: messages of one chat by time range (`--since`, `--until`,
  `--days`, `--max`), with sender, time, type, text, and attachment metadata.
- `whts search <query>`: text search across chats or in one chat.
- `whts export-media <chat or message>` to a directory the user names (copy only).
- Output: `--format json` (default, stable documented fields), `text`, and `jsonl` for
  streaming. Exit codes documented. `--db-dir` to point at another folder (and at test
  fixtures).
- A skill / agent guide file so AI agents can use the CLI safely.

Not in v0.1: watching or daemon mode, any sending, iOS backups, Windows, decrypting
anything, contact-book lookups.

## Quality bar

- Unit tests with generated fixture databases for every command, including: WAL
  present, missing optional tables and columns, `@lid` senders with and without
  `LID.sqlite`, pending media, hostile media paths, right-to-left and emoji text,
  very large chats (streaming, bounded memory).
- A test that proves the source folder is byte-identical and its mtimes unchanged
  after every command.
- CI on Linux for unit tests and lint; macOS-only behaviour (clonefile, the real
  folder) behind fakes in CI.
- Every change is reviewed before push and again as a pull request before merge. The
  reviewer checks the hard rules above first.

## Decided by the owner

- Language: Go, single binary, with a pure-Go SQLite driver (no cgo).
- Team: a planner/reviewer lead that does not write code, two builders in separate
  worktrees (one on Codex, one on Claude) and a QA seat that owns fixtures and the
  read-only proofs.
- License: MIT.
- Binary name: `whts`.
- The README and `whts --help` state that the tool is not affiliated with WhatsApp.
