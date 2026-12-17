package e2e

// End-to-end tests of `whts chats` against generated fixtures. Every run goes
// through checked(): the source folder is unchanged, nothing private is on stderr,
// nothing is written outside TMPDIR, no private copy is left.

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/omriariav/whts-cli/internal/fixture"
)

type chatItem struct {
	ID            string  `json:"id"`
	Phone         *string `json:"phone"`
	Name          *string `json:"name"`
	Kind          string  `json:"kind"`
	LastMessageAt *string `json:"last_message_at"`
	MessageCount  int64   `json:"message_count"`
}

type chatList struct {
	SchemaVersion int        `json:"schema_version"`
	Command       string     `json:"command"`
	Items         []chatItem `json:"items"`
	Count         int        `json:"count"`
	Truncated     bool       `json:"truncated"`
	Complete      bool       `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func chatsRun(t *testing.T, f *fixture.Fixture, format string, extra ...string) Result {
	t.Helper()
	args := append([]string{"--format", format, "--db-dir", f.Dir, "chats"}, extra...)
	return checked(t, f, args...)
}

func parseChatList(t *testing.T, stdout string) chatList {
	t.Helper()
	var l chatList
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields() // the contract lists every field
	if err := dec.Decode(&l); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%.300s", err, stdout)
	}
	if dec.More() {
		t.Fatal("stdout holds more than one JSON value")
	}
	return l
}

func parseJSONL(t *testing.T, stdout string) []chatItem {
	t.Helper()
	var items []chatItem
	for _, line := range strings.Split(strings.TrimRight(stdout, "\n"), "\n") {
		if line == "" {
			continue
		}
		var it chatItem
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&it); err != nil {
			t.Fatalf("not a chat record: %v\n%.200s", err, line)
		}
		items = append(items, it)
	}
	return items
}

func fullChatList(t *testing.T, f *fixture.Fixture) chatList {
	t.Helper()
	res := chatsRun(t, f, "json")
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
	}
	l := parseChatList(t, res.Stdout)
	if l.SchemaVersion != 1 || l.Command != "chats" || !l.Complete || l.Truncated || l.Error != nil {
		t.Fatalf("envelope = %+v", l)
	}
	if l.Count != len(l.Items) {
		t.Fatalf("count %d but %d items", l.Count, len(l.Items))
	}
	return l
}

func byName(items []chatItem, name string) *chatItem {
	for i := range items {
		if items[i].Name != nil && *items[i].Name == name {
			return &items[i]
		}
	}
	return nil
}

func TestChatsListMatchesTheFixture(t *testing.T) {
	spec := fixture.Standard()
	f := fixture.Build(t, spec)
	l := fullChatList(t, f)

	// Every chat row is listed once, whatever its JID looks like.
	if len(l.Items) != len(spec.Chats) {
		t.Fatalf("%d chats listed, the fixture has %d", len(l.Items), len(spec.Chats))
	}
	// Every printed id is unique, so a printed id can always select its chat.
	seen := map[string]bool{}
	for _, it := range l.Items {
		if it.ID == "" || seen[it.ID] {
			t.Errorf("id %q is empty or listed twice", it.ID)
		}
		seen[it.ID] = true
	}
	// Message counts: the same multiset as the fixture (system and deleted rows included).
	var want, got []int
	for _, c := range spec.Chats {
		want = append(want, len(c.Messages))
	}
	for _, it := range l.Items {
		got = append(got, int(it.MessageCount))
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Errorf("message counts %v, want %v", got, want)
	}
	// The two rows with one JID are both there, under different ids.
	twins := 0
	for _, it := range l.Items {
		if it.Phone != nil && *it.Phone == strings.TrimSuffix(fixture.JIDTwin, "@s.whatsapp.net") {
			twins++
		}
	}
	if twins != 2 {
		t.Errorf("%d chats for the shared JID, want 2", twins)
	}
	// A chat without a JID is named pk:<number>.
	if it := byName(l.Items, "Nameless Thread"); it == nil || !strings.HasPrefix(it.ID, "pk:") || it.Kind != "other" {
		t.Errorf("chat without a JID = %+v", it)
	}
	// Kinds come from the JID domain.
	for name, kind := range map[string]string{
		"Alice Example": "direct", "Fixture Hikers": "group", "Mapping Group": "group",
		"Fixture Channel": "channel", "Status": "broadcast", "Frida Example": "direct", "Gus Example": "direct",
	} {
		if it := byName(l.Items, name); it == nil || it.Kind != kind {
			t.Errorf("%s: %+v, want kind %s", name, it, kind)
		}
	}
	// A name that is only a phone number, and a chat known only by push name, have no name.
	for _, id := range []string{fixture.JIDNumber, fixture.JIDPushOnly} {
		found := false
		for _, it := range l.Items {
			if it.ID == id {
				found = true
				if it.Name != nil {
					t.Errorf("%s has name %q, want null", id, *it.Name)
				}
			}
		}
		if !found {
			t.Errorf("%s not listed", id)
		}
	}
	// Direct chats carry the phone number from the JID, without a plus sign.
	if it := byName(l.Items, "Alice Example"); it == nil || it.Phone == nil || *it.Phone != "12125550101" {
		t.Errorf("Alice = %+v", it)
	}
	// Timestamps are RFC 3339 UTC, whole seconds.
	for _, it := range l.Items {
		if it.LastMessageAt != nil && !strings.HasSuffix(*it.LastMessageAt, "Z") || it.LastMessageAt != nil && len(*it.LastMessageAt) != len("2006-01-02T15:04:05Z") {
			t.Errorf("last_message_at %q", *it.LastMessageAt)
		}
	}
}

// Newest first; a chat without any dated message sorts last.
func TestChatsOrder(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	l := fullChatList(t, f)
	sawNull := false
	for i, it := range l.Items {
		if it.LastMessageAt == nil {
			sawNull = true
			continue
		}
		if sawNull {
			t.Errorf("%s has a date but follows a chat without one", it.ID)
		}
		if i > 0 && l.Items[i-1].LastMessageAt != nil && *l.Items[i-1].LastMessageAt < *it.LastMessageAt {
			t.Errorf("%s (%s) is listed after %s (%s)", it.ID, *it.LastMessageAt, l.Items[i-1].ID, *l.Items[i-1].LastMessageAt)
		}
	}
	last := l.Items[len(l.Items)-1]
	if last.Name == nil || *last.Name != "Dateless Chat" || last.LastMessageAt != nil || last.MessageCount != 2 {
		t.Errorf("last chat = %+v, want the dateless chat with 2 messages", last)
	}
	// A NULL date inside a chat that has other messages does not hide its dated ones.
	if it := byName(l.Items, "Alice Example"); it == nil || it.LastMessageAt == nil {
		t.Errorf("Alice has no last_message_at: %+v", it)
	}
}

func TestChatsAllFormatsAgree(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	full := fullChatList(t, f)

	jl := chatsRun(t, f, "jsonl")
	if jl.Exit != 0 || jl.Stderr != "" {
		t.Fatalf("jsonl: exit %d, stderr %q", jl.Exit, jl.Stderr)
	}
	items := parseJSONL(t, jl.Stdout)
	if !slices.EqualFunc(items, full.Items, func(a, b chatItem) bool { return chatKey(a) == chatKey(b) }) {
		t.Errorf("jsonl records differ from json items")
	}

	tx := chatsRun(t, f, "text")
	if tx.Exit != 0 || tx.Stderr != "" {
		t.Fatalf("text: exit %d, stderr %q", tx.Exit, tx.Stderr)
	}
	lines := strings.Split(strings.TrimRight(tx.Stdout, "\n"), "\n")
	if len(lines) != len(full.Items) {
		t.Errorf("text has %d lines for %d chats", len(lines), len(full.Items))
	}
	assertTerminalSafe(t, tx.Stdout)
}

func chatKey(c chatItem) string {
	b, _ := json.Marshal(c)
	return string(b)
}

// A stored name with a terminal escape, a bell, a bidi override and a line separator:
// JSON escapes it, text shows it as visible escapes. Neither lets it through raw.
func TestChatsHostileNames(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	res := chatsRun(t, f, "json")
	// encoding/json escapes controls and U+2028/2029; it passes U+202E through. The
	// contract keeps json faithful to the stored text, so only the text format has to
	// neutralise bidi overrides (see assertTerminalSafe).
	if bytes.ContainsAny([]byte(res.Stdout), "\x1b\x07\u2028") {
		t.Error("json output holds a raw control character")
	}
	l := parseChatList(t, res.Stdout)
	hostile := false
	for _, it := range l.Items {
		if it.ID == fixture.JIDHostile {
			hostile = true
			if it.Name == nil || *it.Name != fixture.HostileName {
				t.Errorf("name did not survive the round trip: %q", ptrStr(it.Name))
			}
		}
	}
	if !hostile {
		t.Fatal("hostile chat not listed")
	}
	tx := chatsRun(t, f, "text")
	assertTerminalSafe(t, tx.Stdout)
	for _, visible := range []string{`\x1b`, `\u202e`} {
		if !strings.Contains(tx.Stdout, visible) {
			t.Errorf("text output lacks the visible escape %s", visible)
		}
	}
}

func ptrStr(p *string) string {
	if p == nil {
		return "<null>"
	}
	return *p
}

// assertTerminalSafe fails on any character a terminal could act on: C0 and C1
// controls (a newline ends a record, so it is allowed), DEL, bidi overrides,
// line and paragraph separators, and bytes that are not UTF-8.
func assertTerminalSafe(t testing.TB, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Error("text output is not valid UTF-8")
	}
	for i, r := range s {
		switch {
		case r == '\n':
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f, r == 0x202d, r == 0x202e, r == 0x2028, r == 0x2029:
			t.Errorf("text output has the raw character U+%04X at byte %d", r, i)
			return
		}
	}
}

func TestChatsMax(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	full := fullChatList(t, f)
	total := len(full.Items)

	for _, n := range []int{1, 5, total - 1} {
		t.Run("cut at "+itoa(n), func(t *testing.T) {
			// json: the envelope says so.
			res := chatsRun(t, f, "json", "--max", itoa(n))
			if res.Exit != 0 || res.Stderr != "" {
				t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
			}
			l := parseChatList(t, res.Stdout)
			if l.Count != n || len(l.Items) != n || !l.Truncated || !l.Complete {
				t.Errorf("count=%d items=%d truncated=%v complete=%v", l.Count, len(l.Items), l.Truncated, l.Complete)
			}
			for i := range l.Items {
				if chatKey(l.Items[i]) != chatKey(full.Items[i]) {
					t.Errorf("item %d is not the %dth of the full listing", i, i)
				}
			}
			// jsonl and text cannot carry the flag: one notice on stderr, exit 0.
			for _, format := range []string{"jsonl", "text"} {
				res := chatsRun(t, f, format, "--max", itoa(n))
				if res.Exit != 0 {
					t.Fatalf("%s: exit %d", format, res.Exit)
				}
				if got := len(strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")); got != n {
					t.Errorf("%s: %d lines, want %d", format, got, n)
				}
				notice := strings.TrimRight(res.Stderr, "\n")
				if strings.Count(notice, "\n") != 0 || !strings.Contains(notice, "truncated") {
					t.Errorf("%s: stderr is not one truncated notice: %q", format, res.Stderr)
				}
				if format == "jsonl" && !strings.HasPrefix(notice, `{"notice":{"code":"truncated"`) {
					t.Errorf("jsonl notice = %q", notice)
				}
			}
		})
	}
	// Not cut: exactly as many as exist, and more than exist.
	for _, n := range []int{total, total + 10} {
		l := parseChatList(t, chatsRun(t, f, "json", "--max", itoa(n)).Stdout)
		if l.Truncated || l.Count != total {
			t.Errorf("--max %d: truncated=%v count=%d", n, l.Truncated, l.Count)
		}
		for _, format := range []string{"jsonl", "text"} {
			if res := chatsRun(t, f, format, "--max", itoa(n)); res.Exit != 0 || res.Stderr != "" {
				t.Errorf("--max %d %s: exit %d, stderr %q (no notice when nothing was cut)", n, format, res.Exit, res.Stderr)
			}
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestChatsKind(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	full := fullChatList(t, f)
	wantCount := map[string]int{}
	for _, it := range full.Items {
		wantCount[it.Kind]++
	}
	// The fixture's own shape: two groups, a channel, a broadcast list, and a majority of direct chats.
	if wantCount["group"] != 2 || wantCount["channel"] != 1 || wantCount["broadcast"] != 1 || wantCount["direct"] < 10 {
		t.Fatalf("unexpected kinds in the full listing: %v", wantCount)
	}
	for _, kind := range []string{"direct", "group", "channel", "broadcast"} {
		res := chatsRun(t, f, "json", "--kind", kind)
		if res.Exit != 0 || res.Stderr != "" {
			t.Fatalf("%s: exit %d, stderr %q", kind, res.Exit, res.Stderr)
		}
		l := parseChatList(t, res.Stdout)
		if l.Count != wantCount[kind] || l.Truncated {
			t.Errorf("--kind %s: count=%d truncated=%v, want %d", kind, l.Count, l.Truncated, wantCount[kind])
		}
		for _, it := range l.Items {
			if it.Kind != kind {
				t.Errorf("--kind %s listed %s (%s)", kind, it.ID, it.Kind)
			}
		}
	}
	// Combined with --max the cut applies to the filtered list.
	l := parseChatList(t, chatsRun(t, f, "json", "--kind", "group", "--max", "1").Stdout)
	if l.Count != 1 || !l.Truncated || l.Items[0].Kind != "group" {
		t.Errorf("--kind group --max 1 = %+v", l)
	}
	// Bad values: usage error, nothing echoed (checked() asserts that on stderr).
	for _, args := range [][]string{
		{"--kind", "fixture-hikers-secret"}, {"--kind", fixture.JIDAlice}, {"--kind", ""},
		{"--max", "-1"}, {"--max", "x"}, {"--max", fixture.JIDAlice}, {"--max", ""},
	} {
		res := chatsRun(t, f, "json", args...)
		if res.Exit != 2 || res.Stdout != "" {
			t.Errorf("%q: exit %d, stdout %q", args, res.Exit, res.Stdout)
		}
	}
}

// What the folder looks like changes what is known, never the list itself.
func TestChatsAcrossFolderStates(t *testing.T) {
	std := fixture.Standard()
	baseline := func() chatList { return fullChatList(t, fixture.Build(t, std)) }()

	lidPhone := func(l chatList) *string {
		for _, it := range l.Items {
			if it.ID == fixture.JIDLidChat {
				return it.Phone
			}
		}
		t.Fatal("the @lid chat is not listed")
		return nil
	}
	if p := lidPhone(baseline); p == nil || *p != fixture.PhoneErin {
		t.Errorf("with LID.sqlite the @lid chat has phone %v, want %s", ptrStr(p), fixture.PhoneErin)
	}

	t.Run("uncheckpointed WAL: rows only in the -wal are counted", func(t *testing.T) {
		s := std
		s.WAL = fixture.WALUncheckpointed
		l := fullChatList(t, fixture.Build(t, s))
		if got := chatKeys(l.Items); !slices.Equal(got, chatKeys(baseline.Items)) {
			t.Errorf("listing differs from the clean-close one")
		}
		if it := byName(l.Items, "Alice Example"); it == nil || it.MessageCount != 11 {
			t.Errorf("Alice = %+v: the WAL-only message is missing", it)
		}
	})
	for name, mode := range map[string]fixture.LIDMode{
		"no LID.sqlite": fixture.LIDNone, "malformed LID.sqlite": fixture.LIDMalformed,
		"LID.sqlite without its table": fixture.LIDNoTable, "LID.sqlite with other columns": fixture.LIDBadSchema,
	} {
		t.Run(name, func(t *testing.T) {
			s := std
			s.LID = mode
			l := fullChatList(t, fixture.Build(t, s))
			if len(l.Items) != len(baseline.Items) {
				t.Errorf("%d chats, want %d", len(l.Items), len(baseline.Items))
			}
			if p := lidPhone(l); p != nil {
				t.Errorf("without a usable mapping the @lid chat has phone %q, want null", *p)
			}
		})
	}
	t.Run("optional tables missing", func(t *testing.T) {
		s := std.WithoutTable(fixture.TMedia, fixture.TMember, fixture.TPushName, fixture.TMetadata).
			WithoutColumn(fixture.TMessage, "ZMESSAGETYPE")
		l := fullChatList(t, fixture.Build(t, s))
		if got := chatKeys(l.Items); !slices.Equal(got, chatKeys(baseline.Items)) {
			t.Errorf("the listing changed without the optional tables: %d chats, want %d", len(l.Items), len(baseline.Items))
		}
	})
	t.Run("read-only folder", func(t *testing.T) {
		f := fixture.Build(t, std)
		ReadOnlyTree(t, f.Dir)
		if res := chatsRun(t, f, "json"); res.Exit != 0 {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
	})
	for name, s := range map[string]fixture.Spec{
		"required table missing":  std.WithoutTable(fixture.TMessage),
		"required column missing": std.WithoutColumn(fixture.TChat, "ZPARTNERNAME"),
	} {
		t.Run(name, func(t *testing.T) {
			res := chatsRun(t, fixture.Build(t, s), "json")
			if res.Exit != 4 || errCode(res.Stderr) != "schema_unrecognised" {
				t.Errorf("exit %d, stderr %q", res.Exit, res.Stderr)
			}
			if res.Stdout != "" {
				t.Errorf("a list command that fails before any output prints nothing, got %.100q", res.Stdout)
			}
		})
	}
}

func chatKeys(items []chatItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = chatKey(it)
	}
	return out
}

func TestChatsOnALargeFolder(t *testing.T) {
	f := fixture.Build(t, fixture.Large(5000))
	l := fullChatList(t, f)
	if len(l.Items) != 1 || l.Items[0].MessageCount != 5000 || l.Items[0].ID != fixture.LargeJID {
		t.Fatalf("items = %+v", l.Items)
	}
}
