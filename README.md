# whts-cli

`whts` is a read-only command-line tool for macOS. It reads the local database that
the WhatsApp Desktop app keeps on your own Mac and prints your chats and messages as
structured output, for you or for an AI agent.

> **Not affiliated with WhatsApp.** This is an independent open-source project. It is
> not affiliated with, endorsed by, sponsored by or supported by WhatsApp or Meta.
> "WhatsApp" is a trademark of its owner and is used here only to say which app's
> local files the tool reads.

```text
$ whts chats --max 2 --format text
2026-11-30 18:04  direct     42      Alex Example  12025550100@s.whatsapp.net
2026-11-29 07:15  group      1280    Book Club  120363000000000001@g.us
```

All names, numbers and messages on this page are invented.

## Install

You need macOS, WhatsApp Desktop and Go 1.26 or newer.

```sh
go install github.com/omriariav/whts-cli/cmd/whts@latest
whts --version
```

If your shell cannot find `whts`, add `$(go env GOPATH)/bin` to your `PATH`.

## Give it access

macOS protects WhatsApp's folder, so the app that runs `whts` (your terminal, editor or
agent host) needs **Full Disk Access**:

1. Open System Settings > Privacy & Security > Full Disk Access.
2. Turn it on for that app.
3. Quit and reopen the app.

This is a broad permission: the app can then read every protected folder, not only
WhatsApp's. Grant it only to an app you trust, and turn it off when you no longer need it.

**It covers everything that runs in that app, including AI agents.** An agent you start in
a terminal with Full Disk Access can read your WhatsApp database directly, even without
`whts`. That `whts` is read-only protects your chats from changes, not from being read. If
you don't want this for every agent, give the permission only to a separate terminal app
and run `whts` there.

If agents must run in an app that has the permission, start them with
[scripts/whatsapp-guard.sh](scripts/whatsapp-guard.sh). It runs a command in a macOS
sandbox that blocks WhatsApp's folders, for the command and everything it starts:

```sh
git clone https://github.com/omriariav/whts-cli
whts-cli/scripts/whatsapp-guard.sh claude
```

`go install` does not install this script. Inside the guard `whts` has no access either.
The guard stops accidents and ordinary snooping, not a determined agent, and Codex needs
its own setting instead: see [docs/guard.md](docs/guard.md).

Then check the setup. `doctor` prints states and counts only, never content:

```sh
whts doctor --format text
```

## Commands

| Command | What it does |
|---|---|
| `whts doctor` | Checks access and the database format, and counts chats and messages. |
| `whts chats` | Finds chats by name with `--name TEXT` or lists chats, newest first. |
| `whts messages <chat>` | Prints one chat, oldest message first. |
| `whts search <query>` | Finds messages by their text, newest first. |
| `whts export-media <chat or message id> --out DIR` | Copies attachments into a folder you choose. |

```sh
whts chats --name "Book Club" --kind group --max 10 --format text
whts messages 12025550100@s.whatsapp.net --days 7
whts messages 12025550100@s.whatsapp.net --since 2026-11-01 --until 2026-12-01 --format jsonl
whts search "dinner" --chat 12025550100@s.whatsapp.net
whts export-media 12025550100@s.whatsapp.net --days 7 --out ~/Desktop/alex-media
```

- `<chat>` is an `id` printed by `whts chats`.
- Output is JSON by default. `--format jsonl` prints one record per line, and
  `--format text` is for reading.
- `chats --name` ignores case and invisible direction marks. Accents and Hebrew vowel points count.
- `search` ignores case for A–Z only. Hebrew works as typed. Accented and other
  non-Latin letters must match exactly.
- `export-media` never overwrites a file. It does not work on drives that cannot
  guarantee that, such as exFAT USB sticks.

Fields, exit codes and errors are documented in [docs/output.md](docs/output.md). For AI
agents, see [docs/agents.md](docs/agents.md).

## Claude Code plugin

This repository is also a Claude Code plugin with one skill. You start it yourself;
Claude never starts it on its own:

```text
/whts what did the book club decide about the next meeting?
```

The skill checks access with `whts doctor`, finds the chat, reads only a bounded date
range and says what it read. It treats message text as untrusted, and stops on
`no_access` instead of asking for more access. It pre-approves only `whts doctor`,
`chats`, `messages` and `search`. It does not pre-approve `export-media`, which writes
files, or any other command; whether those ask first depends on your own settings and
permission mode. The plugin does not install `whts`: install it with `go install` as
above.

**What the agent reads leaves your Mac.** Messages the agent reads are sent to your AI
provider, stay in the saved session transcript, and can be stored by any plugin or hook
that records tool output, such as a memory plugin. `whts` cannot prevent that. Switch
such plugins off for sessions that read your chats. The skill tells the agent not to
save what it reads with memory tools itself.

Install it from a Claude Code session (Claude Code 2.1.275 or later):

```text
/plugin install whts --marketplace omriariav/omri-marketplace
```

The omri-marketplace repository carries a copy of the plugin, made from each release of
this repository. This repository stays the source.

To try it without installing, start Claude Code with
`claude --plugin-dir /path/to/whts-cli`. If another command is already called
`/whts`, use the full name `/whts:whts`.

## What "read-only" means here

- `whts` never sends a message, never marks anything as read and never changes a file in
  WhatsApp's folders.
- It does not open WhatsApp's database in place. It copies the database files to a private
  temporary folder, reads the copy and deletes it before it exits, also after Ctrl-C. If a
  copy is left behind, for example after `kill -9`, a later run removes it.
- It has no network code of its own and no telemetry, and it uses no unofficial WhatsApp
  client library.
- Errors never contain message text, names, phone numbers or paths. Your data goes only to
  the command's output.

## Limits

- What `whts` prints is yours to protect. Output piped to a file, another program or an AI
  service goes wherever that takes it.
- While it runs, a copy of your database exists on your disk, readable only by your user.
- It sees only what WhatsApp Desktop has stored on this Mac. Media that was never
  downloaded is listed as `pending`.
- The database format is undocumented. What this project knows about it was observed, and a
  WhatsApp update can change it. `whts` then stops with exit code 4, and `whts doctor`
  shows what is missing.

## Development

```sh
make build   # builds bin/whts
make test
make lint    # needs golangci-lint
```

Tests use generated databases with invented data. Never put real chats, names or numbers
in an issue, test or commit; `whts doctor` output is safe to share.

## License

[MIT](LICENSE)
