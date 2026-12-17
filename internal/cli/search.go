package cli

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// maxQueryBytes caps the search query.
const maxQueryBytes = 1024

// runSearch prints the messages whose text contains the query, newest
// first, across all chats or in --chat.
func runSearch(ctx context.Context, e *env, o *options, args []string) error {
	q := args[0]
	switch {
	case q == "":
		return output.New(output.CodeInvalidArgument, "the search query is empty")
	case len(q) > maxQueryBytes:
		return output.New(output.CodeInvalidArgument, "the search query is longer than 1024 bytes")
	case !utf8.ValidString(q) || strings.ContainsRune(q, 0):
		return output.New(output.CodeInvalidArgument, "the search query is not valid UTF-8 text")
	}
	f := store.SearchFilter{Chat: o.chat, Since: o.since, Until: o.until, Max: limit(o)}
	if o.daysSet {
		since := daysStart(time.Now(), o.days)
		f.Since = &since
	}
	return readList(ctx, e, o, "search", func(s *store.Store, w *output.Writer) (bool, error) {
		return s.Search(ctx, q, f, func(r store.SearchResult) error { return w.Item(searchRow(r)) })
	})
}

type searchRow store.SearchResult

// WriteText prints a hit as a message line with the chat after the time:
//
//	2026-11-30 18:04  Hikers  Alex Example  the train tickets are booked
func (r searchRow) WriteText(l *output.Line) {
	m := messageRow(store.Message{ID: r.ID, ChatID: r.ChatID, Time: r.Time, FromMe: r.FromMe, Sender: r.Sender,
		Type: r.Type, RawType: r.RawType, Text: r.Text, Attachment: r.Attachment})
	l.Time(r.Time)
	if r.ChatName != nil && *r.ChatName != "" {
		l.Text(*r.ChatName)
	} else {
		l.Text(r.ChatID)
	}
	l.Text(m.senderLabel())
	l.Body(m.body())
}
