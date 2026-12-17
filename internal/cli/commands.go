package cli

import (
	"context"
	"flag"

	"github.com/omriariav/whts-cli/internal/output"
)

// commands is the command table, in help order.
var commands = []command{
	{
		name:    "doctor",
		summary: "Check the WhatsApp folder, access and schema; print counts only",
		usage:   "",
		details: "Prints a report on stdout even when a check fails; the exit code says which.",
		run: func(ctx context.Context, e *env, o *options, args []string) error {
			return output.New(output.CodeNotImplemented, "command not implemented yet", output.Name("command", "doctor"))
		},
	},
	{
		name:    "chats",
		summary: "List chats with kind, last message time and message count",
		usage:   "",
		flags: func(fs *flag.FlagSet, o *options) {
			maxFlag(fs, o)
			fs.Var(kindValue{&o.kind, o}, "kind", "")
		},
		details: "Flags:\n" +
			"  --kind KIND   only chats of KIND: direct, group, channel, broadcast, other\n" +
			"  --max N       at most N chats, newest first",
		run: func(ctx context.Context, e *env, o *options, args []string) error {
			return output.New(output.CodeNotImplemented, "command not implemented yet", output.Name("command", "chats"))
		},
	},
	{
		name:    "messages",
		summary: "Print the messages of one chat in a time range",
		usage:   "<chat>",
		minArgs: 1, maxArgs: 1,
		flags: func(fs *flag.FlagSet, o *options) {
			rangeFlags(fs, o)
			maxFlag(fs, o)
		},
		details: "<chat> is a chat id from whts chats.\n\nFlags:\n" + rangeHelp +
			"  --max N       keep the newest N messages in the range (printed oldest first)",
		run: func(ctx context.Context, e *env, o *options, args []string) error {
			return output.New(output.CodeNotImplemented, "command not implemented yet", output.Name("command", "messages"))
		},
	},
	{
		name:    "search",
		summary: "Search message text across chats or in one chat",
		usage:   "<query>",
		minArgs: 1, maxArgs: 1,
		flags: func(fs *flag.FlagSet, o *options) {
			fs.Var(textValue{&o.chat, o}, "chat", "")
			rangeFlags(fs, o)
			maxFlag(fs, o)
		},
		details: "Flags:\n" +
			"  --chat CHAT   search only this chat\n" + rangeHelp +
			"  --max N       at most N results, newest first",
		run: func(ctx context.Context, e *env, o *options, args []string) error {
			return output.New(output.CodeNotImplemented, "command not implemented yet", output.Name("command", "search"))
		},
	},
	{
		name:    "export-media",
		summary: "Copy the attachments of a chat or one message to a directory",
		usage:   "<chat | message-id> --out DIR",
		minArgs: 1, maxArgs: 1,
		flags: func(fs *flag.FlagSet, o *options) {
			fs.Var(textValue{&o.out, o}, "out", "")
			rangeFlags(fs, o)
		},
		details: "Copies only; never overwrites an existing file.\n\nFlags:\n" +
			"  --out DIR     directory to copy into (required)\n" + rangeHelp,
		run: func(ctx context.Context, e *env, o *options, args []string) error {
			if o.out == "" {
				return output.New(output.CodeUsage, "missing --out")
			}
			return output.New(output.CodeNotImplemented, "command not implemented yet", output.Name("command", "export-media"))
		},
	},
}

const rangeHelp = "" +
	"  --since TIME  from this date (YYYY-MM-DD, local) or RFC 3339 time\n" +
	"  --until TIME  before this date or time\n" +
	"  --days N      the last N days (not with --since)\n"

func maxFlag(fs *flag.FlagSet, o *options) {
	fs.Var(countValue{&o.max, &o.maxSet, o}, "max", "")
}

func rangeFlags(fs *flag.FlagSet, o *options) {
	fs.Var(timeValue{&o.since, o}, "since", "")
	fs.Var(timeValue{&o.until, o}, "until", "")
	fs.Var(countValue{&o.days, &o.daysSet, o}, "days", "")
}
