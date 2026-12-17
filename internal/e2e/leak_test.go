package e2e

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func TestFindLeak(t *testing.T) {
	secrets := []string{"Alice Example", "12125550101@s.whatsapp.net", "ctl \x1b[31m red", "שלום עולם"}
	leaks := map[string]string{
		"raw":            "failed to read chat Alice Example",
		"lower-cased":    "chat alice example failed",
		"go-quoted":      fmt.Sprintf("chat %q", "Alice Example"),
		"json":           `{"error":"ctl \u001b[31m red"}`,
		"go-quoted ctl":  fmt.Sprintf("%q", "ctl \x1b[31m red"),
		"jid":            "no such chat 12125550101@s.whatsapp.net",
		"hebrew":         "שלום עולם was here",
		"inside a line":  "x\nyAlice Examplez\n",
		"upper in word":  "ALICE EXAMPLE",
		"stderr trailer": strings.Repeat("ok\n", 100) + "12125550101@s.whatsapp.net\n",
	}
	for name, text := range leaks {
		if FindLeak(secrets, text) == "" {
			t.Errorf("%s: leak not detected in %q", name, text)
		}
	}
	for name, text := range map[string]string{
		"empty":    "",
		"metadata": "doctor: 8 chats, 40 messages, snapshot ok in 12ms",
		"near":     "Alice Exam ple, 1212555010",
	} {
		if hit := FindLeak(secrets, text); hit != "" {
			t.Errorf("%s: false positive: %s", name, hit)
		}
	}
	if FindLeak([]string{"", ""}, "anything") != "" {
		t.Error("empty secrets must be ignored")
	}
}

type verbose struct{ inner string }

func (v verbose) Error() string { return "operation failed" }

func TestAssertErrNoLeak(t *testing.T) {
	secrets := []string{"Alice Example"}
	ok := runRecorded(func(tb testing.TB) {
		AssertErrNoLeak(tb, secrets, nil)
		AssertErrNoLeak(tb, secrets, errors.New("snapshot failed: access denied; grant Full Disk Access"))
		AssertErrNoLeak(tb, secrets, fmt.Errorf("open: %w", errors.New("no such table")))
	})
	if ok.failed {
		t.Fatal("clean errors were flagged")
	}
	for name, err := range map[string]error{
		"direct":   errors.New("chat Alice Example not found"),
		"wrapped":  fmt.Errorf("outer: %w", errors.New("inner Alice Example")),
		"%+v only": verbose{inner: "Alice Example"}, // %+v prints the struct field
		"joined":   errors.Join(errors.New("fine"), errors.New("Alice Example")),
	} {
		if rec := runRecorded(func(tb testing.TB) { AssertErrNoLeak(tb, secrets, err) }); !rec.failed {
			t.Errorf("%s: leak in error not detected", name)
		}
	}
}

func TestFixtureSecretsAreDetected(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	secrets := f.Secrets()
	if len(secrets) < 50 {
		t.Fatalf("only %d secrets", len(secrets))
	}
	// Every secret is detected on its own, in every spelling the helper knows.
	for i, s := range secrets {
		if FindLeak(secrets, "prefix "+s+" suffix") == "" {
			t.Errorf("secret #%d (%d bytes) not detected on its own", i, len(s))
		}
	}
	// A typical metadata-only line is clean.
	line := fmt.Sprintf("doctor: %d chats, schema ok, wal=%v", len(f.Spec.Chats), true)
	AssertNoLeak(t, secrets, "stderr", line)
	// A media file name is a secret too, not just the path.
	if FindLeak(secrets, "cannot open photo-one.jpg") == "" {
		t.Error("bare media file name not treated as secret")
	}
}
