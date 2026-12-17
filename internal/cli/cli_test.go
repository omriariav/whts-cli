package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	// --db-dir keeps every test away from the real WhatsApp folder.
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
		{"doctor"}, {"chats"}, {"messages", "12025550100@s.whatsapp.net"}, {"search", "hello"},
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
	code, _, errb := runCLI(t, "--format", "text", "chats", "--db-dir", t.TempDir())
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

func TestInterspersedFlags(t *testing.T) {
	o := &options{}
	fs := newFlagSet("t")
	globalFlags(fs, o)
	maxFlag(fs, o)
	pos, err := parseInterspersed(fs, o, []string{"--max", "3", "a", "--format", "text", "b", "--", "--c", "-d"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pos, ",") != "a,b,--c,-d" || o.max != 3 || o.format.String() != "text" {
		t.Errorf("pos %v max %d format %v", pos, o.max, o.format)
	}
}
