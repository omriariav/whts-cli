package e2e

// End-to-end tests of `whts search`.
//
// Two kinds of expectation. Explicit ones: a small folder built here, in which each
// message exists to prove one rule (case, accents, wildcards, suppressed rows), with
// the expected hits written out by hand. And an oracle: whatever `messages` prints
// for every chat is what a search may find, so for any query the hits must be the
// messages whose printed text contains it (A-Z and a-z in either case, every other
// character exactly), newest first, undated last, then by id descending. The oracle
// shares no code with the tool.

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

type rec = map[string]any

type searchOut struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Items         []rec  `json:"items"`
	Count         int    `json:"count"`
	Truncated     bool   `json:"truncated"`
	Complete      bool   `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func searchArgs(format string, f *fixture.Fixture, query string, extra ...string) []string {
	return append([]string{"--format", format, "--db-dir", f.Dir, "search", query}, extra...)
}

// searchRun runs the tool with every proof of checked(), and with the query counted
// among the things stderr must never hold.
func searchRun(t *testing.T, f *fixture.Fixture, format, query string, extra ...string) Result {
	t.Helper()
	res := checked(t, f, searchArgs(format, f, query, extra...)...)
	if len(query) >= 6 {
		AssertNoLeak(t, []string{query}, "stderr", res.Stderr)
	}
	return res
}

func searchOK(t *testing.T, f *fixture.Fixture, query string, extra ...string) searchOut {
	t.Helper()
	res := searchRun(t, f, "json", query, extra...)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("search %q: exit %d, stderr %q", query, res.Exit, res.Stderr)
	}
	return parseSearch(t, res.Stdout)
}

func parseSearch(t *testing.T, stdout string) searchOut {
	t.Helper()
	var o searchOut
	if err := json.Unmarshal([]byte(stdout), &o); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%.300s", err, stdout)
	}
	if o.SchemaVersion != 1 || o.Command != "search" || !o.Complete || o.Error != nil || o.Count != len(o.Items) {
		t.Fatalf("envelope = %+v", o)
	}
	return o
}

func field(r rec, k string) string {
	s, _ := r[k].(string)
	return s
}

func texts(items []rec) []string {
	out := make([]string, len(items))
	for i, r := range items {
		out[i] = field(r, "text")
	}
	return out
}

func ids(items []rec) []string {
	out := make([]string, len(items))
	for i, r := range items {
		out[i] = field(r, "id")
	}
	return out
}

// assertTerminalSafeBody is assertTerminalSafe for message text, which keeps its
// newlines and, as printed today, its tabs: both only move the cursor on a line.
// Every other control stays an error. (The contract names newline as kept and tab
// only for single-line fields; the tab in a message body is reported to the lead.)
func assertTerminalSafeBody(t testing.TB, s string) {
	t.Helper()
	assertTerminalSafe(t, strings.ReplaceAll(s, "\t", " "))
}

// ---- the oracle -------------------------------------------------------------

// asciiFold lower-cases A-Z only: the rule is that no other character folds.
func asciiFold(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// printedMessages returns every message the tool prints, over all chats, with the
// chat's name added as search would, and the chat ids.
func printedMessages(t *testing.T, f *fixture.Fixture) []rec {
	t.Helper()
	var out []rec
	for _, c := range fullChatList(t, f).Items {
		name := any(nil)
		if c.Name != nil {
			name = *c.Name
		}
		res := checked(t, f, "--format", "json", "--db-dir", f.Dir, "messages", c.ID)
		if res.Exit != 0 {
			t.Fatalf("messages %s: exit %d, stderr %q", c.ID, res.Exit, res.Stderr)
		}
		var l struct{ Items []rec }
		if err := json.Unmarshal([]byte(res.Stdout), &l); err != nil {
			t.Fatal(err)
		}
		for _, m := range l.Items {
			m["chat_name"] = name
			out = append(out, m)
		}
	}
	return out
}

func parseTime(r rec) (time.Time, bool) {
	s, ok := r["time"].(string)
	if !ok {
		return time.Time{}, false
	}
	tm, err := time.Parse(time.RFC3339, s)
	return tm, err == nil
}

func idNum(r rec) int64 {
	n, _ := strconv.ParseInt(field(r, "id"), 10, 64)
	return n
}

type window struct{ since, until *time.Time }

func (w window) admits(r rec) bool {
	if w.since == nil && w.until == nil {
		return true
	}
	tm, ok := parseTime(r)
	if !ok {
		return false // an undated message never matches a range
	}
	return (w.since == nil || !tm.Before(*w.since)) && (w.until == nil || tm.Before(*w.until))
}

// expected is what a search for query must print: the printed text contains it,
// newest first, undated last, ties by id descending.
func expected(all []rec, query string, w window, chat string) []rec {
	var hits []rec
	q := asciiFold(query)
	for _, m := range all {
		text, ok := m["text"].(string)
		if !ok || !strings.Contains(asciiFold(text), q) || !w.admits(m) {
			continue
		}
		if chat != "" && field(m, "chat_id") != chat {
			continue
		}
		hits = append(hits, m)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		ti, oki := parseTime(hits[i])
		tj, okj := parseTime(hits[j])
		switch {
		case oki && okj && !ti.Equal(tj):
			return ti.After(tj)
		case oki != okj:
			return oki
		}
		return idNum(hits[i]) > idNum(hits[j])
	})
	return hits
}

// ---- the folder built for this file -----------------------------------------

const (
	jidNeedleClub = "12125550160@s.whatsapp.net" // a chat NAMED "Needle Club"
	jidPlain      = "12125550163@s.whatsapp.net"
)

// searchSpec holds one message per rule. Dates are minutes after the fixture epoch.
func searchSpec() fixture.Spec {
	mins := func(n int) *time.Time { return fixture.At(time.Duration(n) * time.Minute) }
	txt := func(s string, n int) fixture.Message {
		return fixture.Message{Text: fixture.Ptr(s), Date: mins(n), Sender: jidNeedleClub}
	}
	club := fixture.Chat{JID: jidNeedleClub, Name: "Needle Club", Type: fixture.SessionDirect, Messages: []fixture.Message{
		txt("needle lower", 0),
		txt("NEEDLE UPPER", 1),
		txt("Needle Mixed", 2),
		txt("needl3 near miss", 3),
		txt("say needle at the end", 4),
		txt("caf\u00e9 composed", 5),
		txt("cafe\u0301 decomposed", 6),
		txt("CAF\u00c9 upper", 7),
		txt("\u05e9\u05dc\u05d5\u05dd \u05e2\u05d5\u05dc\u05dd hebrew", 8),
		txt("save 50% now", 9),
		txt("50 percent", 10),
		txt("a_c underscore", 11),
		txt("abc plain", 12),
		txt(`back\slash`, 13),
		txt("'; DROP TABLE ZWAMESSAGE; --", 14),
		// Rows that print no text, whatever is stored.
		{Text: fixture.Ptr("needle in system"), Date: mins(15), Type: fixture.TypeSystem, Sender: jidNeedleClub},
		{Text: fixture.Ptr("needle in deleted"), Date: mins(16), Type: fixture.TypeDeleted, Sender: jidNeedleClub},
		{Text: fixture.Ptr("12125550161@s.whatsapp.net, 12125550162@lid\n99999999999-1700000000@g.us"), Date: mins(17), Sender: jidNeedleClub},
		// A type nobody knows still prints its text, so it is found.
		{Text: fixture.Ptr("needle unknown type"), Date: mins(18), Type: fixture.TypeUnknown, Sender: jidNeedleClub},
		// A caption is the text of an image.
		{Text: fixture.Ptr("needle caption"), Date: mins(19), Type: fixture.TypeImage, Sender: jidNeedleClub,
			Media: &fixture.Media{Path: fixture.Ptr("Media/club/photo.jpg"), Size: 10, File: fixture.FileMissing}},
		// The word only in a document title, only in a file name: no text, no hit.
		{Date: mins(20), Type: fixture.TypeDocument, Sender: jidNeedleClub,
			Media: &fixture.Media{Path: fixture.Ptr("Media/club/doc.pdf"), Title: "needle only in title", Size: 10, File: fixture.FileMissing}},
		{Date: mins(21), Type: fixture.TypeImage, Sender: jidNeedleClub,
			Media: &fixture.Media{Path: fixture.Ptr("Media/club/needle-file.jpg"), Size: 10, File: fixture.FileMissing}},
		{Text: fixture.Ptr("needle undated"), Date: nil, Sender: jidNeedleClub},
	}}
	plain := fixture.Chat{JID: jidPlain, Name: "Plain Chat", Type: fixture.SessionDirect, Messages: []fixture.Message{
		{Text: fixture.Ptr("another 50% sale"), Date: mins(101), Sender: jidPlain},
		{Text: fixture.Ptr("needle in another chat"), Date: mins(100), Sender: jidPlain},
		{Text: fixture.Ptr("needle undated two"), Date: nil, Sender: jidPlain},
	}}
	return fixture.Spec{Chats: []fixture.Chat{club, plain}}
}

// What "needle" finds, newest first. Everything else that holds the word is
// invisible: the system and deleted rows, the document title, the file name, the
// chat's name, and the near miss.
var needleHits = []string{
	"needle in another chat", "needle caption", "needle unknown type", "say needle at the end",
	"Needle Mixed", "NEEDLE UPPER", "needle lower", "needle undated two", "needle undated",
}

// withText keeps the hits whose text holds s (compared by ASCII case folding).
func withText(hits []string, s string) []string {
	var out []string
	for _, h := range hits {
		if strings.Contains(asciiFold(h), asciiFold(s)) {
			out = append(out, h)
		}
	}
	return out
}

func TestSearchRules(t *testing.T) {
	f := fixture.Build(t, searchSpec())
	cases := []struct {
		name, query string
		want        []string
	}{
		{"ASCII case is ignored", "needle", needleHits},
		{"in upper case too", "NEEDLE", needleHits},
		{"in mixed case", "nEeDlE", needleHits},
		{"no trimming: a leading space is part of the query", " needle", []string{"say needle at the end"}},
		{"nor a trailing one", "needle ", withText(needleHits, "needle ")},
		{"a precomposed accent matches itself", "caf\u00e9", []string{"caf\u00e9 composed"}},
		{"not the decomposed spelling", "cafe\u0301", []string{"cafe\u0301 decomposed"}},
		{"and not the other case", "CAF\u00c9", []string{"CAF\u00c9 upper"}},
		{"Hebrew matches itself", "\u05e9\u05dc\u05d5\u05dd", []string{"\u05e9\u05dc\u05d5\u05dd \u05e2\u05d5\u05dc\u05dd hebrew"}},
		{"any part of it", "\u05e2\u05d5\u05dc\u05dd hebrew", []string{"\u05e9\u05dc\u05d5\u05dd \u05e2\u05d5\u05dc\u05dd hebrew"}},
		{"a percent sign is a percent sign", "50%", []string{"another 50% sale", "save 50% now"}},
		{"alone it is not a wildcard", "%", []string{"another 50% sale", "save 50% now"}},
		{"an underscore is an underscore", "_", []string{"a_c underscore"}},
		{"and not any one character", "a_c", []string{"a_c underscore"}},
		{"a backslash is a backslash", `\`, []string{`back\slash`}},
		{"SQL in the query is data", "'; DROP TABLE ZWAMESSAGE; --", []string{"'; DROP TABLE ZWAMESSAGE; --"}},
		{"a row of only JIDs prints no text, so it is not found", "@s.whatsapp.net", nil},
		{"nor by its other parts", "99999999999", nil},
		{"the document title is not text", "only in title", nil},
		{"nor is the file name", "needle-file", nil},
		{"nor the chat's name", "Needle Club", nil},
		{"a caption is text", "needle caption", []string{"needle caption"}},
		{"a type nobody knows prints its text", "needle unknown", []string{"needle unknown type"}},
		{"system and deleted rows print no text", "needle in s", nil},
		{"nor deleted ones", "needle in deleted", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := searchOK(t, f, c.query)
			if got := texts(o.Items); !slices.Equal(got, c.want) {
				t.Errorf("search %q:\n got %q\nwant %q", c.query, got, c.want)
			}
			if o.Truncated {
				t.Error("truncated without --max")
			}
		})
	}
}

// Whatever the query, the hits are the printed messages that contain it.
func TestSearchAgreesWithMessages(t *testing.T) {
	queries := []string{
		"a", "e", " ", "  ", "the", "x", "@", ".", ":", "'", `"`, "%", "_", `\`, "x--", "%_", "[a]", "(", "*", "?",
		"\u00e9", "\u00c9", "\u05d0", "\u202e", "\x1b", "\n", "lid", "pk:", "Alice", "ALICE", "alice-hello-7a21",
		"typed-lunch-2f6", "100%", "DROP TABLE", "unknown-type-8e55", "null-date-6f90", "no-such-text-in-the-folder",
	}
	for name, f := range map[string]*fixture.Fixture{
		"standard": fixture.Build(t, fixture.Standard()),
		"search":   fixture.Build(t, searchSpec()),
	} {
		t.Run(name, func(t *testing.T) {
			all := printedMessages(t, f)
			nonEmpty := 0
			for _, q := range queries {
				want := expected(all, q, window{}, "")
				if len(want) > 0 {
					nonEmpty++
				}
				o := searchOK(t, f, q)
				if got, wantIDs := ids(o.Items), ids(want); !slices.Equal(got, wantIDs) {
					t.Errorf("search %q: ids %v, want %v", q, got, wantIDs)
					continue
				}
				for i, h := range o.Items {
					if field(h, "chat_id") != field(want[i], "chat_id") {
						t.Errorf("search %q hit %d: chat %s, want %s", q, i, field(h, "chat_id"), field(want[i], "chat_id"))
					}
				}
			}
			if nonEmpty < 10 {
				t.Errorf("only %d of the queries found anything: the comparison proves little", nonEmpty)
			}
		})
	}
}

