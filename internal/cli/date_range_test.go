package cli

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func checkInvalidRange(t *testing.T, args ...string) {
	t.Helper()
	// An invalid range must fail before trying to open any database.
	code, out, errb := runCLI(t, append(args, "--db-dir", t.TempDir())...)
	if code != 2 || out != "" || !strings.Contains(errb, `"code":"invalid_argument"`) ||
		!strings.Contains(errb, "--until is exclusive") || !strings.Contains(errb, "--since 2024-03-01 --until 2024-03-02") {
		t.Errorf("%v: exit %d, stderr %q", args, code, errb)
	}
}

func TestEmptyDateRanges(t *testing.T) {
	for _, cmd := range [][]string{
		{"messages", "pk:1"},
		{"search", "needle"},
		{"export-media", "pk:1", "--out", t.TempDir()},
	} {
		checkInvalidRange(t, append(cmd, "--since", "2024-04-05", "--until", "2024-04-05")...)
		checkInvalidRange(t, append(cmd, "--since", "2024-04-05", "--until", "2024-04-04")...)
	}
}

func TestDaysUntilBoundary(t *testing.T) {
	// Freeze the clock so the equal case catches a strictly-before check.
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().AddDate(0, 0, -7)
		for _, end := range []time.Time{start, start.Add(-time.Second)} {
			checkInvalidRange(t, "messages", "pk:1", "--days", "7", "--until", end.UTC().Format(time.RFC3339Nano))
		}
	})
}

func TestDateRangeHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"messages", "--help"}, {"search", "--help"}, {"export-media", "--help"}} {
		code, out, errb := runCLI(t, args...)
		if code != 0 || errb != "" || !strings.Contains(out, "--until is exclusive") ||
			!strings.Contains(out, "local midnight") || !strings.Contains(out, "UTC") {
			t.Errorf("%v: missing date range guidance", args)
		}
	}
}
