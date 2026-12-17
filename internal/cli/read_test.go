package cli

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/store"
)

type listEnvelope[T any] struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Items         []T    `json:"items"`
	Count         int    `json:"count"`
	Truncated     bool   `json:"truncated"`
	Complete      bool   `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func decodeList[T any](t *testing.T, out string) listEnvelope[T] {
	t.Helper()
	var env listEnvelope[T]
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("stdout is not the documented envelope: %v\n%s", err, out)
	}
	return env
}

// noLeak fails if stderr carries anything from the fixture's content.
func noLeak(t *testing.T, fx *fixture.Fixture, stderr string) {
	t.Helper()
	for _, s := range []string{fx.Dir, "12125550", "@lid", "@g.us", "Example", "-7a21", "Hikers"} {
		if strings.Contains(stderr, s) {
			t.Errorf("stderr leaks %q: %q", s, stderr)
		}
	}
}

func TestChatsJSON(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "chats", "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.Chat](t, out)
	if env.Command != "chats" || !env.Complete || env.Truncated || env.Count != len(env.Items) || env.Count == 0 {
		t.Fatalf("envelope: %+v", env)
	}
	byID := map[string]store.Chat{}
	for i, c := range env.Items {
		byID[c.ID] = c
		// Newest first; chats without a dated message last.
		if i > 0 {
			prev := env.Items[i-1].LastMessageAt
			if c.LastMessageAt != nil && (prev == nil || prev.Before(*c.LastMessageAt)) {
				t.Errorf("order broken at %d", i)
			}
		}
	}
	alice, ok := byID[fixture.JIDAlice]
	if !ok || alice.Kind != "direct" || alice.Name == nil || *alice.Name != "Alice Example" || alice.MessageCount == 0 {
		t.Errorf("alice: %+v", alice)
	}
	if g := byID[fixture.JIDGroup]; g.Kind != "group" {
		t.Errorf("group kind %q", g.Kind)
	}
	if n, ok := byID[fixture.JIDNumber]; !ok || n.Name != nil {
		t.Errorf("phone-only name not null: %+v", n)
	}
}

func TestChatsMaxAndKind(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "chats", "--max", "2", "--db-dir", fx.Dir)
	env := decodeList[store.Chat](t, out)
	if code != 0 || errb != "" || env.Count != 2 || !env.Truncated {
		t.Errorf("json --max: exit %d stderr %q env %+v", code, errb, env)
	}
	// jsonl cannot say truncated: one notice on stderr, still exit 0.
	code, out, errb = runCLI(t, "--format", "jsonl", "chats", "--max", "2", "--db-dir", fx.Dir)
	if code != 0 || strings.Count(out, "\n") != 2 ||
		errb != `{"notice":{"code":"truncated","message":"output stopped at --max; more items exist","details":{"max":2}}}`+"\n" {
		t.Errorf("jsonl --max: exit %d out %q stderr %q", code, out, errb)
	}
	code, out, _ = runCLI(t, "chats", "--kind", "group", "--db-dir", fx.Dir)
	env = decodeList[store.Chat](t, out)
	if code != 0 || env.Count == 0 {
		t.Fatalf("kind: exit %d %+v", code, env)
	}
	for _, c := range env.Items {
		if c.Kind != "group" {
			t.Errorf("kind filter let %q through", c.Kind)
		}
	}
}

func TestChatsText(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "--format", "text", "chats", "--db-dir", fx.Dir)
	if code != 0 || errb != "" || !strings.Contains(out, "Alice Example  "+fixture.JIDAlice+"\n") {
		t.Errorf("exit %d stderr %q\n%s", code, errb, out)
	}
	if strings.ContainsAny(out, "\x1b\x07\r") {
		t.Errorf("raw control character in text output:\n%q", out)
	}
}

func TestMessagesJSON(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "messages", fixture.JIDAlice, "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.Message](t, out)
	if env.Command != "messages" || env.Count == 0 || !env.Complete {
		t.Fatalf("envelope: %+v", env)
	}
	// Oldest first, a null date first of all.
	if env.Items[0].Time != nil {
		t.Errorf("null-dated message not first: %+v", env.Items[0])
	}
	types := map[string]bool{}
	for i, m := range env.Items {
		types[m.Type] = true
		if a := m.Attachment; a != nil {
			switch a.Status {
			case "available", "pending", "missing", "refused":
			default:
				t.Errorf("message %s: attachment status %q", m.ID, a.Status)
			}
		}
		if m.ChatID != fixture.JIDAlice {
			t.Errorf("chat_id %q", m.ChatID)
		}
		if i > 1 && env.Items[i-1].Time != nil && m.Time != nil && m.Time.Before(*env.Items[i-1].Time) {
			t.Errorf("order broken at %d", i)
		}
	}
	for _, want := range []string{"text", "image", "deleted", "system", "unknown"} {
		if !types[want] {
			t.Errorf("no %s message in %v", want, types)
		}
	}
}

func TestMessagesMaxKeepsNewest(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	_, all, _ := runCLI(t, "messages", fixture.JIDAlice, "--db-dir", fx.Dir)
	full := decodeList[store.Message](t, all)
	code, out, _ := runCLI(t, "messages", fixture.JIDAlice, "--max", "2", "--db-dir", fx.Dir)
	env := decodeList[store.Message](t, out)
	if code != 0 || env.Count != 2 || !env.Truncated {
		t.Fatalf("exit %d %+v", code, env)
	}
	n := len(full.Items)
	if env.Items[0].ID != full.Items[n-2].ID || env.Items[1].ID != full.Items[n-1].ID {
		t.Errorf("--max 2 kept %s,%s; want the newest %s,%s",
			env.Items[0].ID, env.Items[1].ID, full.Items[n-2].ID, full.Items[n-1].ID)
	}
}

func TestMessagesSelectorErrors(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "messages", "12125550199@s.whatsapp.net", "--db-dir", fx.Dir)
	if code != 6 || out != "" || !strings.Contains(errb, `"code":"not_found"`) || strings.Contains(errb, "12125550199") {
		t.Errorf("not found: exit %d out %q stderr %q", code, out, errb)
	}
	noLeak(t, fx, errb)
	code, _, errb = runCLI(t, "messages", "pk:999999", "--db-dir", fx.Dir)
	if code != 6 || strings.Contains(errb, "999999") {
		t.Errorf("unknown pk: exit %d stderr %q", code, errb)
	}
}

// Hostile stored paths (absolute, "..", NUL, a symlink out, a directory, a
// FIFO) are never "available", file_name is a base name only, and nothing
// from outside the media root reaches stdout. The FIFO must not block.
func TestMessagesHostileMediaPaths(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "messages", fixture.JIDMallory, "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.Message](t, out)
	available := 0
	for _, m := range env.Items {
		a := m.Attachment
		if a == nil {
			continue
		}
		if a.Status == "available" {
			available++
			if a.FileName == nil || *a.FileName != "dots..ok.jpg" {
				t.Errorf("message %s available: %+v", m.ID, a)
			}
		}
		if a.FileName != nil && strings.Contains(*a.FileName, "/") {
			t.Errorf("file_name is not a base name: %q", *a.FileName)
		}
	}
	if available != 1 {
		t.Errorf("%d available attachments, want only the normal file", available)
	}
	if strings.Contains(out, fixture.OutsideSecret) || strings.Contains(out, fx.OutsideDir) {
		t.Error("stdout carries data from outside the media root")
	}
}

func TestDaysStart(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if got := daysStart(now, 7); !got.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("7 days: %v", got)
	}
	prev := now
	for _, d := range []int64{1, 100000, 106752, 200000, maxDays, maxDays + 1, math.MaxInt64} {
		got := daysStart(now, d)
		if !got.Before(now) {
			t.Errorf("%d days: start %v is not before now", d, got)
		}
		if got.After(prev) {
			t.Errorf("%d days: start %v moved later than for fewer days (%v)", d, got, prev)
		}
		prev = got
	}
}

// --days must never overflow: a huge value reads every dated message,
// exactly like a large one, and never none.
func TestMessagesHugeDays(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	count := func(days string) int {
		code, out, errb := runCLI(t, "messages", fixture.JIDAlice, "--days", days, "--db-dir", fx.Dir)
		if code != 0 || errb != "" {
			t.Fatalf("--days %s: exit %d stderr %q", days, code, errb)
		}
		return decodeList[store.Message](t, out).Count
	}
	_, all, _ := runCLI(t, "messages", fixture.JIDAlice, "--db-dir", fx.Dir)
	dated := 0
	for _, m := range decodeList[store.Message](t, all).Items {
		if m.Time != nil {
			dated++
		}
	}
	if dated == 0 {
		t.Fatal("fixture has no dated messages")
	}
	for _, d := range []string{"100000", "200000", strconv.FormatInt(math.MaxInt64, 10)} {
		if n := count(d); n != dated {
			t.Errorf("--days %s: %d messages, want all %d dated ones", d, n, dated)
		}
	}
}

func TestMessagesTextIsSafe(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "--format", "text", "messages", fixture.JIDTexts, "--db-dir", fx.Dir)
	if code != 0 || errb != "" || out == "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	for _, r := range out {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x202d || r == 0x202e || r == 0x2028 || r == 0x2029 {
			t.Fatalf("unescaped control rune %U in text output:\n%q", r, out)
		}
	}
}

func TestReadCommandsMissingFolder(t *testing.T) {
	for _, args := range [][]string{{"chats"}, {"messages", fixture.JIDAlice}} {
		code, out, errb := runCLI(t, append(args, "--db-dir", t.TempDir()+"/absent")...)
		if code != 3 || out != "" || !strings.Contains(errb, `"code":"source_missing"`) {
			t.Errorf("%v: exit %d out %q stderr %q", args, code, out, errb)
		}
	}
}