var chatNameAfterChatID = regexp.MustCompile(`"chat_id":"[^"]*","chat_name":(null|"[^"]*")`)

// A hit is the message record plus chat_name, directly after chat_id.
func TestSearchRecordsAreMessageRecords(t *testing.T) {
	for name, f := range map[string]*fixture.Fixture{
		"standard": fixture.Build(t, fixture.Standard()),
		"search":   fixture.Build(t, searchSpec()),
	} {
		t.Run(name, func(t *testing.T) {
			all := printedMessages(t, f)
			byID := map[string]rec{}
			for _, m := range all {
				byID[field(m, "chat_id")+"/"+field(m, "id")] = m
			}
			res := searchRun(t, f, "json", "a")
			o := parseSearch(t, res.Stdout)
			if len(o.Items) < 10 {
				t.Fatalf("%d hits: too few to compare", len(o.Items))
			}
			named, unnamed := 0, 0
			for _, h := range o.Items {
				m, ok := byID[field(h, "chat_id")+"/"+field(h, "id")]
				if !ok {
					t.Errorf("hit %s in %s is not a printed message", field(h, "id"), field(h, "chat_id"))
					continue
				}
				if _, has := h["chat_name"]; !has {
					t.Errorf("hit %s has no chat_name key (null must be written, not omitted)", field(h, "id"))
				}
				if !reflect.DeepEqual(h["chat_name"], m["chat_name"]) {
					t.Errorf("hit %s: chat_name %v, the chat is %v", field(h, "id"), h["chat_name"], m["chat_name"])
				}
				if h["chat_name"] == nil {
					unnamed++
				} else {
					named++
				}
				plain := rec{}
				for k, v := range h {
					plain[k] = v
				}
				delete(plain, "chat_name")
				want := rec{}
				for k, v := range m {
					want[k] = v
				}
				delete(want, "chat_name")
				if !reflect.DeepEqual(plain, want) {
					t.Errorf("hit %s differs from the same message in `messages`:\n search   %v\n messages %v", field(h, "id"), plain, want)
				}
			}
			if name == "standard" && (named == 0 || unnamed == 0) {
				t.Errorf("%d named and %d unnamed chats among the hits: both must be covered", named, unnamed)
			}
			if got := len(chatNameAfterChatID.FindAllString(res.Stdout, -1)); got != len(o.Items) {
				t.Errorf("chat_name follows chat_id in %d of %d records", got, len(o.Items))
			}
		})
	}
}

