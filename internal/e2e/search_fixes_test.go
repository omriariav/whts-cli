package e2e

// End-to-end tests for four rules that main did not keep, written from the rules and
// not from any fix:
//
//  1. Text, or an image caption, with a NUL byte before the query is found by search,
//     counts for --max and truncated, and equals the messages record.
//  2. BLOB-typed text is found the same way. Bytes that are not valid UTF-8 never
//     match anything, so searching for U+FFFD does not find them; the valid text
//     around them is still found, and a query that spans a bad byte does not match.
//  3. A stored date outside the printable years prints time null and behaves as null:
//     last in chats and search, first in messages, never in --since, --until or --days.
//  4. A group sender known only by an @lid id gets the saved name of the direct chat
//     with the mapped phone when that chat is @c.us, as for @s.whatsapp.net. If both
//     chats exist with different names, the name is null.
//
// Every folder here is built by the fixture package from invented data.

import (
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

// listOut runs a command that prints message records and returns the envelope.
func listOut(t *testing.T, f *fixture.Fixture, command string, args ...string) searchOut {
	t.Helper()
	all := append([]string{"--format", "json", "--db-dir", f.Dir, command}, args...)
	res := checked(t, f, all...)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("%s %v: exit %d, stderr %q", command, args, res.Exit, res.Stderr)
	}
	var o searchOut
	if err := json.Unmarshal([]byte(res.Stdout), &o); err != nil {
		t.Fatalf("%s %v: stdout is not one JSON object: %v\n%.300s", command, args, err, res.Stdout)
	}
	if o.SchemaVersion != 1 || o.Command != command || !o.Complete || o.Error != nil || o.Count != len(o.Items) {
		t.Fatalf("%s %v: envelope = %+v", command, args, o)
	}
	return o
}

// timesOf lists each record's time, with "null" for a null.
func timesOf(items []rec) []string {
	out := make([]string, len(items))
	for i, r := range items {
		out[i] = "null"
		if s, ok := r["time"].(string); ok {
			out[i] = s
		}
	}
	return out
}

