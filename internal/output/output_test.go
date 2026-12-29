package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"
)

type rec struct {
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

func (r rec) WriteText(l *Line) {
	l.Text(r.ID)
	if r.Text != nil {
		l.Body(*r.Text)
	} else {
		l.Body("")
	}
}

func strp(s string) *string { return &s }

type envelope struct {
	SchemaVersion int               `json:"schema_version"`
	Command       string            `json:"command"`
	Items         []json.RawMessage `json:"items"`
	Result        json.RawMessage   `json:"result"`
	Count         *int              `json:"count"`
	Truncated     *bool             `json:"truncated"`
	Complete      bool              `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func decode(t *testing.T, b []byte) envelope {
	t.Helper()
	var e envelope
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, b)
	}
	if dec.More() {
		t.Fatalf("trailing data after JSON document:\n%s", b)
	}
	return e
}

func TestJSONEnvelope(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSON, "chats", time.UTC)
	for _, r := range []rec{{"1", strp("<b>&</b>")}, {"2", nil}} {
		if err := w.Item(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(true); err != nil {
		t.Fatal(err)
	}
	e := decode(t, b.Bytes())
	if e.SchemaVersion != SchemaVersion || e.Command != "chats" || len(e.Items) != 2 ||
		*e.Count != 2 || !*e.Truncated || !e.Complete || e.Error != nil {
		t.Fatalf("unexpected envelope: %+v\n%s", e, b.String())
	}
	if !strings.Contains(b.String(), `"text":"<b>&</b>"`) {
		t.Errorf("HTML escaping not off:\n%s", b.String())
	}
	if !strings.Contains(b.String(), `"text":null`) {
		t.Errorf("null field omitted:\n%s", b.String())
	}
}

func TestJSONEmptyList(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSON, "chats", nil)
	if err := w.Close(false); err != nil {
		t.Fatal(err)
	}
	e := decode(t, b.Bytes())
	if e.Items == nil || len(e.Items) != 0 || *e.Count != 0 || !e.Complete {
		t.Fatalf("unexpected envelope for empty list: %s", b.String())
	}
}

func TestJSONAbortKeepsValidJSON(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSON, "messages", nil)
	_ = w.Item(rec{ID: "1"})
	if err := w.Abort(CodeSnapshotUnstable); err != nil {
		t.Fatal(err)
	}
	e := decode(t, b.Bytes())
	if e.Complete || e.Error == nil || e.Error.Code != "snapshot_unstable" || len(e.Items) != 1 {
		t.Fatalf("unexpected aborted envelope: %s", b.String())
	}
}

func TestAbortBeforeOutputWritesNothing(t *testing.T) {
	for _, f := range []Format{JSON, JSONL, Text} {
		var b bytes.Buffer
		if err := NewWriter(&b, f, "chats", nil).Abort(CodeNoAccess); err != nil {
			t.Fatal(err)
		}
		if b.Len() != 0 {
			t.Errorf("%v: wrote %q", f, b.String())
		}
	}
}

func TestJSONResultAndAbort(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSON, "doctor", nil)
	if err := w.Result(map[string]any{"schema_ok": false}); err != nil {
		t.Fatal(err)
	}
	if err := w.Abort(CodeSchemaUnrecognised); err != nil {
		t.Fatal(err)
	}
	e := decode(t, b.Bytes())
	if e.Result == nil || e.Items != nil || e.Count != nil || e.Complete || e.Error.Code != "schema_unrecognised" {
		t.Fatalf("unexpected doctor envelope: %s", b.String())
	}
	if err := w.Item(rec{}); err == nil {
		t.Error("Item after Abort did not fail")
	}
}

func TestJSONLines(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSONL, "messages", nil)
	for i := 0; i < 3; i++ {
		if err := w.Item(rec{ID: fmt.Sprint(i), Text: strp("line one\nline two")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %d:\n%s", len(lines), b.String())
	}
	for _, l := range lines {
		var r rec
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("line is not JSON: %q", l)
		}
	}
}

func TestInvalidUTF8BecomesReplacementInJSON(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, JSONL, "messages", nil)
	_ = w.Item(rec{ID: "1", Text: strp("ok\xffok")})
	_ = w.Close(false)
	// Go versions differ in whether U+FFFD is written raw or as \ufffd.
	var r rec
	if err := json.Unmarshal(b.Bytes(), &r); err != nil || r.Text == nil || *r.Text != "ok\ufffdok" {
		t.Errorf("invalid UTF-8 not replaced: %q", b.String())
	}
}

// countingWriter records how many bytes reached it.
type countingWriter struct{ n int }

func (c *countingWriter) Write(p []byte) (int, error) { c.n += len(p); return len(p), nil }

func TestJSONStreamsWithoutBufferingAll(t *testing.T) {
	cw := &countingWriter{}
	w := NewWriter(cw, JSON, "messages", nil)
	text := strings.Repeat("x", 1000)
	for i := 0; i < 1000; i++ {
		if err := w.Item(rec{ID: fmt.Sprint(i), Text: &text}); err != nil {
			t.Fatal(err)
		}
	}
	// About 1 MB was written; at most one buffer (64 KiB) may still be held.
	if cw.n < 1000*1000-64<<10 {
		t.Fatalf("only %d bytes reached the writer before Close: output is being held", cw.n)
	}
}

func TestTextFormat(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, Text, "messages", time.UTC)
	_ = w.Item(rec{ID: "a\tb\nc", Text: strp("first\nsecond \x1b[31mred\u202eevil")})
	_ = w.Close(false)
	want := "a\\tb\\nc  first\n    second \\x1b[31mred\\u202eevil\n"
	if b.String() != want {
		t.Errorf("got  %q\nwant %q", b.String(), want)
	}
}

func TestTextNeedsTextRecord(t *testing.T) {
	w := NewWriter(io.Discard, Text, "x", nil)
	if err := w.Item(struct{}{}); !errors.Is(err, ErrNoTextForm) {
		t.Fatalf("got %v", err)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

func TestBrokenPipeIsSticky(t *testing.T) {
	w := NewWriter(failingWriter{syscall.EPIPE}, JSONL, "chats", nil)
	err := w.Item(rec{ID: "1"})
	if !IsBrokenPipe(err) {
		t.Fatalf("want broken pipe, got %v", err)
	}
	if err2 := w.Close(false); !IsBrokenPipe(err2) {
		t.Fatalf("error not sticky: %v", err2)
	}
}

func TestSanitize(t *testing.T) {
	cases := []struct{ in, single, multi string }{
		{"plain", "plain", "plain"},
		{"שלום עולם", "שלום עולם", "שלום עולם"},
		{"emoji 👋🏽 ok", "emoji 👋🏽 ok", "emoji 👋🏽 ok"},
		{"rtl\u200fmark\u2066iso\u2069", "rtl\u200fmark\u2066iso\u2069", "rtl\u200fmark\u2066iso\u2069"},
		{"a\nb\tc", `a\nb\tc`, "a\nb\tc"},
		{"\x1b]0;title\x07", `\x1b]0;title\x07`, `\x1b]0;title\x07`},
		{"cr\rover", `cr\x0dover`, `cr\x0dover`},
		{"del\x7f", `del\x7f`, `del\x7f`},
		{"c1\u009b31m", `c1\u009b31m`, `c1\u009b31m`},
		{"lro\u202dx\u202ey", `lro\u202dx\u202ey`, `lro\u202dx\u202ey`},
		{"ls\u2028ps\u2029", `ls\u2028ps\u2029`, `ls\u2028ps\u2029`},
		{"bad\xff\xfe", `bad\xff\xfe`, `bad\xff\xfe`},
	}
	for _, c := range cases {
		if got := Sanitize(c.in); got != c.single {
			t.Errorf("Sanitize(%q) = %q, want %q", c.in, got, c.single)
		}
		if got := SanitizeMultiline(c.in); got != c.multi {
			t.Errorf("SanitizeMultiline(%q) = %q, want %q", c.in, got, c.multi)
		}
	}
}

const canary = "CANARY-12025550199@s.whatsapp.net /Users/example/secret.jpg"

func TestErrorNeverRendersCause(t *testing.T) {
	cause := fmt.Errorf("open %s: %w", canary, syscall.EACCES)
	e := Wrap(cause, CodeNoAccess, "cannot read the WhatsApp folder", Num("attempts", 3), Name("table", "ZWAMESSAGE"))
	if strings.Contains(e.Error(), "CANARY") {
		t.Fatalf("Error() leaks cause: %s", e.Error())
	}
	if !errors.Is(e, syscall.EACCES) {
		t.Error("cause not reachable with errors.Is")
	}
	for _, f := range []Format{JSON, JSONL, Text} {
		var b bytes.Buffer
		WriteError(&b, f, e)
		if strings.Contains(b.String(), "CANARY") {
			t.Fatalf("%v: stderr leaks cause: %s", f, b.String())
		}
		if !strings.Contains(b.String(), "no_access") || !strings.Contains(b.String(), "ZWAMESSAGE") {
			t.Errorf("%v: missing code or detail: %s", f, b.String())
		}
	}
}

func TestAsErrorHidesForeignErrors(t *testing.T) {
	e := AsError(errors.New(canary))
	if e.Code() != CodeInternal || strings.Contains(e.Error(), "CANARY") {
		t.Fatalf("got %v", e)
	}
	wrapped := fmt.Errorf("context: %w", New(CodeNotFound, "chat not found"))
	if AsError(wrapped).Code() != CodeNotFound {
		t.Error("wrapped *Error not found")
	}
}

func TestErrorJSONShape(t *testing.T) {
	var b bytes.Buffer
	WriteError(&b, JSON, New(CodeSchemaUnrecognised, "required tables are missing", Num("missing_required", 2)))
	var got map[string]map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	e := got["error"]
	if e["code"] != "schema_unrecognised" || e["exit_code"] != float64(4) || e["hint"] == "" {
		t.Errorf("unexpected error JSON: %s", b.String())
	}
	if d, ok := e["details"].(map[string]any); !ok || d["missing_required"] != float64(2) {
		t.Errorf("details: %s", b.String())
	}
}

// Inside a sandbox such as the guard, Full Disk Access does not help and
// would widen access for nothing, so the hint names the sandbox first. It is
// one line with no paths.
func TestNoAccessHint(t *testing.T) {
	h := New(CodeNoAccess, "cannot read the WhatsApp folder").Hint()
	guard, fda := strings.Index(h, "whatsapp-guard.sh"), strings.Index(h, "Full Disk Access")
	if guard < 0 || fda < 0 || guard > fda || !strings.Contains(h, "run whts outside it") {
		t.Errorf("hint %q: want the sandbox first, then Full Disk Access", h)
	}
	if strings.ContainsAny(h, "/\n~") {
		t.Errorf("hint %q has a path or a line break", h)
	}
}

func TestChatSelectorHints(t *testing.T) {
	for _, code := range []Code{CodeNotFound, CodeAmbiguous} {
		hint := New(code, "private-selector").Hint()
		if !strings.Contains(hint, "whts chats --name") || strings.Contains(hint, "private-selector") {
			t.Errorf("%s: expected a name lookup hint without the selector, got %q", code, hint)
		}
	}
}

func TestNotice(t *testing.T) {
	var b bytes.Buffer
	WriteNotice(&b, JSONL, Truncated(50))
	want := `{"notice":{"code":"truncated","message":"output stopped at --max; more items exist","details":{"max":50}}}` + "\n"
	if b.String() != want {
		t.Errorf("got %s", b.String())
	}
	b.Reset()
	WriteNotice(&b, Text, Truncated(50))
	if b.String() != "whts: notice: truncated: output stopped at --max; more items exist (max=50)\n" {
		t.Errorf("got %q", b.String())
	}
}

func TestExitCodes(t *testing.T) {
	want := map[Code]int{
		CodeInternal: 1, CodeIO: 1, CodeUsage: 2, CodeInvalidArgument: 2,
		CodeNoAccess: 3, CodeSourceMissing: 3, CodeSchemaUnrecognised: 4,
		CodeSnapshotUnstable: 5, CodeNotFound: 6, CodeAmbiguous: 6,
		CodeNotImplemented: 7, CodeInterrupted: 130, Code("no-such-code"): 1,
	}
	for c, n := range want {
		if got := c.ExitCode(); got != n {
			t.Errorf("%s: exit %d, want %d", c, got, n)
		}
	}
}

func TestClassifyJoinedCleanup(t *testing.T) {
	cleanup := New(CodeCleanupFailed, "cannot remove the private copy")
	access := Wrap(syscall.EACCES, CodeNoAccess, "cannot read the WhatsApp folder")

	e, notice := Classify(errors.Join(cleanup, fmt.Errorf("snapshot: %w", access)), nil).Report()
	if e.Code() != CodeNoAccess || !notice || e.ExitCode() != 3 {
		t.Errorf("joined: got %s notice=%v", e.Code(), notice)
	}
	e, notice = Classify(fmt.Errorf("wrapped: %w", cleanup), nil).Report()
	if e.Code() != CodeCleanupFailed || notice || e.ExitCode() != 1 {
		t.Errorf("alone: got %s notice=%v", e.Code(), notice)
	}
	// An unexpected error joined with a cleanup failure is internal + notice.
	e, notice = Classify(errors.Join(errors.New(canary), cleanup), nil).Report()
	if e.Code() != CodeInternal || !notice || strings.Contains(e.Error(), "CANARY") {
		t.Errorf("with foreign error: got %s notice=%v", e.Code(), notice)
	}
	e, notice = Classify(errors.New(canary), nil).Report()
	if e.Code() != CodeInternal || notice || strings.Contains(e.Error(), "CANARY") {
		t.Errorf("foreign: got %v", e)
	}
	var b bytes.Buffer
	WriteNotice(&b, Text, CleanupNotice)
	if !strings.Contains(b.String(), "cleanup_failed") {
		t.Errorf("notice: %q", b.String())
	}
}

var (
	errPlainCleanup = errors.New("plain cleanup sentinel")
	errPlainAccess  = errors.New("plain access sentinel")
)

func TestClassifyMapsSentinelNodes(t *testing.T) {
	mapErr := func(n error) *Error {
		// Node-level match, as Classify requires.
		if n == errPlainCleanup { //nolint:errorlint // see above
			return New(CodeCleanupFailed, "cannot remove the private copy")
		}
		if n == errPlainAccess { //nolint:errorlint // see above
			return New(CodeNoAccess, "cannot read the WhatsApp folder")
		}
		return nil
	}
	c := Classify(errors.Join(fmt.Errorf("copy: %w", errPlainAccess), errPlainCleanup), mapErr)
	e, notice := c.Report()
	if e.Code() != CodeNoAccess || !notice || c.Foreign {
		t.Errorf("got %s notice=%v foreign=%v", e.Code(), notice, c.Foreign)
	}
	// A join nested inside a wrapper is still split into its parts.
	c = Classify(fmt.Errorf("outer: %w", errors.Join(errPlainCleanup, errPlainAccess)), mapErr)
	if c.Primary == nil || c.Primary.Code() != CodeNoAccess || c.Cleanup == nil {
		t.Errorf("nested: %+v", c)
	}
}
