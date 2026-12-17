# whts-cli

`whts` is a read-only command-line tool for macOS. It reads the local database that
the WhatsApp Desktop app keeps on your own Mac and prints your chats and messages as
structured output, for you or for an AI agent.

> **Not affiliated with WhatsApp.** This is an independent open-source project. It is
> not affiliated with, endorsed by, sponsored by or supported by WhatsApp or Meta.
> "WhatsApp" is a trademark of its owner and is used here only to say which app's
> local files the tool reads.

**Status: in development.** There is no release yet and the commands are not
implemented. The planned scope is in [BRIEF.md](BRIEF.md).

## Principles

- **Read-only.** It never sends a message, marks anything as read or changes a
  WhatsApp file. It works on a private temporary copy of the database.
- **Local only.** No network access, no telemetry and no unofficial WhatsApp client
  libraries.
- **Quiet logs.** Logs and errors never contain message text, names or phone numbers.

The database format is undocumented. What this project knows about it was observed and
may change with any WhatsApp update.

## License

[MIT](LICENSE)
