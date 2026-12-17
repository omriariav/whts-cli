package e2e

// End-to-end tests of `whts doctor` against generated fixtures. Every run also
// proves the hard rules that apply to any command: the source folder is
// byte-identical with unchanged mtimes afterwards, nothing private reaches stderr
// (or stdout, which doctor keeps free of content), and nothing is left in HOME, the
// working directory or TMPDIR.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

type doctorResult struct {
	Access          bool     `json:"access"`
	ChatStorage     bool     `json:"chat_storage"`
	LID             string   `json:"lid"`
	SchemaOK        bool     `json:"schema_ok"`
	MissingRequired []string `json:"missing_required"`
	MissingOptional []string `json:"missing_optional"`
	Chats           *int64   `json:"chats"`
	Messages        *int64   `json:"messages"`
	HasStoreID      bool     `json:"has_store_id"`
}

type envelope struct {
	SchemaVersion int           `json:"schema_version"`
	Command       string        `json:"command"`
	Result        *doctorResult `json:"result"`
	Complete      bool          `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

var errLine = regexp.MustCompile(`"error":\{"code":"([a-z_]+)"`)

// errCode returns the error code on stderr (json or jsonl format), or "".
func errCode(stderr string) string {
	if m := errLine.FindStringSubmatch(stderr); m != nil {
		return m[1]
	}
	return ""
}

// checked runs the tool against folder f and applies the proofs every command must
// pass. The tool is given only the arguments in args (callers add --db-dir).
func checked(t *testing.T, f *fixture.Fixture, args ...string) Result {
	t.Helper()
	env := newEnv(t)
	before := Record(t, f.Dir)
	res := env.run(t, args...)
	AssertSame(t, f.Dir, before)
	env.assertQuiet(t)
	secrets := f.Secrets()
	AssertNoLeak(t, secrets, "stderr", res.Stderr)
	return res
}

func doctor(t *testing.T, f *fixture.Fixture, format string, extra ...string) Result {
	t.Helper()
	args := append([]string{"--format", format, "--db-dir", f.Dir, "doctor"}, extra...)
	res := checked(t, f, args...)
	// doctor reports states and counts only: no identifier or content on stdout either.
	AssertNoLeak(t, f.Secrets(), "stdout", res.Stdout)
	return res
}

func parseEnvelope(t *testing.T, stdout string) envelope {
	t.Helper()
	var e envelope
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields() // the contract lists every field
	if err := dec.Decode(&e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one JSON value:\n%s", stdout)
	}
	return e
}

func totals(s fixture.Spec) (chats, messages int64) {
	for _, c := range s.Chats {
		chats++
		messages += int64(len(c.Messages))
	}
	return
}

func has(list []string, want string) bool {
	for _, v := range list {
		if strings.Contains(v, want) {
			return true
		}
	}
	return false
}

type docCase struct {
	name string
	spec func() fixture.Spec
	exit int
	code string // error code on stderr, "" for success
	want func(t *testing.T, s fixture.Spec, r doctorResult)
}

func okStandard(t *testing.T, s fixture.Spec, r doctorResult) {
	t.Helper()
	chats, msgs := totals(s)
	if !r.Access || !r.ChatStorage || !r.SchemaOK {
		t.Errorf("access/chat_storage/schema_ok = %v/%v/%v", r.Access, r.ChatStorage, r.SchemaOK)
	}
	if r.Chats == nil || *r.Chats != chats || r.Messages == nil || *r.Messages != msgs {
		t.Errorf("counts = %v/%v, want %d/%d", ptr(r.Chats), ptr(r.Messages), chats, msgs)
	}
	if len(r.MissingRequired) != 0 {
		t.Errorf("missing_required = %v", r.MissingRequired)
	}
}

func ptr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func docCases() []docCase {
	std := fixture.Standard
	with := func(f func(*fixture.Spec)) func() fixture.Spec {
		return func() fixture.Spec { s := std(); f(&s); return s }
	}
	return []docCase{
		{name: "standard, clean close", spec: std, want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			if r.LID != "ok" || !r.HasStoreID || len(r.MissingOptional) != 0 {
				t.Errorf("lid=%q has_store_id=%v missing_optional=%v", r.LID, r.HasStoreID, r.MissingOptional)
			}
		}},
		{name: "uncheckpointed WAL is included in the counts", spec: with(func(s *fixture.Spec) { s.WAL = fixture.WALUncheckpointed }), want: okStandard},
		{name: "no LID.sqlite", spec: with(func(s *fixture.Spec) { s.LID = fixture.LIDNone }), want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			if r.LID != "absent" {
				t.Errorf("lid = %q", r.LID)
			}
		}},
		{name: "malformed LID.sqlite is never fatal", spec: with(func(s *fixture.Spec) { s.LID = fixture.LIDMalformed }), want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			if r.LID != "unrecognised" && r.LID != "unreadable" {
				t.Errorf("lid = %q", r.LID)
			}
		}},
		{name: "LID.sqlite without its table", spec: with(func(s *fixture.Spec) { s.LID = fixture.LIDNoTable }), want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			if r.LID != "unrecognised" {
				t.Errorf("lid = %q", r.LID)
			}
		}},
		{name: "LID.sqlite with other columns", spec: with(func(s *fixture.Spec) { s.LID = fixture.LIDBadSchema }), want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			if r.LID != "unrecognised" {
				t.Errorf("lid = %q", r.LID)
			}
		}},
		{name: "optional tables and columns missing", spec: with(func(s *fixture.Spec) {
			*s = s.WithoutTable(fixture.TMedia, fixture.TMember, fixture.TPushName, fixture.TMetadata).
				WithoutColumn(fixture.TMessage, "ZMESSAGETYPE").WithoutColumn(fixture.TMessage, "ZSTANZAID")
		}), want: func(t *testing.T, s fixture.Spec, r doctorResult) {
			okStandard(t, s, r)
			for _, w := range []string{"ZWAMEDIAITEM", "ZWAGROUPMEMBER", "ZWAPROFILEPUSHNAME", "ZWAMESSAGE.ZMESSAGETYPE", "ZWAMESSAGE.ZSTANZAID"} {
				if !has(r.MissingOptional, w) {
					t.Errorf("missing_optional lacks %s: %v", w, r.MissingOptional)
				}
			}
			if r.HasStoreID {
				t.Error("has_store_id true without Z_METADATA")
			}
		}},
		{name: "required table missing", spec: with(func(s *fixture.Spec) { *s = s.WithoutTable(fixture.TMessage) }),
			exit: 4, code: "schema_unrecognised", want: func(t *testing.T, s fixture.Spec, r doctorResult) {
				if r.SchemaOK || !has(r.MissingRequired, "ZWAMESSAGE") {
					t.Errorf("schema_ok=%v missing_required=%v", r.SchemaOK, r.MissingRequired)
				}
				if r.Messages != nil {
					t.Errorf("messages = %v, want null when the table is missing", *r.Messages)
				}
				if chats, _ := totals(s); r.Chats == nil || *r.Chats != chats {
					t.Errorf("chats = %v: independent counts are still reported", ptr(r.Chats))
				}
			}},
		{name: "required column missing", spec: with(func(s *fixture.Spec) { *s = s.WithoutColumn(fixture.TChat, "ZPARTNERNAME") }),
			exit: 4, code: "schema_unrecognised", want: func(t *testing.T, s fixture.Spec, r doctorResult) {
				if r.SchemaOK || !has(r.MissingRequired, "ZWACHATSESSION.ZPARTNERNAME") {
					t.Errorf("schema_ok=%v missing_required=%v", r.SchemaOK, r.MissingRequired)
				}
			}},
		{name: "large chat", spec: func() fixture.Spec { return fixture.Large(5000) }, want: okStandard},
	}
}

func TestDoctorJSON(t *testing.T) {
	for _, c := range docCases() {
		t.Run(c.name, func(t *testing.T) {
			spec := c.spec()
			f := fixture.Build(t, spec)
			res := doctor(t, f, "json")
			if res.Exit != c.exit {
				t.Fatalf("exit = %d, want %d\nstderr: %s", res.Exit, c.exit, res.Stderr)
			}
			if got := errCode(res.Stderr); got != c.code {
				t.Fatalf("error code = %q, want %q", got, c.code)
			}
			if c.code == "" && res.Stderr != "" {
				t.Fatalf("stderr on success: %q", res.Stderr)
			}
			e := parseEnvelope(t, res.Stdout)
			if e.SchemaVersion != 1 || e.Command != "doctor" || e.Result == nil {
				t.Fatalf("envelope = %+v", e)
			}
			if wantComplete := c.code == ""; e.Complete != wantComplete || (e.Error != nil) == wantComplete {
				t.Fatalf("complete=%v error=%v for exit %d", e.Complete, e.Error, res.Exit)
			}
			if e.Error != nil && e.Error.Code != c.code {
				t.Fatalf("stdout error code = %q", e.Error.Code)
			}
			if e.Result.MissingRequired == nil || e.Result.MissingOptional == nil {
				t.Fatal("missing_* must be arrays, never null")
			}
			c.want(t, spec, *e.Result)
		})
	}
}

// The other formats carry the same result; exit codes do not depend on the format.
func TestDoctorOtherFormats(t *testing.T) {
	for _, c := range docCases()[:2] {
		for _, format := range []string{"jsonl", "text"} {
			t.Run(c.name+"/"+format, func(t *testing.T) {
				spec := c.spec()
				res := doctor(t, fixture.Build(t, spec), format)
				if res.Exit != 0 || res.Stderr != "" {
					t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
				}
				if format == "text" {
					if strings.TrimSpace(res.Stdout) == "" {
						t.Fatal("empty text report")
					}
					return
				}
				lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
				if len(lines) != 1 {
					t.Fatalf("jsonl doctor prints one line, got %d", len(lines))
				}
				var r doctorResult
				dec := json.NewDecoder(bytes.NewReader([]byte(lines[0])))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&r); err != nil {
					t.Fatal(err)
				}
				c.want(t, spec, r)
			})
		}
	}
}

// A read-only copy of the folder (files 0444, directories 0555) must work as well:
// nothing may need write access to the source, not even for a lock file.
func TestDoctorOnReadOnlyFolder(t *testing.T) {
	for _, wal := range []fixture.WALMode{fixture.WALClean, fixture.WALUncheckpointed} {
		t.Run(map[fixture.WALMode]string{fixture.WALClean: "clean", fixture.WALUncheckpointed: "wal"}[wal], func(t *testing.T) {
			spec := fixture.Standard()
			spec.WAL = wal
			f := fixture.Build(t, spec)
			ReadOnlyTree(t, f.Dir)
			res := doctor(t, f, "json")
			if res.Exit != 0 {
				t.Fatalf("exit %d, stderr %s", res.Exit, res.Stderr)
			}
			okStandard(t, spec, *parseEnvelope(t, res.Stdout).Result)
		})
	}
}

func TestDoctorSourceProblems(t *testing.T) {
	t.Run("folder does not exist", func(t *testing.T) {
		env := newEnv(t)
		gone := filepath.Join(env.Work, "no-such-folder")
		res := env.run(t, "--db-dir", gone, "doctor")
		if res.Exit != 3 || errCode(res.Stderr) == "" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		env.assertQuiet(t)
		if e := parseEnvelope(t, res.Stdout); e.Result == nil || e.Result.Access || e.Complete {
			t.Fatalf("report = %+v", e)
		}
	})
	t.Run("folder without ChatStorage.sqlite", func(t *testing.T) {
		env := newEnv(t)
		empty := filepath.Join(env.Work, "empty")
		if err := os.Mkdir(empty, 0o755); err != nil {
			t.Fatal(err)
		}
		res := env.run(t, "--db-dir", empty, "doctor")
		if res.Exit != 3 {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		if e := parseEnvelope(t, res.Stdout); e.Result == nil || e.Result.ChatStorage {
			t.Fatalf("report = %+v", e)
		}
		env.assertNoSnapshots(t)
	})
	t.Run("database not readable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root: permissions do not stop reads")
		}
		f := fixture.Build(t, fixture.Standard())
		env := newEnv(t)
		before := Record(t, f.Dir) // Record hashes content, so it runs while the file is readable
		if err := os.Chmod(f.MainPath(), 0); err != nil {
			t.Fatal(err)
		}
		res := env.run(t, "--format", "json", "--db-dir", f.Dir, "doctor")
		if err := os.Chmod(f.MainPath(), 0o600); err != nil {
			t.Fatal(err)
		}
		AssertSame(t, f.Dir, before) // the mode is back, so any other change shows
		env.assertQuiet(t)
		AssertNoLeak(t, f.Secrets(), "stderr", res.Stderr)
		AssertNoLeak(t, f.Secrets(), "stdout", res.Stdout)
		if res.Exit != 3 || errCode(res.Stderr) != "no_access" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		// The Full Disk Access hint is the whole point of this error.
		if !strings.Contains(res.Stderr, "Full Disk Access") {
			t.Errorf("no Full Disk Access hint: %s", res.Stderr)
		}
	})
	t.Run("not a database", func(t *testing.T) {
		f := fixture.Build(t, fixture.Standard())
		if err := os.WriteFile(f.MainPath(), []byte(strings.Repeat("not a database at all\n", 500)), 0o644); err != nil {
			t.Fatal(err)
		}
		res := doctor(t, f, "json")
		// Pinned by the lead: schema_unrecognised, exit 4; never 0 or 1.
		if res.Exit != 4 || errCode(res.Stderr) != "schema_unrecognised" {
			t.Fatalf("a file that is not a database: exit %d, code %q, want 4 schema_unrecognised", res.Exit, errCode(res.Stderr))
		}
	})
}

// No error or notice may echo an argument: a bad chat name or an unknown flag is
// "invalid argument", never the text itself.
func TestArgumentsAreNeverEchoed(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	for _, secret := range []string{fixture.JIDAlice, "Alice Example", "alice-hello-7a21", "Media/alice-9c4/photo-one.jpg"} {
		for _, format := range []string{"json", "jsonl", "text"} {
			cases := map[string][]string{
				"stray argument":      {"--format", format, "--db-dir", f.Dir, "doctor", secret},
				"unknown flag":        {"--format", format, "--db-dir", f.Dir, "doctor", "--" + strings.ReplaceAll(secret, " ", "-")},
				"unknown flag, value": {"--format", format, "--db-dir", f.Dir, "doctor", "--chat=" + secret},
				"unknown command":     {"--format", format, "--db-dir", f.Dir, secret},
				"bad format":          {"--format", secret, "--db-dir", f.Dir, "doctor"},
				"bad global flag":     {"--format", format, "--" + strings.ReplaceAll(secret, " ", "-"), "doctor"},
				"extra arguments":     {"--format", format, "--db-dir", f.Dir, "messages", secret, secret},
			}
			for name, args := range cases {
				res := checked(t, f, args...)
				if res.Exit == 0 {
					t.Errorf("%s/%s: exit 0 for a bad command line", name, format)
				}
				AssertNoLeak(t, f.Secrets(), "stdout", res.Stdout)
			}
		}
	}
}

// Rule 6: the disclaimer is part of every help text.
func TestHelpStatesNotAffiliated(t *testing.T) {
	env := newEnv(t)
	disclaimer := regexp.MustCompile(`(?i)not\s+affiliated\s+with[^.]*whatsapp`)
	for _, args := range [][]string{{"--help"}, {"help"}, {"help", "doctor"}, {"doctor", "--help"}, {"help", "messages"}, {"chats", "--help"}} {
		res := env.run(t, args...)
		if res.Exit != 0 {
			t.Errorf("%v: exit %d, stderr %q", args, res.Exit, res.Stderr)
			continue
		}
		if !disclaimer.MatchString(res.Stdout) {
			t.Errorf("%v: no 'not affiliated with WhatsApp' statement in the help", args)
		}
	}
	if res := env.run(t, "--version"); res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		t.Errorf("--version: exit %d, stdout %q", res.Exit, res.Stdout)
	}
	env.assertQuiet(t)
}
