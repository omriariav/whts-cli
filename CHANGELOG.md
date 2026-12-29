# Changelog

All notable changes to `whts` are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). The output contract is versioned separately
by `schema_version` (see [docs/output.md](docs/output.md)).

## [Unreleased]

### Fixed

- If the installed CLI lacks `whts chats --name`, the skill now gives the user
  the command to update to `whts` 0.4.0 or newer and stops.

## [0.4.0] - 2026-12-29

### Added

- Use `whts chats --name TEXT` to find a chat by part of its name. List chats
  without the filter only if nothing matches. If several match, ask the user
  which one to use.

### Changed

- When a chat is missing or ambiguous, the error hint now suggests
  `whts chats --name TEXT` first.

### Fixed

- Date ranges with `--until` at or before the start set by `--since` or `--days`
  now return `invalid_argument` (exit 2).

## [0.3.0] - 2026-12-17

### Added

- A Claude Code plugin in this repository (`.claude-plugin/plugin.json`) with one
  skill, `/whts` (also `/whts:whts`). Only the user starts it. It checks access, finds
  the chat and reads a bounded range, treats message text as untrusted, does not save
  what it reads with memory tools, and stops on `no_access`. It pre-approves only
  `whts doctor`, `chats`, `messages` and `search`, and not `export-media`. The guard
  script ships with it, but its path changes with each plugin version:
  [docs/guard.md](docs/guard.md) says to copy it.
- `skills/whts/agents/openai.yaml` keeps the skill user-started in Codex, which does
  not read `disable-model-invocation`. When the plugin's path and the user's request
  are not filled in, as outside Claude Code, the skill says where `docs/` is and what
  the request is.
- The omri-marketplace repository carries a copy of the plugin, made from each
  release; this repository stays the source.
- The README and [docs/agents.md](docs/agents.md) say that what an agent reads goes to
  the AI provider, stays in the session transcript, and can be stored by plugins or
  hooks that record tool output.

### Fixed

- A guard test ran its steps in random order and could fail.

## [0.2.0] - 2026-12-17

### Added

- `scripts/whatsapp-guard.sh`: starts a command, such as an AI agent, in a macOS
  sandbox that cannot read or write WhatsApp's folders or the private copies `whts`
  makes, cannot move the folders or symlinks on the way to them, and cannot drive
  the tmux or Rex terminal it runs in. It runs its own tools by absolute path,
  smoke-tests the sandbox before starting anything and refuses to start Codex, which
  needs its own sandbox. See [docs/guard.md](docs/guard.md), which also has a Codex
  permission profile with the same denials.

### Changed

- The `no_access` hint now says first that a sandbox such as `whatsapp-guard.sh`
  blocks access on purpose, so run `whts` outside it, and only otherwise to grant Full
  Disk Access. [docs/agents.md](docs/agents.md) tells agents in a guard to tell the
  user instead of asking for more access.

## [0.1.0] - 2026-12-17

First release: a read-only command-line reader for the WhatsApp Desktop database on
macOS. Not affiliated with WhatsApp or Meta.

### Added

- `whts doctor`: checks the WhatsApp folder, access and database schema, and prints
  states and counts only.
- `whts chats`: lists chats, newest first, with `--kind` and `--max`.
- `whts messages <chat>`: prints one chat's messages oldest first, with `--since`,
  `--until`, `--days` and `--max` (which keeps the newest N).
- `whts search <query>`: finds messages whose text or media caption contains the query,
  across all chats or one (`--chat`), newest first.
- `whts export-media <chat | message-id> --out DIR`: copies attachments into a folder
  you choose. It never overwrites a file and never writes inside a WhatsApp folder.
- Output as `json` (default, one streamed envelope), `jsonl` or `text`, documented in
  [docs/output.md](docs/output.md) as `schema_version` 1.
- Documented exit codes, and errors and notices on stderr that never contain message
  text, names, phone numbers, ids or paths.
- `whts --version` prints the release tag when installed with
  `go install ...@v0.1.0`, and the commit otherwise.
- A guide for AI agents: [docs/agents.md](docs/agents.md).

### Security and privacy

- Reads only a private, read-only copy of the database, made per run and removed
  afterwards, also on Ctrl-C, SIGTERM and SIGHUP and when the output pipe closes.
- Never changes WhatsApp's files, never sends messages, and has no network code of its
  own and no telemetry.
- Text output escapes terminal control characters, including bidi overrides.

[Unreleased]: https://github.com/omriariav/whts-cli/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/omriariav/whts-cli/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/omriariav/whts-cli/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/omriariav/whts-cli/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/omriariav/whts-cli/releases/tag/v0.1.0