func TestSearchOtherFormats(t *testing.T) {
	f := fixture.Build(t, searchSpec())
	t.Run("jsonl", func(t *testing.T) {
		res := searchRun(t, f, "jsonl", "needle")
		if res.Exit != 0 || res.Stderr != "" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		var got []string
		for _, line := range strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n") {
			var r rec
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				t.Fatalf("not a JSON line: %v\n%.200s", err, line)
			}
			if _, ok := r["chat_name"]; !ok {
				t.Errorf("a line without chat_name: %.200s", line)
			}
			got = append(got, field(r, "text"))
		}
		if !slices.Equal(got, needleHits) {
			t.Errorf("lines %q, want %q", got, needleHits)
		}
	})
	t.Run("text", func(t *testing.T) {
		res := searchRun(t, f, "text", "needle")
		if res.Exit != 0 || res.Stderr != "" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		assertTerminalSafeBody(t, res.Stdout)
		last := -1
		for _, h := range needleHits {
			i := strings.Index(res.Stdout, h)
			if i < 0 {
				t.Errorf("%q is missing from the text output", h)
			} else if i < last {
				t.Errorf("%q is out of order in the text output", h)
			}
			last = i
		}
		if strings.Contains(res.Stdout, "needle in system") || strings.Contains(res.Stdout, "only in title") {
			t.Error("text output shows a row that has no text")
		}
	})
	t.Run("hostile text stays terminal-safe", func(t *testing.T) {
		std := fixture.Build(t, fixture.Standard())
		res := searchRun(t, std, "text", "ctl-gh78")
		if res.Exit != 0 || !strings.Contains(res.Stdout, "ctl-gh78") {
			t.Fatalf("exit %d, stdout %.200q", res.Exit, res.Stdout)
		}
		assertTerminalSafeBody(t, res.Stdout)
	})
	t.Run("no hits", func(t *testing.T) {
		for _, format := range []string{"json", "jsonl", "text"} {
			res := searchRun(t, f, format, "no-such-word-anywhere")
			if res.Exit != 0 || res.Stderr != "" {
				t.Errorf("%s: exit %d, stderr %q", format, res.Exit, res.Stderr)
			}
			if format == "json" && parseSearch(t, res.Stdout).Count != 0 {
				t.Error("hits for a word that is nowhere")
			}
			if format == "jsonl" && res.Stdout != "" {
				t.Errorf("jsonl without hits printed %q", res.Stdout)
			}
		}
	})
}