func at(minutes int) string {
	return fixture.At(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
}

// ---- rules 1 and 2: NUL bytes and BLOB text ---------------------------------

const jidOddText = "12125550170@s.whatsapp.net"

// oddTextSpec holds the stored shapes of text one per row. Minutes after the fixture
// epoch give the order; the rows that must not be found are scattered between the hits.
func oddTextSpec() fixture.Spec {
	mins := func(n int) *time.Time { return fixture.At(time.Duration(n) * time.Minute) }
	photo := func(name string) *fixture.Media {
		return &fixture.Media{Path: fixture.Ptr("Media/odd/" + name), Size: 10, File: fixture.FileMissing}
	}
	m := func(n int, text string) fixture.Message {
		return fixture.Message{Text: fixture.Ptr(text), Date: mins(n), Sender: jidOddText}
	}
	b := func(n int, blob string) fixture.Message {
		return fixture.Message{Blob: []byte(blob), Date: mins(n), Sender: jidOddText}
	}
	rows := []fixture.Message{
		m(0, "plain needle one"),
		m(1, "ab\x00needle after a NUL"),
		m(2, "\x00needle first byte"),
		m(3, "needle then\x00 a NUL"),
		m(4, "nee\x00dle split by a NUL"),
		m(5, "one\x00two\x00three needle"),
		{Text: fixture.Ptr("cap\x00needle caption"), Date: mins(6), Type: fixture.TypeImage, Sender: jidOddText, Media: photo("a.jpg")},
		b(7, "blob needle"),
		b(8, "blob\x00needle"),
		b(9, "BLOB NEEDLE upper"),
		{Blob: []byte("caption\x00needle in a blob"), Date: mins(10), Type: fixture.TypeImage, Sender: jidOddText, Media: photo("b.jpg")},
		// Bytes that are not UTF-8: stored as text, and as a BLOB. The readable text
		// around them is found; the bytes themselves match nothing.
		m(11, "bad needle \xff text"),
		b(12, "bad blob needle \xff\xfe"),
		// A real U+FFFD is valid text.
		m(13, "real \ufffd char needle"),
		// Rows that print no text.
		{Text: fixture.Ptr("sys\x00needle"), Date: mins(15), Type: fixture.TypeSystem, Sender: jidOddText},
		{Blob: []byte("gone\x00needle"), Date: mins(16), Type: fixture.TypeDeleted, Sender: jidOddText},
		{Text: fixture.Ptr("undated\x00needle"), Sender: jidOddText},
	}
	return fixture.Spec{Chats: []fixture.Chat{
		{JID: jidOddText, Name: "Odd Text", Type: fixture.SessionDirect, Messages: rows},
		{JID: "12125550171@s.whatsapp.net", Name: "Calm Text", Type: fixture.SessionDirect, Messages: []fixture.Message{
			{Text: fixture.Ptr("calm needle elsewhere"), Date: mins(12), Sender: "12125550171@s.whatsapp.net"},
		}},
	}}
}

// What "needle" finds, newest first.
var oddNeedleHits = []string{
	"real \ufffd char needle",
	"bad blob needle \ufffd\ufffd", // messages prints each bad byte as U+FFFD
	"bad needle \ufffd text",
	"caption\x00needle in a blob",
	"BLOB NEEDLE upper",
	"blob\x00needle",
	"blob needle",
	"cap\x00needle caption",
	"one\x00two\x00three needle",
	"needle then\x00 a NUL",
	"\x00needle first byte",
	"ab\x00needle after a NUL",
	"plain needle one",
	"undated\x00needle",
}

// The calm row is at minute 12 like the invalid BLOB, and has the higher id, so it is first of the two.
func withCalm(hits []string) []string {
	out := slices.Clone(hits)
	return slices.Insert(out, 1, "calm needle elsewhere")
}

func TestSearchFindsNULAndBlobText(t *testing.T) {
	f := fixture.Build(t, oddTextSpec())
	// The odd chat only: --chat leaves the calm row out.
	cases := []struct {
		name, query string
		want        []string
	}{
		{"a NUL before the query", "needle", withCalm(oddNeedleHits)},
		{"in upper case", "NEEDLE", withCalm(oddNeedleHits)},
		{"the text after a NUL", "after a nul", []string{"ab\x00needle after a NUL"}},
		{"after a NUL at the very start", "needle first", []string{"\x00needle first byte"}},
		{"between two NULs", "two", []string{"one\x00two\x00three needle"}},
		{"after two NULs", "three needle", []string{"one\x00two\x00three needle"}},
		{"the part after a NUL that split a word", "dle split", []string{"nee\x00dle split by a NUL"}},
		{"a query does not skip a NUL", "needle split", nil},
		{"a NUL after the query", "needle then", []string{"needle then\x00 a NUL"}},
		{"a caption with a NUL", "needle caption", []string{"cap\x00needle caption"}},
		{"a BLOB", "blob needle", []string{"bad blob needle \ufffd\ufffd", "BLOB NEEDLE upper", "blob needle"}},
		{"a BLOB caption", "needle in a blob", []string{"caption\x00needle in a blob"}},
		{"upper case in a BLOB", "blob needle upper", []string{"BLOB NEEDLE upper"}},
		{"text around a bad byte is found, stored as text", "bad needle", []string{"bad needle \ufffd text"}},
		{"the part after it", "text", []string{"bad needle \ufffd text"}},
		{"stored as a BLOB", "bad blob", []string{"bad blob needle \ufffd\ufffd"}},
		{"a query that spans the bad byte matches nothing", "needle \ufffd text", nil},
		{"nor in a BLOB", "blob needle \ufffd", nil},
		{"nor with both bytes", "needle \ufffd\ufffd", nil},
		{"U+FFFD finds only a real one", "\ufffd", []string{"real \ufffd char needle"}},
		{"a real U+FFFD with its neighbours", "real \ufffd char", []string{"real \ufffd char needle"}},
		{"system rows print no text", "sys", nil},
		{"nor deleted ones", "gone", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := listOut(t, f, "search", c.query)
			if got := texts(o.Items); !slices.Equal(got, c.want) {
				t.Errorf("search %q:\n got %q\nwant %q", c.query, got, c.want)
			}
			if o.Truncated {
				t.Error("truncated without --max")
			}
		})
	}
	t.Run("one chat", func(t *testing.T) {
		o := listOut(t, f, "search", "needle", "--chat", jidOddText)
		if got := texts(o.Items); !slices.Equal(got, oddNeedleHits) {
			t.Errorf("got %q\nwant %q", got, oddNeedleHits)
		}
	})
	t.Run("a range", func(t *testing.T) {
		o := listOut(t, f, "search", "needle", "--since", at(5), "--until", at(10))
		want := []string{"BLOB NEEDLE upper", "blob\x00needle", "blob needle", "cap\x00needle caption", "one\x00two\x00three needle"}
		if got := texts(o.Items); !slices.Equal(got, want) {
			t.Errorf("got %q\nwant %q", got, want)
		}
	})
}

