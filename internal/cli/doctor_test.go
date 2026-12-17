package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

type doctorEnvelope struct {
	SchemaVersion int     `json:"schema_version"`
	Command       string  `json:"command"`
	Result        *report `json:"result"`
	Complete      bool    `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

type report struct {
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

func doctor(t *testing.T, dir string, extra ...string) (int, doctorEnvelope, string, string) {
	t.Helper()
	code, out, errb := runCLI(t, append([]string{"doctor", "--db-dir", dir}, extra...)...)
	var env doctorEnvelope
	if len(extra) == 0 {
		dec := json.NewDecoder(strings.NewReader(out))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&env); err != nil {
			t.Fatalf("stdout is not the documented envelope: %v\n%s", err, out)
		}
	}
	// stderr is metadata only: never the folder path.
	if strings.Contains(errb, dir) || strings.Contains(errb, filepath.Base(dir)) {
		t.Errorf("stderr mentions the folder: %q", errb)
	}
	return code, env, out, errb
}

func TestDoctorStandardFixture(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, env, _, errb := doctor(t, fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	r := env.Result
	if env.Command != "doctor" || !env.Complete || env.Error != nil || r == nil {
		t.Fatalf("envelope: %+v", env)
	}
	if !r.Access || !r.ChatStorage || !r.SchemaOK || r.Chats == nil || *r.Chats == 0 ||
		r.Messages == nil || *r.Messages == 0 || r.MissingRequired == nil || len(r.MissingRequired) != 0 {
		t.Errorf("report: %+v", r)
	}
}

func TestDoctorMissingFolderStillPrintsReport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "no-such-folder")
	code, env, _, errb := doctor(t, dir)
	if code != 3 || !strings.Contains(errb, `"code":"source_missing"`) {
		t.Errorf("exit %d stderr %q", code, errb)
	}
	if env.Result == nil || env.Result.Access || env.Complete || env.Error == nil || env.Error.Code != "source_missing" {
		t.Errorf("envelope: %+v", env)
	}
}

func TestDoctorSchemaNotRecognised(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard().WithoutTable(fixture.TMessage))
	code, env, _, errb := doctor(t, fx.Dir)
	if code != 4 || !strings.Contains(errb, `"code":"schema_unrecognised"`) {
		t.Errorf("exit %d stderr %q", code, errb)
	}
	r := env.Result
	if r == nil || r.SchemaOK || len(r.MissingRequired) == 0 || env.Error == nil || env.Error.Code != "schema_unrecognised" {
		t.Errorf("envelope: %+v", env)
	}
	if r != nil && r.Chats == nil {
		t.Error("chats count lost although its table exists")
	}
}

func TestDoctorBadLIDIsNotAnError(t *testing.T) {
	for _, mode := range []fixture.LIDMode{fixture.LIDNone, fixture.LIDMalformed, fixture.LIDNoTable} {
		spec := fixture.Standard()
		spec.LID = mode
		fx := fixture.Build(t, spec)
		code, env, _, errb := doctor(t, fx.Dir)
		if code != 0 || errb != "" || env.Result == nil || env.Result.LID == "ok" {
			t.Errorf("lid mode %d: exit %d stderr %q result %+v", mode, code, errb, env.Result)
		}
	}
}

// A ChatStorage.sqlite that is not a SQLite database at all is a format
// the tool does not recognise: exit 4.
func TestDoctorNotADatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fixture.MainName), []byte("invented, not a database\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, env, _, errb := doctor(t, dir)
	if code != 4 || !strings.Contains(errb, `"code":"schema_unrecognised"`) {
		t.Errorf("exit %d stderr %q", code, errb)
	}
	if env.Result == nil || env.Result.SchemaOK || env.Error == nil {
		t.Errorf("envelope: %+v", env)
	}
}

// Without --db-dir, doctor reads the default folder under the home
// directory. The test home is empty, so it reports the folder missing.
func TestDoctorDefaultFolderUnderHome(t *testing.T) {
	code, _, errb := runCLI(t, "doctor")
	if code != 3 || !strings.Contains(errb, `"code":"source_missing"`) || strings.Contains(errb, "Group Containers") {
		t.Errorf("exit %d stderr %q", code, errb)
	}
}

func TestDoctorText(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, _, out, errb := doctor(t, fx.Dir, "--format", "text")
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	for _, want := range []string{"access            yes\n", "schema_ok         yes\n", "chats             ", "has_store_id      "} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, fx.Dir) {
		t.Error("text report shows the folder path")
	}
}

func TestDoctorJSONL(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, _, out, _ := doctor(t, fx.Dir, "--format", "jsonl")
	var r report
	if code != 0 || strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &r) != nil || !r.SchemaOK {
		t.Errorf("exit %d out %q", code, out)
	}
}
