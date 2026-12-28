package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func TestLocalDateRange(t *testing.T) {
	// In New York the clocks moved forward on March 10. The two local
	// midnights are 05:00 and 04:00 UTC, only 23 hours apart.
	start := time.Date(2024, 3, 10, 5, 0, 0, 0, time.UTC)
	end := time.Date(2024, 3, 11, 4, 0, 0, 0, time.UTC)
	chat := fixture.Chat{JID: fixture.JIDAlice}
	for _, at := range []time.Time{start.Add(-time.Second), start, end.Add(-time.Second), end} {
		chat.Messages = append(chat.Messages, fixture.Message{Date: fixture.Ptr(at), Text: fixture.Ptr("needle")})
	}
	f := fixture.Build(t, fixture.Spec{Chats: []fixture.Chat{chat}})
	e := newEnv(t)
	e.TZ = "America/New_York"
	search := func(flags ...string) Result {
		t.Helper()
		before := Record(t, f.Dir)
		res := e.run(t, searchArgs("json", f, "needle", flags...)...)
		AssertSame(t, f.Dir, before)
		AssertNoLeak(t, f.Secrets(), "stderr", res.Stderr)
		e.assertQuiet(t)
		return res
	}

	// A date and an explicitly zoned timestamp can denote the same instant.
	r := search("--since", "2024-03-10", "--until", "2024-03-10T05:00:00Z")
	if r.Exit != 2 || r.Stdout != "" || !strings.Contains(r.Stderr, `"code":"invalid_argument"`) {
		t.Errorf("equal instants: exit %d, stderr %q", r.Exit, r.Stderr)
	}
	check := func(r Result, want ...string) {
		t.Helper()
		if r.Exit != 0 || r.Stderr != "" {
			t.Fatalf("exit %d, stderr %q", r.Exit, r.Stderr)
		}
		if got := timesOf(parseSearch(t, r.Stdout).Items); !slices.Equal(got, want) {
			t.Errorf("UTC times %v, want %v", got, want)
		}
	}
	check(search("--since", "2024-03-10", "--until", "2024-03-11"),
		"2024-03-11T03:59:59Z", "2024-03-10T05:00:00Z")
	check(search("--until", "2024-03-10"), "2024-03-10T04:59:59Z")
}
