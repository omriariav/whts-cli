# README usage section (draft)

Draft text for the "Install" and "Usage" sections of README.md, which the lead owns.
Everything below the line is meant to be pasted into README.md. All names, numbers and
messages are invented.

---

## Install

`whts` needs macOS and Go 1.26 or newer to build. It is a single binary with no cgo.

```sh
go install github.com/omriariav/whts-cli/cmd/whts@latest
whts --version
```

## Give it access

WhatsApp Desktop keeps its database under
`~/Library/Group Containers/group.net.whatsapp.WhatsApp.shared`. macOS protects that
folder, so the app that runs `whts` needs **Full Disk Access**:

1. Open System Settings > Privacy & Security > Full Disk Access.
2. Turn it on for your terminal app (Terminal, iTerm2, ...) or for the app that runs
   `whts` for you, such as an editor or an agent host.
3. Quit and reopen that app.

Full Disk Access is broad: it lets that app read every protected folder, not only
WhatsApp's. Grant it only to an app you trust, and turn it off again when you no longer
need it.

Then check the setup. `doctor` prints states and counts only, never content:

```sh
whts doctor --format text
```

```text
access            yes
chat_storage      yes
lid               ok
schema_ok         yes
chats             42
messages          18250
has_store_id      yes
```

## Usage

```sh
whts chats                                  # list chats, newest first (JSON)
whts chats --kind group --max 10 --format text
whts messages 12025550100@s.whatsapp.net --days 7
whts messages 12025550100@s.whatsapp.net --since 2026-11-01 --until 2026-12-01 --format jsonl
whts messages pk:17 --max 50                # the newest 50, printed oldest first
whts search "dinner" --chat 12025550100@s.whatsapp.net
whts export-media 12025550100@s.whatsapp.net --out ~/Desktop/alex-media
```

`<chat>` is a chat `id` from `whts chats`. Output is JSON by default; `--format jsonl`
streams one record per line and `--format text` is for reading. Field names, exit codes
and the error format are documented in [docs/output.md](docs/output.md).

```text
$ whts chats --max 2 --format text
2026-11-30 18:04  direct     42      Alex Example  12025550100@s.whatsapp.net
2026-11-29 07:15  group      1280    Book Club  120363000000000001@g.us
```

Exit codes: 0 success, 2 bad command line, 3 no access or folder missing, 4 database
format not recognised, 5 database kept changing while it was copied, 6 chat not found or
ambiguous, 130 interrupted. The full table is in docs/output.md.

Using `whts` from an AI agent: see [docs/agents.md](docs/agents.md).

## What "read-only" means here

- `whts` never sends a message, never marks anything as read and never writes to,
  locks or opens for writing any file in WhatsApp's folder.
- It never opens WhatsApp's database directly, not even read-only. It copies the
  database files into a private temporary folder (mode 0700), reads the copy and deletes
  the copy before it exits, also on Ctrl-C, on SIGTERM and when the terminal closes. If
  a copy is ever left behind (for example after `kill -9`), the next run removes it.
- It makes no network connections and has no telemetry.
- Errors and notices on stderr never contain message text, names, phone numbers or
  paths. Message content goes only to stdout.

Limits of that promise:

- What `whts` prints is yours to protect. Output piped into another program, a file or
  an AI service goes wherever that program sends it.
- While it runs, a private copy of your database exists on your disk, readable only by
  your user.
- It reads only what WhatsApp Desktop has stored on this Mac. Messages that were never
  synced to the desktop app, and media that was never downloaded (shown as `pending`),
  are not there.
- The database format is undocumented and observed, not specified. A WhatsApp update can
  change it; `whts doctor` then reports what is missing and the commands exit 4 instead
  of guessing.
