package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
)

func search(t *testing.T, s *Store, query string, f SearchFilter, wantTruncated bool) []SearchResult {
	t.Helper()
	var list []SearchResult
	got, err := s.Search(t.Context(), query, f, func(r SearchResult) error { list = append(list, r); return nil })
	if err != nil || got != wantTruncated {
		t.Fatalf("%q: truncated=%v err=%v", query, got, err)
	}
	return list
}

func ids(rs []SearchResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

// The oracle: every chat read with Messages, filtered on the printed text
// with the documented rule. Search must return exactly those records (plus
// chat_name), newest first.
func TestSearchMatchesMessagesOracle(t *testing.T) {
	readFixture(t, fixture.Standard(), func(s *Store) {
		var all []SearchResult
		for _, c := range chats(t, s, ChatFilter{}, false) {
			for _, m := range messages(t, s, c.ID, MessageFilter{}, false) {
				all = append(all, searchResult(m, c.Name))
			}
		}
		for _, q := range []string{"e", "E", "EXAMPLE", "hello", "a", " ", "-", ".", "@", "%", "_", `\`, "0", "zz-no-such-text"} {
			var want []SearchResult
			for _, r := range all {
				if r.Text != nil && strings.Contains(asciiLower(*r.Text), asciiLower(q)) {
					want = append(want, r)
				}
			}
			got := search(t, s, q, SearchFilter{}, false)
			if len(got) != len(want) {
				t.Errorf("%q: %d hits, oracle %d", q, len(got), len(want))
				continue
			}
			byID := map[string]SearchResult{}
			for _, r := range want {
				byID[r.ID] = r
			}
			for i, r := range got {
				a, _ := json.Marshal(r)
				b, _ := json.Marshal(byID[r.ID])
				if string(a) != string(b) {
					t.Errorf("%q: hit %s differs from its messages record", q, r.ID)
				}
				if i > 0 && !displayOrder(got[i-1], r) {
					t.Errorf("%q: order broken at %d", q, i)
				}
			}
		}
	})
}

// displayOrder: newest first by the printed time, null times last.
func displayOrder(a, b SearchResult) bool {
	switch {
	case a.Time == nil:
		return b.Time == nil
	case b.Time == nil:
		return true
	default:
		return !b.Time.After(*a.Time)
	}
}

func TestSearchRules(t *testing.T) {
	at := func(s int) *time.Time { return fixture.At(time.Duration(s) * time.Second) }
	txt := fixture.Ptr[string]
	spec := fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Name: "Alice Example", Type: fixture.SessionDirect, Messages: []fixture.Message{
			{Text: txt("Train tickets booked"), Date: at(10), Sender: fixture.JIDAlice},        // 1
			{Text: txt("train TICKETS again"), Date: at(20), FromMe: true},                     // 2
			{Text: txt("50% off, a_b and c\\d"), Date: at(30), Sender: fixture.JIDAlice},       // 3
			{Text: txt("500 off, axb and cxd"), Date: at(40), Sender: fixture.JIDAlice},        // 4
			{Text: txt("שלום tickets"), Date: at(50), Sender: fixture.JIDAlice},                // 5
			{Text: txt("Café"), Date: at(60), Sender: fixture.JIDAlice},                        // 6 precomposed é
			{Text: txt("Cafe\u0301"), Date: at(70), Sender: fixture.JIDAlice},                  // 7 e + combining accent
			{Text: txt("ÉCOLE"), Date: at(80), Sender: fixture.JIDAlice},                       // 8
			{Text: txt("tickets residue"), Date: at(90), Type: fixture.TypeSystem},             // 9 system: text suppressed
			{Text: txt("tickets left over"), Date: at(100), Type: fixture.TypeDeleted},         // 10 deleted: suppressed
			{Text: txt("12125550101@s.whatsapp.net"), Date: at(110), Sender: fixture.JIDAlice}, // 11 JID residue
			{Text: txt("tickets of unknown type"), Date: at(120), Type: fixture.TypeUnknown},   // 12 printed: found
			{Text: nil, Date: at(130), Type: fixture.TypeImage, Sender: fixture.JIDAlice, // 13 caption: found
				Media: &fixture.Media{Path: txt("Media/a/p.jpg"), Title: "tickets on the photo", Size: 3, File: fixture.FileMissing}},
			{Text: nil, Date: at(140), Type: fixture.TypeDocument, Sender: fixture.JIDAlice, // 14 document title: not found
				Media: &fixture.Media{Path: txt("Media/a/d.pdf"), Title: "tickets.pdf", Size: 3, File: fixture.FileMissing}},
			{Text: txt("other words"), Date: at(150), Type: fixture.TypeImage, Sender: fixture.JIDAlice, // 15 title kept as title
				Media: &fixture.Media{Path: txt("Media/a/q.jpg"), Title: "tickets title", Size: 3, File: fixture.FileMissing}},
			{Text: txt("tickets undated"), Date: nil, Sender: fixture.JIDAlice},     // 16
			{Text: txt("tickets undated too"), Date: nil, Sender: fixture.JIDAlice}, // 17
		}},
		{JID: fixture.JIDGroup, Name: "Hikers", Type: fixture.SessionGroup,
			Members: []fixture.Member{{JID: fixture.JIDCarol, Name: "Carol Example"}},
			Messages: []fixture.Message{
				{Text: txt("group tickets"), Date: at(35), Member: fixture.JIDCarol, Sender: fixture.JIDGroup}, // 18
			}},
	}}
	readFixture(t, spec, func(s *Store) {
		for _, tc := range []struct {
			q    string
			want []string
		}{
			{"tickets", []string{"13", "12", "5", "18", "2", "1", "17", "16"}},
			{"TiCkEtS", []string{"13", "12", "5", "18", "2", "1", "17", "16"}},
			{"%", []string{"3"}},
			{"50%", []string{"3"}},
			{"_", []string{"3"}},
			{"a_b", []string{"3"}},
			{`\`, []string{"3"}},
			{`c\d`, []string{"3"}},
			{"שלום", []string{"5"}},
			{"café", []string{"6"}}, // precomposed only
			{"CAFÉ", nil},           // É is not A-Z: no case folding
			{"école", nil},          // case-sensitive outside ASCII
			{"ÉCOLE", []string{"8"}},
			{"e\u0301", []string{"7"}}, // no normalisation
			{"residue", nil},
			{"left over", nil},
			{"12125550101", nil},
			{"title", nil},
			{".pdf", nil},
		} {
			if got := ids(search(t, s, tc.q, SearchFilter{}, false)); !slices.Equal(got, tc.want) {
				t.Errorf("%q: got %v want %v", tc.q, got, tc.want)
			}
		}
		// chat_name, direct and group sender rules in one stream.
		rs := search(t, s, "tickets", SearchFilter{}, false)
		if !value(rs[0].ChatName, "Alice Example") || !value(rs[0].Sender.Name, "Alice Example") {
			t.Error("direct chat name or sender")
		}
		if rs[3].ChatID != fixture.JIDGroup || !value(rs[3].ChatName, "Hikers") || !value(rs[3].Sender.Name, "Carol Example") {
			t.Errorf("group hit: %+v", rs[3])
		}
		// Max counts hits only; suppressed candidates newer than a hit do not count.
		if got := ids(search(t, s, "tickets", SearchFilter{Max: 2}, true)); !slices.Equal(got, []string{"13", "12"}) {
			t.Errorf("max 2: %v", got)
		}
		if got := ids(search(t, s, "tickets", SearchFilter{Max: 8}, false)); len(got) != 8 {
			t.Errorf("max = hits must not be truncated: %v", got)
		}
		if got := ids(search(t, s, "group", SearchFilter{Max: 1}, false)); !slices.Equal(got, []string{"18"}) {
			t.Errorf("max 1 with one hit: %v", got)
		}
		// Chat and range filters; undated rows never match a range.
		if got := ids(search(t, s, "tickets", SearchFilter{Chat: fixture.JIDGroup}, false)); !slices.Equal(got, []string{"18"}) {
			t.Errorf("chat filter: %v", got)
		}
		if got := ids(search(t, s, "tickets", SearchFilter{Since: at(20), Until: at(50)}, false)); !slices.Equal(got, []string{"18", "2"}) {
			t.Errorf("range: %v", got)
		}
		for sel, want := range map[string]error{"12125550199@s.whatsapp.net": ErrNotFound, "pk:999": ErrNotFound} {
			if _, err := s.Search(t.Context(), "tickets", SearchFilter{Chat: sel}, func(SearchResult) error { return nil }); !errors.Is(err, want) {
				t.Errorf("%s: %v", sel, err)
			}
		}
	})
}

func TestSearchEachOptionalOmission(t *testing.T) {
	for _, table := range chatSchema {
		names := table.optional
		if len(table.required) == 0 {
			names = append([]string{""}, names...)
		}
		for _, col := range names {
			spec := fixture.Standard().WithoutColumn(table.name, col)
			if col == "" {
				spec = fixture.Standard().WithoutTable(table.name)
			}
			t.Run(table.name+"."+col, func(t *testing.T) {
				readFixture(t, spec, func(s *Store) {
					hits := search(t, s, "e", SearchFilter{}, false)
					n := 0
					for _, c := range chats(t, s, ChatFilter{}, false) {
						for _, m := range messages(t, s, c.ID, MessageFilter{}, false) {
							if m.Text != nil && strings.Contains(asciiLower(*m.Text), "e") {
								n++
							}
						}
					}
					if len(hits) != n {
						t.Fatalf("%d hits, messages shows %d", len(hits), n)
					}
				})
			})
		}
	}
}

func TestSearchStreamStops(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	tempRoot(t)
	for _, cancelStream := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		err := With(ctx, f.Dir, func(s *Store) error {
			_, err := s.Search(ctx, "e", SearchFilter{}, func(SearchResult) error {
				calls++
				if cancelStream {
					cancel()
					return nil
				}
				return syscall.EPIPE
			})
			return err
		})
		cancel()
		var want error = syscall.EPIPE
		if cancelStream {
			want = context.Canceled
		}
		if !errors.Is(err, want) || calls != 1 {
			t.Fatalf("calls %d, err %v", calls, err)
		}
	}
}

// A cancellation while SQLite scans and sorts, before any row comes back
// and with nothing matching, stops the search with context.Canceled.
func TestSearchCancelledDuringScan(t *testing.T) {
	if testing.Short() {
		t.Skip("large generated chat")
	}
	dir := fixture.Build(t, fixture.Large(200000)).Dir
	tempRoot(t)
	err := With(t.Context(), dir, func(s *Store) error {
		for _, q := range []string{"no-such-text", "x"} {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
			start := time.Now()
			_, err := s.Search(ctx, q, SearchFilter{}, func(SearchResult) error { time.Sleep(time.Millisecond); return nil })
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%q: err %v, want the context error", q, err)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("%q: stopped after %v", q, d)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSearchLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("large generated chat")
	}
	const total = 200000
	dir := fixture.Build(t, fixture.Large(total)).Dir
	tempRoot(t)
	before := e2e.Record(t, dir)
	err := With(t.Context(), dir, func(s *Store) error {
		for _, tc := range []struct {
			q    string
			max  int
			want int
		}{{"bulk-", 0, total}, {"BULK-01", 0, 100000}, {"bulk-", 5, 5}, {"no-such", 0, 0}} {
			base := liveHeap()
			peak := base
			n := 0
			start := time.Now()
			truncated, err := s.Search(t.Context(), tc.q, SearchFilter{Max: tc.max}, func(r SearchResult) error {
				n++
				if tc.q == "bulk-" && r.ID != strconv.Itoa(total-n+1) {
					t.Fatalf("out of order at hit %d", n)
				}
				if n == 1 || n%50000 == 0 {
					if used := liveHeap(); used > peak {
						peak = used
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			if n != tc.want || truncated != (tc.max > 0 && tc.max < total) {
				t.Fatalf("%q max %d: %d hits, truncated=%v", tc.q, tc.max, n, truncated)
			}
			t.Logf("%q max %d: %d hits in %v, sampled live Go heap growth %d bytes", tc.q, tc.max, n, time.Since(start).Round(time.Millisecond), peak-base)
			if peak-base > 16<<20 {
				t.Fatal("search retained more than 16 MiB")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e2e.AssertSame(t, dir, before)
}

func TestSearchEmbeddedNUL(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{
		{Text: fixture.Ptr("needle")},
		{Text: fixture.Ptr("prefix\x00Needle")},
		{Type: fixture.TypeImage, Media: &fixture.Media{Title: "caption\x00needle"}},
		{Text: fixture.Ptr("no\x00match")},
		{Type: fixture.TypeDocument, Media: &fixture.Media{Title: "hidden\x00needle"}},
	}}}}
	readFixture(t, spec, func(s *Store) {
		for _, max := range []int{3, 2, 1} {
			want := []string{"3", "2", "1"}[:max]
			got := ids(search(t, s, "needle", SearchFilter{Max: max}, max < 3))
			if !slices.Equal(got, want) {
				t.Errorf("max %d: got %v, want %v", max, got, want)
			}
		}
	})
}

func TestSearchBlobValues(t *testing.T) {
	f := fixture.Build(t, fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{
		{Text: fixture.Ptr("body NEEDLE")},
		{Type: fixture.TypeVideo, Media: &fixture.Media{Title: "caption needle"}},
		{Text: fixture.Ptr(""), Type: fixture.TypeImage, Media: &fixture.Media{Title: "second needle"}},
		{Text: fixture.Ptr("unrelated")},
		{Text: fixture.Ptr("invalid\xffbytes")},
	}}}})
	db, err := sql.Open("sqlite", fixture.DSN(f.MainPath(), ""))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `
		UPDATE ZWAMESSAGE SET ZTEXT = CAST(ZTEXT AS BLOB);
		UPDATE ZWAMEDIAITEM SET ZTITLE = CAST(ZTITLE AS BLOB)`)
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatalf("fixture: %v %v", err, closeErr)
	}
	tempRoot(t)
	err = With(t.Context(), f.Dir, func(s *Store) error {
		for q, want := range map[string][]string{"needle": {"3", "2", "1"}, "bytes": {"5"}, "\ufffd": nil} {
			if got := ids(search(t, s, q, SearchFilter{}, false)); !slices.Equal(got, want) {
				t.Errorf("%q: got %v, want %v", q, got, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