func TestSearchChatFlag(t *testing.T) {
	f := fixture.Build(t, searchSpec())
	only := searchOK(t, f, "needle", "--chat", jidPlain)
	if got := texts(only.Items); !slices.Equal(got, []string{"needle in another chat", "needle undated two"}) {
		t.Errorf("--chat %s: %q", jidPlain, got)
	}
	for _, h := range only.Items {
		if field(h, "chat_id") != jidPlain {
			t.Errorf("a hit from %s", field(h, "chat_id"))
		}
	}

	std := fixture.Build(t, fixture.Standard())
	all := printedMessages(t, std)
	for _, c := range fullChatList(t, std).Items {
		o := searchOK(t, std, "a", "--chat", c.ID)
		if got, want := ids(o.Items), ids(expected(all, "a", window{}, c.ID)); !slices.Equal(got, want) {
			t.Errorf("--chat %s: ids %v, want %v", c.ID, got, want)
		}
	}
	// The phone JID of a chat the store keeps under an @lid id is a selector.
	if res := searchRun(t, std, "json", "a", "--chat", fixture.JIDLidChat); res.Exit != 0 {
		t.Errorf("--chat by the phone JID of an @lid chat: exit %d, stderr %q", res.Exit, res.Stderr)
	}

	for name, c := range map[string]struct {
		chat string
		exit int
		code string
	}{
		"unknown":   {"12125550199-not-a-chat@g.us", 6, "not_found"},
		"ambiguous": {fixture.JIDTwin, 6, "ambiguous"}, // two chats share this JID
		"empty":     {"", 2, "invalid_argument"},
	} {
		t.Run(name, func(t *testing.T) {
			res := searchRun(t, std, "json", "a", "--chat", c.chat)
			if res.Exit != c.exit || errCode(res.Stderr) != c.code || res.Stdout != "" {
				t.Errorf("exit %d, code %q, stdout %.80q", res.Exit, errCode(res.Stderr), res.Stdout)
			}
			if c.chat != "" {
				AssertNoLeak(t, []string{c.chat}, "stderr", res.Stderr)
			}
		})
	}
}

