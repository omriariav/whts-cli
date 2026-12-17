package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type SearchFilter struct {
	Chat         string     // a chat selector as for Messages; empty searches every chat
	Since, Until *time.Time // inclusive lower bound, exclusive upper bound
	Max          int        // zero means unlimited, otherwise the first Max hits
}

// SearchResult is a Message with the chat's name after its id.
type SearchResult struct {
	ID         string      `json:"id"`
	ChatID     string      `json:"chat_id"`
	ChatName   *string     `json:"chat_name"`
	Time       *time.Time  `json:"time"`
	FromMe     bool        `json:"from_me"`
	Sender     *Sender     `json:"sender"`
	Type       string      `json:"type"`
	RawType    *int64      `json:"raw_type"`
	Text       *string     `json:"text"`
	Attachment *Attachment `json:"attachment"`
}

func searchResult(m Message, chatName *string) SearchResult {
	return SearchResult{ID: m.ID, ChatID: m.ChatID, ChatName: chatName, Time: m.Time, FromMe: m.FromMe,
		Sender: m.Sender, Type: m.Type, RawType: m.RawType, Text: m.Text, Attachment: m.Attachment}
}

// errOrder means SQLite returned hits out of the documented order. It is
// a safety net: the order is checked rather than assumed.
var errOrder = errors.New("search results out of order")

// Search streams the messages whose printed text contains query, newest
// first (null dates last, then id descending), across all chats or one.
//
// SQL selects candidates with LIKE (ASCII case folding only, %, _ and \
// escaped): the message text, and the stored title of a row with empty
// text, which becomes the printed text of an image, video or gif. Each
// candidate is built into the same record as Messages, and kept only if its
// printed text contains the query under the same rule. So a row whose text
// is suppressed (system, deleted, JID residue) or a document title never
// counts towards Max or truncation.
//
// Only the keys are sorted; the rows are joined after the sort, so memory
// does not grow with the size of the matching messages.
func (s *Store) Search(ctx context.Context, query string, f SearchFilter, emit func(SearchResult) error) (bool, error) {
	q, args, err := s.searchQuery(ctx, query, f)
	if err != nil {
		return false, err
	}
	directory, err := s.loadNames(ctx)
	if err != nil {
		return false, err
	}
	chats := map[int64]Chat{} // one entry per chat, not per message
	folded := asciiLower(query)
	var prev *messageRow
	emitted, truncated := 0, false
	err = visit(ctx, s.db, q, args, func(rows *sql.Rows) (bool, error) {
		var r messageRow
		var c session
		if err := scanMessage(rows, &r, &c.pk, &c.jid, &c.name); err != nil {
			return false, dbError(ctx, err)
		}
		if prev != nil && !after(*prev, r) {
			return false, errOrder
		}
		prev = &r
		chat, ok := chats[c.pk]
		if !ok {
			chat = s.chat(c)
			chats[c.pk] = chat
		}
		m := s.message(chat, strings.TrimSpace(c.jid.String), directory, r)
		if m.Text == nil || !strings.Contains(asciiLower(*m.Text), folded) {
			return true, nil
		}
		if f.Max > 0 && emitted == f.Max {
			truncated = true
			return false, nil
		}
		emitted++
		return true, emit(searchResult(m, chat.Name))
	})
	return truncated, err
}

// searchQuery builds the candidate query: the matching keys sorted in a
// subquery, then joined to the full rows and their chat.
func (s *Store) searchQuery(ctx context.Context, query string, f SearchFilter) (string, []any, error) {
	// LIKE stops at an embedded NUL and can skip BLOBs. Pass these
	// values to the Go check, including empty BLOBs that yield captions.
	candidate := func(col string) string {
		return "(" + col + " LIKE ? ESCAPE '\\' OR typeof(" + col + ") = 'blob' OR instr(" + col + ", char(0)) > 0)"
	}
	where := []string{candidate("m.ZTEXT")}
	pattern := "%" + likeEscape(query) + "%"
	args := []any{pattern}
	mediaJoin := ""
	if s.schema.has("ZWAMESSAGE", "ZMEDIAITEM") && s.schema.has("ZWAMEDIAITEM", "Z_PK") && s.schema.has("ZWAMEDIAITEM", "ZTITLE") {
		mediaJoin = " LEFT JOIN ZWAMEDIAITEM a ON a.Z_PK = m.ZMEDIAITEM"
		where[0] = "(" + where[0] + " OR ((m.ZTEXT IS NULL OR m.ZTEXT = '') AND " + candidate("a.ZTITLE") + "))"
		args = append(args, pattern)
	}
	if f.Chat != "" {
		c, err := s.resolve(ctx, f.Chat)
		if err != nil {
			return "", nil, err
		}
		where = append(where, "m.ZCHATSESSION = ?")
		args = append(args, c.pk)
	}
	if f.Since != nil {
		where = append(where, "m.ZMESSAGEDATE >= ?")
		args = append(args, coreSeconds(*f.Since))
	}
	if f.Until != nil {
		where = append(where, "m.ZMESSAGEDATE < ?")
		args = append(args, coreSeconds(*f.Until))
	}
	// LIMIT -1 keeps SQLite from flattening the sorted key list into the
	// outer join; CROSS JOIN keeps it the outer loop.
	keys := "SELECT m.Z_PK AS k FROM ZWAMESSAGE m" + mediaJoin +
		" WHERE " + strings.Join(where, " AND ") +
		" ORDER BY CAST(m.ZMESSAGEDATE AS REAL) DESC NULLS LAST, m.Z_PK DESC LIMIT -1"
	fields, joins := s.schema.messageColumns()
	fields = append(fields, "c.Z_PK", "c.ZCONTACTJID", "c.ZPARTNERNAME")
	q := "SELECT " + strings.Join(fields, ", ") + " FROM (" + keys + ") AS hits" +
		" CROSS JOIN ZWAMESSAGE m ON m.Z_PK = hits.k" +
		" JOIN ZWACHATSESSION c ON c.Z_PK = m.ZCHATSESSION" + joins
	return q, args, nil
}

// after reports whether b comes strictly after a in search order: date
// descending with nulls last, then id descending.
func after(a, b messageRow) bool {
	switch {
	case a.date == nil && b.date != nil:
		return false
	case a.date != nil && b.date == nil:
		return true
	case a.date != nil && *a.date != *b.date:
		return *b.date < *a.date
	default:
		return b.pk < a.pk
	}
}

// likeEscape makes every character of s literal in a LIKE pattern with
// ESCAPE '\'.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// asciiLower folds A-Z only, as SQLite's built-in LIKE does. Bytes of
// multi-byte UTF-8 characters are all >= 0x80 and stay as they are.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
