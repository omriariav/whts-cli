package cli

import (
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/store"
)

func TestSearchJSON(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "search", "PLAIN TEXT", "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.SearchResult](t, out)
	if env.Command != "search" || env.Count != 2 || !env.Complete || env.Truncated {
		t.Fatalf("envelope: %+v", env)
	}
	for _, r := range env.Items {
		if r.Text == nil || !strings.Contains(*r.Text, "plain text") {
			t.Errorf("hit %s does not contain the query in its text", r.ID)
		}
	}
	// --max and --chat.
	code, out, _ = runCLI(t, "search", "e", "--max", "1", "--db-dir", fx.Dir)
	if env := decodeList[store.SearchResult](t, out); code != 0 || env.Count != 1 || !env.Truncated {
		t.Errorf("--max 1: exit %d %+v", code, env)
	}
	code, out, _ = runCLI(t, "search", "e", "--chat", fixture.JIDAlice, "--db-dir", fx.Dir)
	for _, r := range decodeList[store.SearchResult](t, out).Items {
		if r.ChatID != fixture.JIDAlice {
			t.Errorf("--chat: hit in %s", r.ChatID)
		}
	}
	if code != 0 {
		t.Errorf("--chat exit %d", code)
	}
}

// A query that starts with a dash is given after --.
func TestSearchDashQuery(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	if code, _, errb := runCLI(t, "search", "--db-dir", fx.Dir, "--", "-x"); code != 0 || errb != "" {
		t.Errorf("exit %d stderr %q", code, errb)
	}
	if code, _, errb := runCLI(t, "search", "-x", "--db-dir", fx.Dir); code != 2 || strings.Contains(errb, "-x") {
		t.Errorf("without --: exit %d stderr %q", code, errb)
	}
}

func TestSearchText(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "--format", "text", "search", "e", "--db-dir", fx.Dir)
	if code != 0 || errb != "" || out == "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	for _, r := range out {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x202d || r == 0x202e || r == 0x2028 || r == 0x2029 {
			t.Fatalf("unescaped control rune %U in text output", r)
		}
	}
}

// Bad queries exit 2 with invalid_argument and never echo the query.
func TestSearchBadQueries(t *testing.T) {
	for name, q := range map[string]string{
		"empty":     "",
		"too long":  "Canary" + strings.Repeat("q", maxQueryBytes),
		"NUL":       "Canary\x00",
		"bad UTF-8": "Canary\xff",
	} {
		code, out, errb := runCLI(t, "search", q, "--db-dir", t.TempDir())
		if code != 2 || out != "" || !strings.Contains(errb, `"code":"invalid_argument"`) || strings.Contains(errb, "Canary") {
			t.Errorf("%s: exit %d out %q stderr %q", name, code, out, errb)
		}
	}
	// Exactly the cap and whitespace only are ordinary queries.
	fx := fixture.Build(t, fixture.Standard())
	for _, q := range []string{strings.Repeat("q", maxQueryBytes), " ", "\t"} {
		if code, _, errb := runCLI(t, "search", q, "--db-dir", fx.Dir); code != 0 {
			t.Errorf("%d-byte query: exit %d stderr %q", len(q), code, errb)
		}
	}
}

func TestSearchUnknownChat(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "search", "Canary", "--chat", "12125550199@s.whatsapp.net", "--db-dir", fx.Dir)
	if code != 6 || out != "" || strings.Contains(errb, "12125550199") || strings.Contains(errb, "Canary") {
		t.Errorf("exit %d out %q stderr %q", code, out, errb)
	}
}