// The hits that hold a NUL or come from a BLOB are counted: --max cuts after them
// and truncated says whether more exist.
func TestSearchCountsNULAndBlobHits(t *testing.T) {
	f := fixture.Build(t, oddTextSpec())
	want := oddNeedleHits
	for n := 1; n <= len(want)+1; n++ {
		o := listOut(t, f, "search", "needle", "--chat", jidOddText, "--max", strconv.Itoa(n))
		wantN := min(n, len(want))
		if got := texts(o.Items); !slices.Equal(got, want[:wantN]) {
			t.Errorf("--max %d:\n got %q\nwant %q", n, got, want[:wantN])
		}
		if wantTruncated := n < len(want); o.Truncated != wantTruncated {
			t.Errorf("--max %d: truncated %v, want %v", n, o.Truncated, wantTruncated)
		}
	}
	// Across both chats the calm hit is among them.
	all := withCalm(want)
	o := listOut(t, f, "search", "needle", "--max", "3")
	if got := texts(o.Items); !slices.Equal(got, all[:3]) || !o.Truncated {
		t.Errorf("--max 3: %q, truncated %v", got, o.Truncated)
	}
	o = listOut(t, f, "search", "needle", "--max", strconv.Itoa(len(all)))
	if o.Count != len(all) || o.Truncated {
		t.Errorf("--max %d: count %d, truncated %v: the limit equals the hits, nothing is cut", len(all), o.Count, o.Truncated)
	}
}

// Whatever search prints for a hit, messages prints for the same message.
func TestSearchHitsEqualMessageRecordsForNULAndBlobText(t *testing.T) {
	f := fixture.Build(t, oddTextSpec())
	msgs := map[string]rec{}
	for _, m := range listOut(t, f, "messages", jidOddText).Items {
		msgs[field(m, "id")] = m
	}
	o := listOut(t, f, "search", "needle", "--chat", jidOddText)
	if len(o.Items) != len(oddNeedleHits) {
		t.Fatalf("%d hits, want %d", len(o.Items), len(oddNeedleHits))
	}
	for i, hit := range o.Items {
		m, ok := msgs[field(hit, "id")]
		if !ok {
			t.Errorf("hit %d (%q) is not a message of the chat", i, field(hit, "text"))
			continue
		}
		if name, has := hit["chat_name"]; !has || name != "Odd Text" {
			t.Errorf("hit %d: chat_name = %v", i, name)
		}
		stripped := rec{}
		for k, v := range hit {
			if k != "chat_name" {
				stripped[k] = v
			}
		}
		if !reflect.DeepEqual(stripped, m) {
			t.Errorf("hit %d differs from its messages record:\n search   %v\n messages %v", i, stripped, m)
		}
		if got := field(m, "text"); got != oddNeedleHits[i] {
			t.Errorf("hit %d: text %q, want %q", i, got, oddNeedleHits[i])
		}
	}
}