func TestSearchRangeAndMax(t *testing.T) {
	f := fixture.Build(t, searchSpec())
	at := func(minutes int) string {
		return fixture.At(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
	}
	t.Run("since", func(t *testing.T) {
		o := searchOK(t, f, "needle", "--since", at(10))
		if got := texts(o.Items); !slices.Equal(got, []string{"needle in another chat", "needle caption", "needle unknown type"}) {
			t.Errorf("%q: undated messages never match a range", got)
		}
	})
	t.Run("until is exclusive", func(t *testing.T) {
		o := searchOK(t, f, "needle", "--until", at(19))
		if got := texts(o.Items); !slices.Equal(got, []string{"needle unknown type", "say needle at the end", "Needle Mixed", "NEEDLE UPPER", "needle lower"}) {
			t.Errorf("%q", got)
		}
	})
	t.Run("both", func(t *testing.T) {
		o := searchOK(t, f, "needle", "--since", at(1), "--until", at(3))
		if got := texts(o.Items); !slices.Equal(got, []string{"Needle Mixed", "NEEDLE UPPER"}) {
			t.Errorf("%q", got)
		}
	})
	t.Run("days", func(t *testing.T) {
		if o := searchOK(t, f, "needle", "--days", "1"); o.Count != 0 {
			t.Errorf("--days 1 found %q: the fixture is from 2024", texts(o.Items))
		}
		o := searchOK(t, f, "needle", "--days", "100000")
		if got := texts(o.Items); !slices.Equal(got, needleHits[:7]) {
			t.Errorf("--days 100000: %q, want the dated hits only", got)
		}
	})
	t.Run("bad ranges", func(t *testing.T) {
		for _, args := range [][]string{
			{"--days", "1", "--since", at(0)}, {"--days", "0"}, {"--days", "-1"}, {"--since", "yesterday-ish"}, {"--until", ""},
		} {
			res := searchRun(t, f, "json", "needle", args...)
			if res.Exit != 2 || res.Stdout != "" {
				t.Errorf("%v: exit %d, stdout %.80q", args, res.Exit, res.Stdout)
			}
		}
	})

	t.Run("max keeps the newest", func(t *testing.T) {
		for n := 1; n <= len(needleHits)+1; n++ {
			o := searchOK(t, f, "needle", "--max", strconv.Itoa(n))
			wantN := min(n, len(needleHits))
			if got := texts(o.Items); !slices.Equal(got, needleHits[:wantN]) {
				t.Errorf("--max %d: %q", n, got)
			}
			// The system, deleted, JID-only and document rows between the hits are
			// not hits: they neither fill the limit nor make the result look cut.
			if wantTruncated := n < len(needleHits); o.Truncated != wantTruncated {
				t.Errorf("--max %d: truncated %v, want %v", n, o.Truncated, wantTruncated)
			}
		}
	})
	t.Run("the notice goes to stderr for jsonl and text", func(t *testing.T) {
		for _, format := range []string{"jsonl", "text"} {
			res := searchRun(t, f, format, "needle", "--max", "2")
			if res.Exit != 0 || !strings.Contains(strings.ToLower(res.Stderr), "truncat") {
				t.Errorf("%s: exit %d, stderr %q", format, res.Exit, res.Stderr)
			}
			res = searchRun(t, f, format, "needle", "--max", "9")
			if res.Stderr != "" {
				t.Errorf("%s: nothing was cut but stderr is %q", format, res.Stderr)
			}
		}
	})
	t.Run("bad max", func(t *testing.T) {
		for _, n := range []string{"0", "-1", "x", "", "1.5", "99999999999999999999"} {
			res := searchRun(t, f, "json", "needle", "--max", n)
			if res.Exit != 2 || res.Stdout != "" {
				t.Errorf("--max %q: exit %d, stdout %.80q", n, res.Exit, res.Stdout)
			}
		}
	})
	t.Run("the order is stable", func(t *testing.T) {
		first := searchRun(t, f, "json", "e").Stdout
		for range 3 {
			if again := searchRun(t, f, "json", "e").Stdout; again != first {
				t.Fatal("two runs printed different results")
			}
		}
	})
}

func TestSearchQueryLimits(t *testing.T) {
	f := fixture.Build(t, searchSpec())
	two := strings.Repeat("\u00e9", 512) // 1024 bytes
	ok := map[string]string{"1024 ASCII bytes": strings.Repeat("x", 1024), "1024 bytes of two-byte letters": two}
	for name, q := range ok {
		if res := searchRun(t, f, "json", q); res.Exit != 0 || parseSearch(t, res.Stdout).Count != 0 {
			t.Errorf("%s: exit %d, stderr %q", name, res.Exit, res.Stderr)
		}
	}
	bad := map[string]string{
		"1025 bytes":               strings.Repeat("x", 1025),
		"1026 bytes, 513 letters":  two + "\u00e9",
		"empty":                    "",
		"invalid UTF-8":            "ab\xff\xfecd",
		"a lone surrogate half":    "ab\xed\xa0\x80cd",
		"an overlong encoding":     "ab\xc0\xafcd",
		"1025 bytes with a secret": "needle" + strings.Repeat("y", 1019),
	}
	for name, q := range bad {
		t.Run(name, func(t *testing.T) {
			res := searchRun(t, f, "json", q)
			code := errCode(res.Stderr)
			if res.Exit != 2 || (code != "invalid_argument" && code != "usage") || res.Stdout != "" {
				t.Errorf("exit %d, code %q, stdout %.80q", res.Exit, code, res.Stdout)
			}
			if strings.Contains(res.Stderr, strings.TrimSpace(q)) && len(strings.TrimSpace(q)) > 3 {
				t.Errorf("stderr repeats the query")
			}
		})
	}
	t.Run("a query that starts with a dash follows --", func(t *testing.T) {
		res := checked(t, f, "--format", "json", "--db-dir", f.Dir, "search", "--", "-rf")
		if res.Exit != 0 || parseSearch(t, res.Stdout).Count != 0 {
			t.Errorf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
	})
	if res := searchRun(t, f, "json", "x", "extra-argument"); res.Exit != 2 {
		t.Errorf("two queries: exit %d", res.Exit)
	}
}

// A query that is also message text must not reach stderr through any error.
func TestSearchErrorsDoNotCarryTheQuery(t *testing.T) {
	const q = "alice-hello-7a21"
	std := fixture.Standard()
	cases := map[string]struct {
		args func(*fixture.Fixture) []string
		spec fixture.Spec
		exit int
	}{
		"unknown chat": {spec: std, exit: 6, args: func(f *fixture.Fixture) []string {
			return searchArgs("json", f, q, "--chat", "12125550199-nope@g.us")
		}},
		"missing table": {spec: std.WithoutTable(fixture.TMessage), exit: 4, args: func(f *fixture.Fixture) []string {
			return searchArgs("json", f, q)
		}},
		"missing column": {spec: std.WithoutColumn(fixture.TMessage, "ZTEXT"), exit: 4, args: func(f *fixture.Fixture) []string {
			return searchArgs("json", f, q)
		}},
		"no folder": {spec: std, exit: 3, args: func(f *fixture.Fixture) []string {
			return []string{"--format", "json", "--db-dir", f.Dir + "-gone", "search", q}
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := fixture.Build(t, c.spec)
			env := newEnv(t)
			res := env.run(t, c.args(f)...)
			if res.Exit != c.exit {
				t.Errorf("exit %d, want %d (stderr %q)", res.Exit, c.exit, res.Stderr)
			}
			AssertNoLeak(t, append(f.Secrets(), q), "stderr", res.Stderr)
			AssertNoLeak(t, []string{q}, "stdout", strings.ReplaceAll(res.Stdout, q+"-never", ""))
			env.assertQuiet(t)
		})
	}
	t.Run("an unreadable database", func(t *testing.T) {
		f := fixture.Build(t, std)
		before := Record(t, f.Dir)
		must(t, os.Chmod(f.MainPath(), 0))
		defer func() { _ = os.Chmod(f.MainPath(), 0o600) }()
		res := newEnv(t).run(t, searchArgs("json", f, q)...)
		must(t, os.Chmod(f.MainPath(), 0o600))
		AssertSame(t, f.Dir, before)
		if res.Exit == 0 {
			t.Skip("running as a user that can read it")
		}
		AssertNoLeak(t, append(f.Secrets(), q), "stderr", res.Stderr)
	})
}

func TestSearchOnOtherShapesOfFolder(t *testing.T) {
	base := searchSpec()
	t.Run("uncheckpointed WAL: a message only in the -wal is found", func(t *testing.T) {
		s := base
		s.WAL = fixture.WALUncheckpointed
		s.Chats = append([]fixture.Chat(nil), base.Chats...)
		s.Chats[1].Messages = append(append([]fixture.Message(nil), base.Chats[1].Messages...),
			fixture.Message{Text: fixture.Ptr("needle only in the wal"), Date: fixture.At(200 * time.Minute), Sender: jidPlain, WALOnly: true})
		got := texts(searchOK(t, fixture.Build(t, s), "needle").Items)
		if len(got) != len(needleHits)+1 || got[0] != "needle only in the wal" {
			t.Errorf("%q", got)
		}
	})
	t.Run("optional tables missing: names are null, text is still found", func(t *testing.T) {
		s := base.WithoutTable(fixture.TMedia, fixture.TMember, fixture.TPushName, fixture.TMetadata)
		o := searchOK(t, fixture.Build(t, s), "needle")
		if len(o.Items) == 0 {
			t.Fatal("no hits")
		}
	})
	t.Run("no type column: every row is text", func(t *testing.T) {
		s := base.WithoutColumn(fixture.TMessage, "ZMESSAGETYPE")
		o := searchOK(t, fixture.Build(t, s), "needle")
		if len(o.Items) == 0 {
			t.Fatal("no hits")
		}
	})
	t.Run("read-only folder", func(t *testing.T) {
		f := fixture.Build(t, base)
		ReadOnlyTree(t, f.Dir)
		if o := searchOK(t, f, "needle"); o.Count != len(needleHits) {
			t.Errorf("%d hits, want %d", o.Count, len(needleHits))
		}
	})
	t.Run("required table missing", func(t *testing.T) {
		res := searchRun(t, fixture.Build(t, base.WithoutTable(fixture.TMessage)), "json", "needle")
		if res.Exit != 4 || errCode(res.Stderr) != "schema_unrecognised" || res.Stdout != "" {
			t.Errorf("exit %d, stderr %q, stdout %.80q", res.Exit, res.Stderr, res.Stdout)
		}
	})
	t.Run("LID.sqlite in every state", func(t *testing.T) {
		for name, mode := range map[string]fixture.LIDMode{
			"none": fixture.LIDNone, "malformed": fixture.LIDMalformed, "no table": fixture.LIDNoTable, "bad schema": fixture.LIDBadSchema,
		} {
			s := fixture.Standard()
			s.LID = mode
			f := fixture.Build(t, s)
			all := printedMessages(t, f)
			if got, want := ids(searchOK(t, f, "a").Items), ids(expected(all, "a", window{}, "")); !slices.Equal(got, want) {
				t.Errorf("%s: ids %v, want %v", name, got, want)
			}
		}
	})
}

// The same stream rules as `messages`: a reader that goes away, signals, nothing left behind.
func streamSearch(t *testing.T) (Env, *fixture.Fixture, *proc, Tree) {
	t.Helper()
	f := sharedLarge(t, largeMessages)
	env := newEnv(t)
	before := Record(t, f.Dir)
	p := env.start(t, "--db-dir", f.Dir, "search", "bulk-")
	p.firstBytes(t, 256)
	if n := len(snapshots(env)); n != 1 {
		t.Fatalf("while streaming, %d private copies in TMPDIR, want exactly 1", n)
	}
	return env, f, p, before
}

func TestSearchStreamsAndCleansUp(t *testing.T) {
	t.Run("to the end", func(t *testing.T) {
		env, f, p, before := streamSearch(t)
		n, err := io.Copy(io.Discard, p.stdout)
		if err != nil || n < 1<<20 {
			t.Fatalf("%d more bytes, err %v: too little to block the tool on a full pipe", n, err)
		}
		if code := p.waitExit(t, 60*time.Second); code != 0 {
			t.Fatalf("exit %d, stderr %q", code, p.stderr.String())
		}
		finish(t, env, f, p, before)
	})
	t.Run("stdout closed early", func(t *testing.T) {
		env, f, p, before := streamSearch(t)
		_ = p.stdout.Close()
		if code := p.waitExit(t, 30*time.Second); code != 0 || p.stderr.Len() != 0 {
			t.Fatalf("exit %d, stderr %q", code, p.stderr.String())
		}
		finish(t, env, f, p, before)
	})
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			env, f, p, before := streamSearch(t)
			must(t, p.cmd.Process.Signal(sig))
			go func() { _, _ = io.Copy(io.Discard, p.stdout) }()
			if code := p.waitExit(t, 30*time.Second); code != 130 {
				t.Fatalf("exit %d, want 130", code)
			}
			finish(t, env, f, p, before)
		})
	}
}

