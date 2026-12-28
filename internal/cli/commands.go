package cli

import "flag"

// commands is the command table, in help order.
var commands = []command{
	{
		name:    "doctor",
		summary: "Check the WhatsApp folder, access and schema; print counts only",
		usage:   "",
		details: "Prints a report on stdout even when a check fails; the exit code says which.\n" +
			"The report holds states and counts only, no content or identifiers.",
		run: runDoctor,
	},
	{
		name:    "chats",
		summary: "List chats with kind, last message time and message count",
		usage:   "",
		flags: func(fs *flag.FlagSet, o *options) {
			maxFlag(fs, o)
			fs.Func("name", "", o.setName)
			fs.Var(kindValue{&o.kind, o}, "kind", "")
		},
		details: "Try --name first. List chats without it only if nothing matches.\n" +
			"If several match, ask the user which one to use.\n\nFlags:\n" +
			"  --name TEXT   literal substring of the chat name, ignoring case and direction marks\n" +
			"  --kind KIND   only chats of KIND: direct, group, channel, broadcast, other\n" +
			"  --max N       at most N matching chats, newest first",
		run: runChats,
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
		details: "<chat> is a chat id from whts chats, the phone JID of a chat stored under\n" +
			"an @lid id, or pk:<number>.\n\n" + rangeNote + "\nFlags:\n" + rangeHelp +
			"  --max N       keep the newest N messages in the range (printed oldest first)",
		run: runMessages,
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
		details: "Finds messages whose text (or image, video or gif caption) contains <query>\n" +
			"as typed. A-Z match either case; every other character matches exactly.\n" +
			"A query that starts with a dash goes after --: whts search -- -5\n\n" + rangeNote + "\nFlags:\n" +
			"  --chat CHAT   search only this chat\n" + rangeHelp +
			"  --max N       at most N results, newest first",
		run: runSearch,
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
		details: "Copies never overwrite an existing file. A bare number is a message id.\n" +
			"Other selectors identify chats. Date flags apply only to chats.\n\n" +
			rangeNote + "\nFlags:\n" +
			"  --out DIR     directory to copy into (required); created if only its last\n" +
			"                part is missing; never inside a WhatsApp folder\n" + rangeHelp,
		run: runExport,
	},
}

const rangeNote = "Dates (YYYY-MM-DD) start at local midnight. JSON and JSONL times are UTC.\n" +
	"--since is inclusive and --until is exclusive. For one local day use\n" +
	"--since 2024-03-01 --until 2024-03-02.\n"

const rangeHelp = "" +
	"  --since TIME  from this date or RFC 3339 time, inclusive\n" +
	"  --until TIME  before this date or RFC 3339 time, exclusive\n" +
	"  --days N      start N calendar days ago at the current local time\n" +
	"                (cannot be combined with --since)\n"

func maxFlag(fs *flag.FlagSet, o *options) {
	fs.Var(countValue{&o.max, &o.maxSet, o}, "max", "")
}

func rangeFlags(fs *flag.FlagSet, o *options) {
	fs.Var(timeValue{&o.since, o}, "since", "")
	fs.Var(timeValue{&o.until, o}, "until", "")
	fs.Var(countValue{&o.days, &o.daysSet, o}, "days", "")
}