// JSON keeps the NUL; the other formats print one record per hit and stay safe on a terminal.
func TestSearchNULTextInOtherFormats(t *testing.T) {
	f := fixture.Build(t, oddTextSpec())
	res := searchRun(t, f, "json", "needle", "--chat", jidOddText)
	if res.Exit != 0 || !strings.Contains(res.Stdout, `\u0000`) {
		t.Errorf("json: exit %d, the NUL is not in the output as \\u0000", res.Exit)
	}
	res = searchRun(t, f, "jsonl", "needle", "--chat", jidOddText)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("jsonl: exit %d, stderr %q", res.Exit, res.Stderr)
	}
	if lines := strings.Count(strings.TrimRight(res.Stdout, "\n"), "\n") + 1; lines != len(oddNeedleHits) {
		t.Errorf("jsonl: %d lines, want %d", lines, len(oddNeedleHits))
	}
	res = searchRun(t, f, "text", "needle", "--chat", jidOddText)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("text: exit %d, stderr %q", res.Exit, res.Stderr)
	}
	if strings.ContainsRune(res.Stdout, 0) {
		t.Error("text: a raw NUL byte reached the terminal")
	}
	assertTerminalSafeBody(t, res.Stdout)
	if !strings.Contains(res.Stdout, `\x00`) {
		t.Error("text: the NUL is not shown as an escape")
	}
	if !strings.Contains(res.Stdout, "after a NUL") || !strings.Contains(res.Stdout, "blob needle") {
		t.Error("text: the hits are not there")
	}
}

// ---- rule 3: dates outside the printable years -------------------------------

const (
	jidFarDates = "12125550172@s.whatsapp.net" // every kind of date
	jidFarMixed = "12125550173@s.whatsapp.net" // a far date and a dated message
	jidNewest   = "12125550174@s.whatsapp.net" // one ordinary, newest message
	jidOnlyFar  = "12125550175@s.whatsapp.net" // nothing but far dates
	jidNoDate   = "12125550176@s.whatsapp.net" // a NULL date
)

// Stored values in Core Data seconds. Written with exponents so that no long run of
// digits sits in the source.
var (
	farFuture  = fixture.Ptr(3e11)               // about the year 11500
	farPast    = fixture.Ptr(-3e11)              // about the year -8500
	yearTenK   = fixture.Ptr(2.524239936e11)     // 10000-01-01T00:00:00Z, the first unprintable second
	yearBefore = fixture.Ptr(-6.31455264e10 - 1) // 0000-01-01T00:00:00Z less a second
	hugeInt    = fixture.Ptr(9e18)
	posInf     = fixture.Ptr(math.Inf(1))
	negInf     = fixture.Ptr(math.Inf(-1))
)

func farDatesSpec() fixture.Spec {
	mins := func(n int) *time.Time { return fixture.At(time.Duration(n) * time.Minute) }
	msg := func(label string, sender string) fixture.Message {
		return fixture.Message{Text: fixture.Ptr("marker " + label), Sender: sender}
	}
	with := func(m fixture.Message, d *time.Time, raw *float64) fixture.Message {
		m.Date, m.RawDate = d, raw
		return m
	}
	far := []fixture.Message{
		with(msg("far-future", jidFarDates), nil, farFuture),
		with(msg("dated-early", jidFarDates), mins(0), nil),
		with(msg("far-past", jidFarDates), nil, farPast),
		with(msg("null-date", jidFarDates), nil, nil),
		with(msg("dated-late", jidFarDates), mins(10), nil),
		with(msg("year-10000", jidFarDates), nil, yearTenK),
		with(msg("infinite", jidFarDates), nil, posInf),
		with(msg("huge-integer", jidFarDates), nil, hugeInt),
		with(msg("dated-mid", jidFarDates), mins(5), nil),
		with(msg("year-before-0", jidFarDates), nil, yearBefore),
		with(msg("negative-infinite", jidFarDates), nil, negInf),
	}
	return fixture.Spec{Chats: []fixture.Chat{
		{JID: jidFarDates, Name: "Far Dates", Type: fixture.SessionDirect, Messages: far},
		{JID: jidFarMixed, Name: "Far And Dated", Type: fixture.SessionDirect, Messages: []fixture.Message{
			with(msg("mixed-far", jidFarMixed), nil, farFuture),
			with(msg("mixed-dated", jidFarMixed), mins(20), nil),
		}},
		{JID: jidNewest, Name: "Newest Chat", Type: fixture.SessionDirect, Messages: []fixture.Message{
			with(msg("newest", jidNewest), mins(30), nil),
		}},
		{JID: jidOnlyFar, Name: "Only Far", Type: fixture.SessionDirect, Messages: []fixture.Message{
			with(msg("only-far-one", jidOnlyFar), nil, farFuture),
			with(msg("only-far-two", jidOnlyFar), nil, farPast),
		}},
		{JID: jidNoDate, Name: "No Date", Type: fixture.SessionDirect, Messages: []fixture.Message{
			with(msg("no-date", jidNoDate), nil, nil),
		}},
	}}
}

