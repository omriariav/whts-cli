package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/omriariav/whts-cli/internal/output"
)

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	// Tests pass --db-dir. As a second guard, the default folder resolves
	// under an empty temporary home, never the real WhatsApp folder.
	t.Setenv("HOME", t.TempDir())
	code = Main(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestHelpAndVersionCarryDisclaimer(t *testing.T) {
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"help"}, {"--version"}, {"chats", "--help"}, {"help", "messages"},
		{"--format", "text", "--version"},
	} {
		code, out, errb := runCLI(t, args...)
		if code != 0 || errb != "" {
			t.Errorf("%v: exit %d stderr %q", args, code, errb)
		}
		if !strings.Contains(out, Disclaimer) {
			t.Errorf("%v: no disclaimer in:\n%s", args, out)
		}
	}
}

func TestMainHelpListsCommands(t *testing.T) {
	_, out, _ := runCLI(t, "--help")
	for _, c := range []string{"doctor", "chats", "messages", "search", "export-media"} {
		if !strings.Contains(out, "  "+c+" ") {
			t.Errorf("help lacks %s", c)
		}
	}
	if strings.Contains(out, "__") {
		t.Error("help lists a hidden command")
	}
}

func TestNotImplemented(t *testing.T) {
	for _, args := range [][]string{
		{"search", "hello"},
		{"export-media", "12025550100@s.whatsapp.net", "--out", "x"},
	} {
		args = append(args, "--db-dir", t.TempDir())
		code, out, errb := runCLI(t, args...)
		if code != 7 || out != "" {
			t.Errorf("%v: exit %d stdout %q", args, code, out)
		}
		var e struct {
			Error struct {
				Code     string `json:"code"`
				ExitCode int    `json:"exit_code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(errb), &e); err != nil || e.Error.Code != "not_implemented" || e.Error.ExitCode != 7 {
			t.Errorf("%v: stderr %q", args, errb)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		code string
	}{
		{nil, "usage"},
		{[]string{"nosuchcommand"}, "usage"},
		{[]string{"chats", "extra"}, "usage"},
		{[]string{"messages"}, "usage"},
		{[]string{"messages", "a", "b"}, "usage"},
		{[]string{"chats", "--nosuchflag"}, "usage"},
		{[]string{"chats", "--max", "-1"}, "invalid_argument"},
		{[]string{"chats", "--kind", "people"}, "invalid_argument"},
		{[]string{"chats", "-"}, "usage"},
		{[]string{"chats", "--=x"}, "usage"},
		{[]string{"chats", "--max", "ten"}, "invalid_argument"},
		{[]string{"chats", "--max"}, "invalid_argument"},
		{[]string{"--format", "yaml", "chats"}, "invalid_argument"},
		{[]string{"messages", "x", "--since", "last week"}, "invalid_argument"},
		{[]string{"messages", "x", "--since", "2026-01-02", "--until", "2026-01-01"}, "invalid_argument"},
		{[]string{"messages", "x", "--since", "2026-01-02", "--days", "3"}, "usage"},
		{[]string{"help", "nosuchcommand"}, "usage"},
	}
	for _, c := range cases {
		code, out, errb := runCLI(t, c.args...)
		if code != 2 || out != "" {
			t.Errorf("%v: exit %d stdout %q", c.args, code, out)
		}
		if !strings.Contains(errb, `"code":"`+c.code+`"`) {
			t.Errorf("%v: want code %s, stderr %q", c.args, c.code, errb)
		}
	}
}

func TestTextFormatErrors(t *testing.T) {
	code, _, errb := runCLI(t, "--format", "text", "search", "q", "--db-dir", t.TempDir())
	if code != 7 || !strings.HasPrefix(errb, "whts: not_implemented: ") {
		t.Errorf("exit %d stderr %q", code, errb)
	}
}

// Nothing the user typed may come back on stderr: not a chat name, a query,
// a flag name or a flag value.
func TestErrorsNeverEchoArguments(t *testing.T) {
	const c = "Canary12025550142"
	cases := [][]string{
		{c},
		{"help", c},
		{"chats", c},
		{"chats", "--" + c},
		{"chats", "--" + c + "=1"},
		{"--" + c, "chats"},
		{"chats", "--max", c},
		{"chats", "--kind", c, "--max", "x" + c},
		{"--format", c, "chats"},
		{"messages", c, "--since", c},
		{"messages", c, "--until", c},
		{"messages", c, "--days", c},
		{"messages", c, c},
		{"search", c, "--chat", c, "--db-dir", "/nonexistent/" + c},
		{"export-media", c, "--out", "/nonexistent/" + c, "--db-dir", "/nonexistent/" + c},
		{"--format", "text", "messages", c, "--max", c},
	}
	for _, args := range cases {
		_, out, errb := runCLI(t, args...)
		if strings.Contains(errb, c) || strings.Contains(out, c) {
			t.Errorf("%v: argument echoed:\nstdout %q\nstderr %q", args, out, errb)
		}
		if errb == "" {
			t.Errorf("%v: expected an error", args)
		}
	}
}

func parseFor(t *testing.T, args ...string) (*options, []string, error) {
	t.Helper()
	o := &options{}
	fs := newFlagSet("t")
	globalFlags(fs, o)
	maxFlag(fs, o)
	fs.Var(textValue{&o.chat, o}, "chat", "")
	pos, err := parseArgs(fs, o, args, false)
	return o, pos, err
}

func TestParseArgs(t *testing.T) {
	cases := []struct {
		args      []string
		pos, chat string
		max       int64
		format    string
	}{
		// Flags before, between and after positional arguments.
		{[]string{"--max", "3", "a", "--format", "text", "b"}, "a,b", "", 3, "text"},
		{[]string{"-max=4", "a", "--format=jsonl"}, "a", "", 4, "jsonl"},
		// "--" where a flag could start ends flag parsing.
		{[]string{"a", "--", "--max", "-d"}, "a,--max,-d", "", 0, "json"},
		// "--" as the value of a flag is only a value.
		{[]string{"--chat", "--", "x", "--max", "3"}, "x", "--", 3, "json"},
		{[]string{"--chat", "--", "--", "--max"}, "--max", "--", 0, "json"},
		// "-" alone is positional; so is anything after a terminator.
		{[]string{"-", "--max", "2"}, "-", "", 2, "json"},
		// A bool flag never takes the next argument as its value.
		{[]string{"--help", "a"}, "a", "", 0, "json"},
	}
	for _, c := range cases {
		o, pos, err := parseFor(t, c.args...)
		if err != nil {
			t.Errorf("%q: %v", c.args, err)
			continue
		}
		if strings.Join(pos, ",") != c.pos || o.chat != c.chat || o.max != c.max || o.format.String() != c.format {
			t.Errorf("%q: pos %q chat %q max %d format %v", c.args, pos, o.chat, o.max, o.format)
		}
	}
}

func TestStopAtPositional(t *testing.T) {
	o := &options{}
	fs := newFlagSet("t")
	globalFlags(fs, o)
	rest, err := parseArgs(fs, o, []string{"--format", "text", "chats", "--max", "3"}, true)
	if err != nil || strings.Join(rest, ",") != "chats,--max,3" || o.format.String() != "text" {
		t.Errorf("rest %q err %v format %v", rest, err, o.format)
	}
}

// An empty value usually means an unset shell variable. --db-dir "" must not
// fall back to the real WhatsApp folder.
func TestEmptyValuesRejected(t *testing.T) {
	for _, args := range [][]string{
		{"chats", "--db-dir", ""},
		{"chats", "--db-dir="},
		{"--db-dir", "", "chats"},
		{"search", "q", "--chat", "", "--db-dir", "x"},
		{"export-media", "c", "--out", "", "--db-dir", "x"},
		{"chats", "--kind", "", "--db-dir", "x"},
	} {
		code, _, errb := runCLI(t, args...)
		if code != 2 || !strings.Contains(errb, `"code":"invalid_argument"`) {
			t.Errorf("%q: exit %d stderr %q", args, code, errb)
		}
	}
}

func TestCountsMustBePositive(t *testing.T) {
	for _, args := range [][]string{
		{"chats", "--max", "0"},
		{"messages", "x", "--days", "0"},
		{"messages", "x", "--max=0"},
	} {
		code, _, errb := runCLI(t, args...)
		if code != 2 || !strings.Contains(errb, "at least 1") {
			t.Errorf("%q: exit %d stderr %q", args, code, errb)
		}
	}
	// Accepted: the run gets past parsing and fails on the empty folder.
	if code, _, _ := runCLI(t, "chats", "--max", "1", "--db-dir", t.TempDir()); code != 3 {
		t.Errorf("--max 1 rejected: exit %d", code)
	}
}

func TestExportMediaNeedsOut(t *testing.T) {
	code, _, errb := runCLI(t, "export-media", "c", "--db-dir", t.TempDir())
	if code != 2 || !strings.Contains(errb, "missing --out") {
		t.Errorf("exit %d stderr %q", code, errb)
	}
}

var (
	errTestCleanup = errors.New("test cleanup sentinel")
	errTestAccess  = errors.New("test access sentinel")
)

func withSentinels(t *testing.T) {
	t.Helper()
	saved := sentinels
	sentinels = []sentinel{
		{errTestCleanup, output.New(output.CodeCleanupFailed, "cannot remove the private copy")},
		{errTestAccess, output.New(output.CodeNoAccess, "cannot read the WhatsApp folder")},
	}
	t.Cleanup(func() { sentinels = saved })
}

func TestFinishCleanupAfterBrokenPipe(t *testing.T) {
	withSentinels(t)
	epipe := output.Wrap(syscall.EPIPE, output.CodeIO, "cannot write output")
	ctx := context.Background()

	var b bytes.Buffer
	if code := finish(ctx, output.JSON, epipe, &b); code != 0 || b.Len() != 0 {
		t.Errorf("plain broken pipe: exit %d stderr %q", code, b.String())
	}
	for _, cleanup := range []error{
		errTestCleanup, // a mapped sentinel
		output.New(output.CodeCleanupFailed, "cannot remove the private copy"),
	} {
		b.Reset()
		code := finish(ctx, output.JSON, errors.Join(epipe, fmt.Errorf("snapshot: %w", cleanup)), &b)
		if code != 1 || !strings.Contains(b.String(), `"code":"cleanup_failed"`) ||
			!strings.Contains(b.String(), "next whts run removes it") {
			t.Errorf("broken pipe + cleanup: exit %d stderr %q", code, b.String())
		}
	}
}

// A read that fails because a signal cancelled its query is interrupted,
// whatever error the driver returned.
func TestFinishAfterCancellationIsInterrupted(t *testing.T) {
	withSentinels(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{
		errors.New("driver: interrupted"),
		output.New(output.CodeIO, "cannot read or copy the database"),
		errors.Join(errors.New("driver: interrupted"), errTestCleanup),
	} {
		var b bytes.Buffer
		code := finish(ctx, output.JSONL, err, &b)
		if code != 130 || !strings.Contains(b.String(), `"code":"interrupted"`) {
			t.Errorf("%v: exit %d stderr %q", err, code, b.String())
		}
	}
}

// A signal during cleanup: the only error is the cleanup failure. The run
// is reported as interrupted and the cleanup notice must still follow.
func TestFinishInterruptedDuringCleanup(t *testing.T) {
	withSentinels(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{
		errTestCleanup,
		fmt.Errorf("snapshot: %w", errTestCleanup),
		output.New(output.CodeCleanupFailed, "cannot remove the private copy"),
	} {
		var b bytes.Buffer
		code := finish(ctx, output.JSONL, err, &b)
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		if code != 130 || len(lines) != 2 || !strings.Contains(lines[0], `"code":"interrupted"`) ||
			!strings.Contains(lines[1], `"notice":{"code":"cleanup_failed"`) {
			t.Errorf("%v: exit %d stderr %q", err, code, b.String())
		}
	}
}

func TestFinishJoinedSentinels(t *testing.T) {
	withSentinels(t)
	var b bytes.Buffer
	code := finish(context.Background(), output.JSONL, errors.Join(errTestAccess, errTestCleanup), &b)
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if code != 3 || len(lines) != 2 || !strings.Contains(lines[0], `"code":"no_access"`) ||
		!strings.Contains(lines[1], `"notice":{"code":"cleanup_failed"`) {
		t.Errorf("exit %d stderr %q", code, b.String())
	}
	b.Reset()
	code = finish(context.Background(), output.JSONL, errors.Join(errors.New("Canary"), errTestCleanup), &b)
	if code != 1 || !strings.Contains(b.String(), `"code":"internal"`) ||
		!strings.Contains(b.String(), `"notice":{"code":"cleanup_failed"`) || strings.Contains(b.String(), "Canary") {
		t.Errorf("unknown + cleanup: exit %d stderr %q", code, b.String())
	}
}
