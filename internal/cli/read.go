package cli

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// runChats lists chats: newest last message first, at most --max.
func runChats(ctx context.Context, e *env, o *options, _ []string) error {
	f := store.ChatFilter{Kind: o.kind, Max: limit(o)}
	return readList(ctx, e, o, "chats", func(s *store.Store, w *output.Writer) (bool, error) {
		return s.Chats(ctx, f, func(c store.Chat) error { return w.Item(chatRow(c)) })
	})
}

// runMessages prints the messages of one chat in a time range, oldest
// first; --max keeps the newest N of the range.
func runMessages(ctx context.Context, e *env, o *options, args []string) error {
	f := store.MessageFilter{Since: o.since, Until: o.until, Max: limit(o)}
	if o.daysSet {
		since := daysStart(time.Now(), o.days)
		f.Since = &since
	}
	return readList(ctx, e, o, "messages", func(s *store.Store, w *output.Writer) (bool, error) {
		return s.Messages(ctx, args[0], f, func(m store.Message) error { return w.Item(messageRow(m)) })
	})
}

// readList opens the store, streams one listing through a writer and
// finishes it: on success it closes the output (and, for jsonl and text,
// writes the truncation notice to stderr); on failure it closes a started
// json envelope with the error code and returns the error.
func readList(ctx context.Context, e *env, o *options, command string,
	read func(*store.Store, *output.Writer) (bool, error)) error {
	w := output.NewWriter(e.stdout, e.format, command, e.loc)
	var truncated bool
	err := store.With(ctx, e.dbDir, func(s *store.Store) error {
		var err error
		truncated, err = read(s, w)
		return err
	})
	if err != nil {
		if aerr := w.Abort(codeFor(ctx, err)); aerr != nil {
			return errors.Join(aerr, err)
		}
		return err
	}
	if err := w.Close(truncated); err != nil {
		return err
	}
	if truncated && e.format != output.JSON {
		output.WriteNotice(e.stderr, e.format, output.Truncated(o.max))
	}
	return nil
}

// maxDays caps --days: about 2,700 years, far before any message. Above it
// the start stays at the cap, so a huge value means "everything dated".
const maxDays = 1_000_000

// daysStart returns the start of the last days days before now. It uses
// calendar arithmetic, not a time.Duration (which overflows above about
// 106,751 days), and clamps huge values, so the start is never after now.
// The bound stays set: undated messages never match --days.
func daysStart(now time.Time, days int64) time.Time {
	if days > maxDays {
		days = maxDays
	}
	return now.AddDate(0, 0, -int(days))
}

// limit converts --max for the store, where 0 means no limit.
func limit(o *options) int {
	if !o.maxSet {
		return 0
	}
	if o.max > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(o.max)
}
