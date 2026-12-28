package e2e

import (
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func TestChatsName(t *testing.T) {
	const mixed = "צוות\u200f Ca\u202afé\u202c \u2067ΟΣ\u2069"
	f := fixture.Build(t, fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDGroup, Name: mixed},
		{JID: fixture.JIDAlice, Name: "שָׁלוֹם 100%_.*"},
		{JID: "12025550193@s.whatsapp.net", Name: "+1 (202) 555-0193"},
		{JID: "hidden-thread@g.us"},
	}})
	for _, tc := range []struct{ query, want string }{
		{"וות", mixed},
		{"ו\u200eת c\u2066AFÉ\u2068 ος", mixed}, // Final sigma shares the fold of Σ.
		{"cafe", ""},
		{"cafe\u0301", ""},
		{"שָׁלוֹם", "שָׁלוֹם 100%_.*"},
		{"שלום", ""},
		{"%_.*", "שָׁלוֹם 100%_.*"},
		{"^.*$", ""},
		{"555", ""}, // Present in the stored phone-only name, which prints as null.
		{"12025550193", ""},
		{"hidden-thread", ""},
		{"@g.us", ""},
		{"absent", ""},
	} {
		res := chatsRun(t, f, "json", "--name", tc.query)
		if res.Exit != 0 || res.Stderr != "" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		l := parseChatList(t, res.Stdout)
		if !l.Complete || l.Truncated || l.Error != nil || l.Count != len(l.Items) {
			t.Fatalf("bad envelope: %+v", l)
		}
		if tc.want == "" {
			if l.Count != 0 {
				t.Errorf("%q matched %d chats", tc.query, l.Count)
			}
		} else if l.Count != 1 || byName(l.Items, tc.want) == nil {
			t.Errorf("%q: wanted only %q, got %+v", tc.query, tc.want, l.Items)
		}
	}
}

func TestChatsNameKindMax(t *testing.T) {
	// Undated chats keep primary key order. Only two groups match both filters.
	f := fixture.Build(t, fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Name: "Orbit Direct"},
		{JID: "11@g.us", Name: "Other Group"},
		{JID: "12@g.us", Name: "North Orbit"},
		{JID: "13@g.us", Name: "Orbit South"},
		{JID: "14@g.us", Name: "Last Group"},
	}})
	for _, max := range []int{1, 2} {
		args := []string{"--name=oRBiT", "--kind", "group", "--max", itoa(max)}
		res := chatsRun(t, f, "json", args...)
		if res.Exit != 0 || res.Stderr != "" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		l := parseChatList(t, res.Stdout)
		if l.Count != max || len(l.Items) != max || l.Truncated != (max == 1) ||
			l.Items[0].ID != "12@g.us" || (max == 2 && l.Items[1].ID != "13@g.us") {
			t.Errorf("max %d: %+v", max, l)
		}
		for _, format := range []string{"text", "jsonl"} {
			res := chatsRun(t, f, format, args...)
			if res.Exit != 0 || strings.Count(res.Stdout, "\n") != max ||
				!strings.Contains(res.Stdout, "North Orbit") || strings.Contains(res.Stdout, "Direct") ||
				(max == 1 && !strings.Contains(res.Stderr, "truncated")) || (max == 2 && res.Stderr != "") {
				t.Errorf("%s max %d: %+v", format, max, res)
			}
			AssertNoLeak(t, []string{"oRBiT"}, "notice", res.Stderr)
		}
	}
}

func TestChatsNameInvalid(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	for _, value := range []string{"", "   ", "\t\u00a0", "\u200e\u200f", " \u202a\u202b\u202c\u202d\u202e \u2066\u2067\u2068\u2069", "private-marker\xff"} {
		res := chatsRun(t, f, "json", "--name", value)
		if res.Exit != 2 || res.Stdout != "" || errCode(res.Stderr) != "invalid_argument" {
			t.Errorf("exit %d, stdout %q, stderr %q", res.Exit, res.Stdout, res.Stderr)
		}
		AssertNoLeak(t, []string{value, "private-marker"}, "error", res.Stderr)
	}
	// A valid name must also stay private when another flag fails.
	res := chatsRun(t, f, "text", "--name", "private-marker", "--max", "0")
	if res.Exit != 2 || res.Stdout != "" || !strings.Contains(res.Stderr, "invalid_argument") {
		t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
	}
	AssertNoLeak(t, []string{"private-marker"}, "error", res.Stderr)
}