// The message ids follow the order of the spec: chat by chat, row by row. The names
// below say which row each label is, so that the expected orders read as words.
var (
	// In the Far Dates chat, in stored order, oldest first as `messages` prints it:
	// every row that holds no usable date comes first, by id; then the dated ones.
	farMessagesOrder = []string{
		"marker far-future", "marker far-past", "marker null-date", "marker year-10000", "marker infinite",
		"marker huge-integer", "marker year-before-0", "marker negative-infinite",
		"marker dated-early", "marker dated-mid", "marker dated-late",
	}
	// Newest first as `search` prints it, over every chat: dated rows, then the rest by id descending.
	farSearchOrder = []string{
		"marker newest", "marker mixed-dated", "marker dated-late", "marker dated-mid", "marker dated-early",
		"marker no-date", "marker only-far-two", "marker only-far-one", "marker mixed-far",
		"marker negative-infinite", "marker year-before-0", "marker huge-integer", "marker infinite",
		"marker year-10000", "marker null-date", "marker far-past", "marker far-future",
	}
)

func TestFarDatesPrintNull(t *testing.T) {
	f := fixture.Build(t, farDatesSpec())
	for _, command := range []string{"messages", "search"} {
		args := []string{jidFarDates}
		if command == "search" {
			args = []string{"marker", "--chat", jidFarDates}
		}
		o := listOut(t, f, command, args...)
		dated := map[string]string{"marker dated-early": at(0), "marker dated-mid": at(5), "marker dated-late": at(10)}
		if o.Count != len(farMessagesOrder) {
			t.Fatalf("%s: %d records, want %d", command, o.Count, len(farMessagesOrder))
		}
		for _, r := range o.Items {
			want, isDated := dated[field(r, "text")]
			switch got, has := r["time"]; {
			case !has:
				t.Errorf("%s %q: time is not listed", command, field(r, "text"))
			case isDated && got != want:
				t.Errorf("%s %q: time %v, want %s", command, field(r, "text"), got, want)
			case !isDated && got != nil:
				t.Errorf("%s %q: time %v, want null", command, field(r, "text"), got)
			}
		}
	}
}

