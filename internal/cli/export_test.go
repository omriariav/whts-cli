package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/snapshot"
	"github.com/omriariav/whts-cli/internal/store"
)

func TestExportChat(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	out := filepath.Join(t.TempDir(), "out") // the last part is created
	code, stdout, errb := runCLI(t, "export-media", fixture.JIDExport, "--out", out, "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.ExportResult](t, stdout)
	if env.Command != "export-media" || env.Count == 0 || !env.Complete || env.Truncated {
		t.Fatalf("envelope: %+v", env)
	}
	copied := 0
	for _, r := range env.Items {
		switch r.Status {
		case "copied", "exists":
			copied++
			if r.OutputPath == nil || !strings.HasPrefix(*r.OutputPath, out+string(filepath.Separator)) || r.SizeBytes == nil {
				t.Errorf("%s result: %+v", r.Status, r)
			}
		case "pending", "missing", "refused":
			if r.OutputPath != nil || r.SizeBytes != nil {
				t.Errorf("%s result with a path or size: %+v", r.Status, r)
			}
		default:
			t.Errorf("status %q", r.Status)
		}
	}
	if copied == 0 {
		t.Error("nothing copied")
	}
	// Run again: every copy now exists, nothing is overwritten or renamed.
	code, stdout, _ = runCLI(t, "export-media", fixture.JIDExport, "--out", out, "--db-dir", fx.Dir)
	again := decodeList[store.ExportResult](t, stdout)
	for i, r := range again.Items {
		if env.Items[i].OutputPath != nil && (r.Status != "exists" || *r.OutputPath != *env.Items[i].OutputPath) {
			t.Errorf("rerun %d: %+v, first run %+v", i, r, env.Items[i])
		}
	}
	if code != 0 {
		t.Errorf("rerun exit %d", code)
	}
}

func TestExportText(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	out := t.TempDir()
	code, stdout, errb := runCLI(t, "--format", "text", "export-media", fixture.JIDExport, "--out", out, "--db-dir", fx.Dir)
	if code != 0 || errb != "" || !strings.Contains(stdout, "copied   ") || !strings.Contains(stdout, " "+out+"/") {
		t.Fatalf("exit %d stderr %q\n%s", code, errb, stdout)
	}
	for _, r := range stdout {
		if (r < 0x20 && r != '\n') || r == 0x7f {
			t.Fatalf("raw control rune %U in text output", r)
		}
	}
}

// A range only applies to a chat: with a message id it is a usage error,
// not silently ignored.
func TestExportMessageIDRejectsRange(t *testing.T) {
	for _, flags := range [][]string{{"--days", "3"}, {"--since", "2026-01-01"}, {"--until", "2026-01-01"}} {
		args := append([]string{"export-media", "4211", "--out", t.TempDir(), "--db-dir", t.TempDir()}, flags...)
		code, out, errb := runCLI(t, args...)
		if code != 2 || out != "" || !strings.Contains(errb, `"code":"usage"`) || strings.Contains(errb, "4211") {
			t.Errorf("%v: exit %d out %q stderr %q", flags, code, out, errb)
		}
	}
}

func TestExportUnknownSelector(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	for _, sel := range []string{"99999999", "12125550199@s.whatsapp.net"} {
		code, out, errb := runCLI(t, "export-media", sel, "--out", t.TempDir(), "--db-dir", fx.Dir)
		if code != 6 || out != "" || !strings.Contains(errb, "no chat or message matches") || strings.Contains(errb, sel) {
			t.Errorf("%s: exit %d out %q stderr %q", sel, code, out, errb)
		}
	}
}

// Both WhatsApp application folders under the home are refused as --out,
// though neither is the --db-dir. Generated paths only.
func TestExportProtectedFolders(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	for _, rel := range protectedDirs {
		home := t.TempDir()
		dir := filepath.Join(home, rel)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		for _, out := range []string{dir, filepath.Join(dir, "new")} {
			var stdout, stderr bytes.Buffer
			code := Main(context.Background(), []string{"export-media", fixture.JIDExport, "--out", out, "--db-dir", fx.Dir}, &stdout, &stderr)
			if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), `"code":"invalid_argument"`) ||
				strings.Contains(stderr.String(), home) {
				t.Errorf("%s: exit %d stdout %q stderr %q", rel, code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(filepath.Join(dir, "new")); err == nil {
				t.Errorf("%s: a directory was created inside", rel)
			}
		}
	}
}

// The store joins ErrOutput with snapshot.ErrIO: the specific error wins,
// whatever the join order, and a cleanup failure still adds its notice.
func TestExportErrorPrecedence(t *testing.T) {
	cases := []struct {
		err  error
		code output.Code
		msg  string
	}{
		{errors.Join(snapshot.ErrIO, store.ErrOutput), output.CodeIO, "cannot write to the --out directory"},
		{errors.Join(store.ErrOutput, snapshot.ErrIO), output.CodeIO, "cannot write to the --out directory"},
		{errors.Join(snapshot.ErrIO, store.ErrDestination), output.CodeInvalidArgument, "cannot use the --out directory"},
		{store.ErrDestination, output.CodeInvalidArgument, "cannot use the --out directory"},
		{snapshot.ErrIO, output.CodeIO, "cannot read or copy the database"},
	}
	for _, c := range cases {
		e, notice := resolve(context.Background(), classify(c.err))
		if e.Code() != c.code || e.Message() != c.msg || notice {
			t.Errorf("%v: %s %q notice %v", c.err, e.Code(), e.Message(), notice)
		}
	}
	e, notice := resolve(context.Background(), classify(errors.Join(snapshot.ErrCleanup, snapshot.ErrIO, store.ErrOutput)))
	if e.Code() != output.CodeIO || e.Message() != "cannot write to the --out directory" || !notice {
		t.Errorf("with cleanup: %s %q notice %v", e.Code(), e.Message(), notice)
	}
	// An error the CLI made itself is never replaced by a sentinel.
	own := output.New(output.CodeUsage, "missing --out")
	if e, _ := resolve(context.Background(), classify(errors.Join(own, store.ErrOutput))); e != own {
		t.Errorf("own error replaced by %s", e.Code())
	}
}