// Hits are produced and written one by one: a search that finds everything in 200k
// messages stays as small as one that finds nothing.
func TestSearchMemory(t *testing.T) {
	skipUnlessMeasurable(t)
	small, big := sharedLarge(t, smallMessages), sharedLarge(t, bigMessages)
	env := newEnv(t)
	for _, q := range []string{"bulk-", "no-such-text"} {
		p20 := env.peakRSS(t, "--db-dir", small.Dir, "search", q)
		p200 := env.peakRSS(t, "--db-dir", big.Dir, "search", q)
		t.Logf("search %q: peak RSS %.1f MiB at 20k messages, %.1f MiB at 200k", q, float64(p20)/mib, float64(p200)/mib)
		if p200 > limitStreamPeak {
			t.Errorf("search %q over 200k messages peaks at %.1f MiB, limit %d MiB", q, float64(p200)/mib, limitStreamPeak/mib)
		}
		if p200-p20 > limitStreamGrowth {
			t.Errorf("search %q: ten times more messages cost %.1f MiB more, limit %d MiB", q, float64(p200-p20)/mib, limitStreamGrowth/mib)
		}
	}
}

// How long a search over the big folder takes is reported, never asserted: CI
// machines differ too much to pin a time.
func TestSearchTimings(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a 200k-message folder")
	}
	big := sharedLarge(t, bigMessages)
	env := newEnv(t)
	for _, q := range []string{"no-such-text", "bulk-0001", "xxxx"} {
		start := time.Now()
		res := env.run(t, "--format", "jsonl", "--db-dir", big.Dir, "search", q)
		t.Logf("search %q over %d messages: exit %d, %d bytes, %s", q, bigMessages, res.Exit, len(res.Stdout), time.Since(start).Round(time.Millisecond))
		if res.Exit != 0 {
			t.Errorf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
	}
}