func TestFarDatesSortAsNull(t *testing.T) {
	f := fixture.Build(t, farDatesSpec())
	t.Run("first in messages", func(t *testing.T) {
		o := listOut(t, f, "messages", jidFarDates)
		if got := texts(o.Items); !slices.Equal(got, farMessagesOrder) {
			t.Errorf("got  %q\nwant %q", got, farMessagesOrder)
		}
	})
	t.Run("--max keeps the newest dated ones", func(t *testing.T) {
		o := listOut(t, f, "messages", jidFarDates, "--max", "2")
		if got, want := texts(o.Items), []string{"marker dated-mid", "marker dated-late"}; !slices.Equal(got, want) || !o.Truncated {
			t.Errorf("got %q, truncated %v; want %q", got, o.Truncated, want)
		}
	})
	t.Run("last in search", func(t *testing.T) {
		o := listOut(t, f, "search", "marker")
		if got := texts(o.Items); !slices.Equal(got, farSearchOrder) {
			t.Errorf("got  %q\nwant %q", got, farSearchOrder)
		}
	})
	t.Run("--max in search keeps the dated ones", func(t *testing.T) {
		o := listOut(t, f, "search", "marker", "--max", "5")
		if got := texts(o.Items); !slices.Equal(got, farSearchOrder[:5]) || !o.Truncated {
			t.Errorf("got %q, truncated %v", got, o.Truncated)
		}
	})
	t.Run("last in chats", func(t *testing.T) {
		l := fullChatList(t, f)
		var names []string
		for _, c := range l.Items {
			names = append(names, ptrStr(c.Name))
		}
		if len(names) != 5 || !slices.Equal(names[:3], []string{"Newest Chat", "Far And Dated", "Far Dates"}) {
			t.Fatalf("chats in order: %q; a far date must not put its chat first", names)
		}
		if !slices.Equal([]string{names[3], names[4]}, []string{"No Date", "Only Far"}) &&
			!slices.Equal([]string{names[3], names[4]}, []string{"Only Far", "No Date"}) {
			t.Fatalf("the last two chats are %q, want the two without a usable date", names[3:])
		}
		want := map[string]*string{
			"Newest Chat": fixture.Ptr(at(30)), "Far And Dated": fixture.Ptr(at(20)), "Far Dates": fixture.Ptr(at(10)),
			"No Date": nil, "Only Far": nil,
		}
		count := map[string]int64{"Newest Chat": 1, "Far And Dated": 2, "Far Dates": 11, "No Date": 1, "Only Far": 2}
		for _, c := range l.Items {
			name := ptrStr(c.Name)
			if ptrStr(c.LastMessageAt) != ptrStr(want[name]) || (c.LastMessageAt == nil) != (want[name] == nil) {
				t.Errorf("%s: last_message_at %v, want %v", name, ptrStr(c.LastMessageAt), ptrStr(want[name]))
			}
			if c.MessageCount != count[name] {
				t.Errorf("%s: message_count %d, want %d: a far date is still a message", name, c.MessageCount, count[name])
			}
		}
	})
}

func TestFarDatesNeverMatchARange(t *testing.T) {
	f := fixture.Build(t, farDatesSpec())
	dated := []string{"marker dated-early", "marker dated-mid", "marker dated-late"}
	newestFirst := []string{"marker dated-late", "marker dated-mid", "marker dated-early"}
	ranges := []struct {
		name string
		args []string
		// messages and search, within the Far Dates chat
		messages, search []string
	}{
		{"since a past date", []string{"--since", "1990-01-01T00:00:00Z"}, dated, newestFirst},
		{"until a future date", []string{"--until", "2100-01-01T00:00:00Z"}, dated, newestFirst},
		{"both", []string{"--since", "1990-01-01T00:00:00Z", "--until", "2100-01-01T00:00:00Z"}, dated, newestFirst},
		{"since the far past", []string{"--since", "0001-01-01T00:00:00Z"}, dated, newestFirst},
		{"until the far future", []string{"--until", "9999-12-31T23:59:59Z"}, dated, newestFirst},
		{"the last day", []string{"--days", "1"}, nil, nil},
		{"a very long time", []string{"--days", "100000"}, dated, newestFirst},
	}
	for _, r := range ranges {
		t.Run(r.name, func(t *testing.T) {
			o := listOut(t, f, "messages", append([]string{jidFarDates}, r.args...)...)
			if got := texts(o.Items); !slices.Equal(got, r.messages) {
				t.Errorf("messages: got %q, want %q", got, r.messages)
			}
			o = listOut(t, f, "search", append([]string{"marker", "--chat", jidFarDates}, r.args...)...)
			if got := texts(o.Items); !slices.Equal(got, r.search) {
				t.Errorf("search: got %q, want %q", got, r.search)
			}
			// Across all chats the far dates stay out too.
			o = listOut(t, f, "search", append([]string{"marker"}, r.args...)...)
			for _, text := range texts(o.Items) {
				for _, bad := range []string{"far-", "year-", "infinite", "huge", "null-date", "no-date", "only-far", "mixed-far"} {
					if strings.Contains(text, bad) {
						t.Errorf("search %v found %q", r.args, text)
						break
					}
				}
			}
		})
	}
}

var strangeYear = regexp.MustCompile(`\d{5,}-\d\d-\d\d|-\d+-\d\d-\d\d`)

func TestFarDatesInOtherFormats(t *testing.T) {
	f := fixture.Build(t, farDatesSpec())
	for _, args := range [][]string{{"messages", jidFarDates}, {"search", "marker"}, {"chats"}} {
		for _, format := range []string{"json", "jsonl", "text"} {
			all := append([]string{"--format", format, "--db-dir", f.Dir}, args...)
			res := checked(t, f, all...)
			if res.Exit != 0 || res.Stderr != "" || res.Stdout == "" {
				t.Errorf("%v %s: exit %d, stderr %q, stdout %d bytes", args, format, res.Exit, res.Stderr, len(res.Stdout))
				continue
			}
			if m := strangeYear.FindString(res.Stdout); m != "" {
				t.Errorf("%v %s prints a date with a year outside 0000-9999: %q", args, format, m)
			}
		}
	}
}

// The edge of what can be printed: the last and the first second of the printable years.
func TestPrintableYearsKeepTheirTime(t *testing.T) {
	last, first := fixture.Ptr(2.52423993599e11), fixture.Ptr(-6.31455264e10)
	spec := fixture.Spec{Chats: []fixture.Chat{
		{JID: jidFarDates, Name: "Edge Years", Type: fixture.SessionDirect, Messages: []fixture.Message{
			{Text: fixture.Ptr("edge first"), RawDate: first, Sender: jidFarDates},
			{Text: fixture.Ptr("edge last"), RawDate: last, Sender: jidFarDates},
			{Text: fixture.Ptr("edge ordinary"), Date: fixture.At(0), Sender: jidFarDates},
		}},
	}}
	f := fixture.Build(t, spec)
	o := listOut(t, f, "messages", jidFarDates)
	want := []string{"0000-01-01T00:00:00Z", at(0), "9999-12-31T23:59:59Z"}
	if got := timesOf(o.Items); !slices.Equal(got, want) {
		t.Errorf("messages: times %v, want %v", got, want)
	}
	o = listOut(t, f, "search", "edge")
	if got, want := texts(o.Items), []string{"edge last", "edge ordinary", "edge first"}; !slices.Equal(got, want) {
		t.Errorf("search: %q, want %q", got, want)
	}
	l := fullChatList(t, f)
	if len(l.Items) != 1 || ptrStr(l.Items[0].LastMessageAt) != "9999-12-31T23:59:59Z" {
		t.Errorf("chats: %+v", l.Items)
	}
}

// ---- rule 4: a group sender known only by an @lid id --------------------------

const (
	jidSenderGroup = "120363000000000010@g.us"

	phoneCleo = "12125550180" // a saved chat under @c.us
	phoneDana = "12125550181" // two saved chats with different names
	phoneEli  = "12125550182" // a saved chat under @s.whatsapp.net
	phoneFay  = "12125550183" // a saved chat under @c.us that has no name
	phoneGil  = "12125550184" // saved chats under both, with the same name

	lidCleo = "100000000000066@lid"
	lidDana = "100000000000077@lid"
	lidEli  = "100000000000088@lid"
	lidFay  = "100000000000099@lid"
	lidGil  = "100000000000111@lid"
)

func lidSenderSpec() fixture.Spec {
	mins := func(n int) *time.Time { return fixture.At(time.Duration(n) * time.Minute) }
	direct := func(phone, domain, name string) fixture.Chat {
		jid := phone + "@" + domain
		return fixture.Chat{JID: jid, Name: name, Type: fixture.SessionDirect, Messages: []fixture.Message{
			{Text: fixture.Ptr("direct hello " + phone), Date: mins(0), Sender: jid},
		}}
	}
	var msgs []fixture.Message
	n := 1
	// For each @lid: one message that names it in a member row, one that carries it
	// only in the sender column.
	for _, lid := range []string{lidCleo, lidDana, lidEli, lidFay, lidGil} {
		msgs = append(msgs,
			fixture.Message{Text: fixture.Ptr("via member " + lid), Date: mins(n), Sender: jidSenderGroup, Member: lid},
			fixture.Message{Text: fixture.Ptr("via sender " + lid), Date: mins(n + 1), Sender: lid},
		)
		n += 2
	}
	return fixture.Spec{
		LID: fixture.LIDPresent,
		LIDRows: []fixture.LIDRow{
			{Phone: phoneCleo, Identifier: lidCleo}, {Phone: phoneDana, Identifier: lidDana},
			{Phone: phoneEli, Identifier: lidEli}, {Phone: phoneFay, Identifier: lidFay},
			{Phone: phoneGil, Identifier: lidGil},
		},
		Chats: []fixture.Chat{
			direct(phoneCleo, "c.us", "Cleo Example"),
			direct(phoneDana, "c.us", "Dana Cus Example"),
			direct(phoneDana, "s.whatsapp.net", "Dana Swa Example"),
			direct(phoneEli, "s.whatsapp.net", "Eli Example"),
			direct(phoneFay, "c.us", ""),
			direct(phoneGil, "c.us", "Gil Example"),
			direct(phoneGil, "s.whatsapp.net", "Gil Example"),
			{JID: jidSenderGroup, Name: "Sender Group", Type: fixture.SessionGroup,
				Members:  []fixture.Member{{JID: lidCleo}, {JID: lidDana}, {JID: lidEli}, {JID: lidFay}, {JID: lidGil}},
				Messages: msgs},
		},
	}
}

func senderOf(r rec) (id, phone, name any) {
	s, _ := r["sender"].(map[string]any)
	return s["id"], s["phone"], s["name"]
}

func TestLidSenderGetsTheNameOfTheDirectChat(t *testing.T) {
	f := fixture.Build(t, lidSenderSpec())
	cases := []struct {
		name, lid, phone string
		want             any // the sender's name; nil is null
	}{
		{"a saved chat under @c.us", lidCleo, phoneCleo, "Cleo Example"},
		{"two chats with different names", lidDana, phoneDana, nil},
		{"a saved chat under @s.whatsapp.net, as before", lidEli, phoneEli, "Eli Example"},
		{"a @c.us chat without a name", lidFay, phoneFay, nil},
		{"two chats with the same name", lidGil, phoneGil, "Gil Example"},
	}
	byText := func(items []rec) map[string]rec {
		m := map[string]rec{}
		for _, r := range items {
			m[field(r, "text")] = r
		}
		return m
	}
	inMessages := byText(listOut(t, f, "messages", jidSenderGroup).Items)
	inSearch := byText(listOut(t, f, "search", "via ").Items)
	for _, c := range cases {
		for _, how := range []string{"via member ", "via sender "} {
			t.Run(c.name+", "+strings.TrimSpace(how), func(t *testing.T) {
				for command, got := range map[string]map[string]rec{"messages": inMessages, "search": inSearch} {
					r, ok := got[how+c.lid]
					if !ok {
						t.Fatalf("%s: no record for %q", command, how+c.lid)
					}
					id, phone, name := senderOf(r)
					if id != c.lid || phone != c.phone || name != c.want {
						t.Errorf("%s: sender id %v phone %v name %v; want %s %s %v", command, id, phone, name, c.lid, c.phone, c.want)
					}
				}
			})
		}
	}
}
