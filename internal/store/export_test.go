package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/media"
)

func export(t *testing.T, s *Store, selector, out string, f ExportFilter) []ExportResult {
	t.Helper()
	var results []ExportResult
	err := s.ExportMedia(t.Context(), selector, out, f, func(r ExportResult) error {
		results = append(results, r)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func TestExportByChatAndMessage(t *testing.T) {
	out := filepath.Join(t.TempDir(), "copies")
	readFixture(t, fixture.Standard(), func(s *Store) {
		got := export(t, s, fixture.JIDAlice, out, ExportFilter{})
		if len(got) != 3 || got[0].Status != media.Copied || got[1].Status != media.Missing || got[2].Status != media.Pending {
			t.Fatal("unexpected attachment count or order")
		}
		if got[0].MessageID != "3" || got[0].ChatID != fixture.JIDAlice || !value(got[0].OutputPath, filepath.Join(out, "photo-one.jpg")) {
			t.Fatal("wrong export selection")
		}
		path := *got[0].OutputPath
		data, err := os.ReadFile(path)
		if err != nil || !value(got[0].SizeBytes, int64(len(data))) || string(data) != "invented media bytes for photo-one.jpg" {
			t.Fatal("wrong copy or size")
		}
		for _, r := range got[1:] {
			if r.SizeBytes != nil || r.OutputPath != nil {
				t.Fatal("non-copy returned path or size")
			}
		}
		single := export(t, s, "3", out, ExportFilter{})
		if len(single) != 1 || single[0].Status != media.Exists || !value(single[0].OutputPath, path) || !value(single[0].SizeBytes, int64(len(data))) {
			t.Fatal("repeated export")
		}
		filtered := export(t, s, "pk:1", out, ExportFilter{Since: fixture.At(2 * time.Minute), Until: fixture.At(3 * time.Minute)})
		if len(filtered) != 1 || filtered[0].MessageID != "3" {
			t.Fatal("date range")
		}
		if len(export(t, s, "1", out, ExportFilter{})) != 0 || len(export(t, s, fixture.JIDGroup, out, ExportFilter{})) != 0 || len(export(t, s, fixture.JIDAlice, out, ExportFilter{Until: fixture.At(time.Minute)})) != 0 {
			t.Fatal("nonempty text-only export")
		}
	})
}

func TestExportUnknownAndUnsafeDestination(t *testing.T) {
	base := t.TempDir()
	f := fixture.Build(t, fixture.Standard())
	tempRoot(t)
	out := filepath.Join(base, "copies")
	alias := filepath.Join(base, "inside")
	if err := os.Symlink(f.MediaRoot(), alias); err != nil {
		t.Fatal(err)
	}
	before := e2e.Record(t, f.Dir)
	never := func(ExportResult) error { t.Fatal("unexpected result"); return nil }
	err := With(t.Context(), f.Dir, func(s *Store) error {
		for _, selector := range []string{"999999", "unknown", "pk:999999", strings.Repeat("9", 24)} {
			err := s.ExportMedia(t.Context(), selector, out, ExportFilter{}, never)
			if !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), selector) {
				t.Fatal("unknown selector")
			}
		}
		if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("invalid selector created directory")
		}
		for _, target := range []string{f.Dir, alias, filepath.Join(alias, "new"), filepath.Join(out, "child"), f.MainPath()} {
			err := s.ExportMedia(t.Context(), "3", target, ExportFilter{}, never)
			if !errors.Is(err, ErrDestination) || strings.Contains(err.Error(), target) {
				t.Fatal("invalid target")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e2e.AssertSame(t, f.Dir, before)
}

func TestExportHostilePaths(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	out := t.TempDir()
	tempRoot(t)
	before := e2e.Record(t, f.Dir)
	outside := e2e.Record(t, f.OutsideDir)
	err := With(t.Context(), f.Dir, func(s *Store) error {
		results := export(t, s, fixture.JIDMallory, out, ExportFilter{})
		counts := map[string]int{}
		for _, r := range results {
			counts[r.Status]++
			if r.Status != media.Copied && (r.OutputPath != nil || r.SizeBytes != nil) {
				t.Fatal("unsafe result carried output data")
			}
		}
		if counts[media.Copied] != 1 || counts[media.Refused] != 7 || counts[media.Pending] != 2 {
			t.Fatal(counts)
		}
		b, err := json.Marshal(results)
		if err != nil || strings.Contains(string(b), f.OutsideFile()) || strings.Contains(string(b), f.Dir) {
			t.Fatal("source path disclosed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e2e.AssertSame(t, f.Dir, before)
	e2e.AssertSame(t, f.OutsideDir, outside)
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) != 1 || entries[0].Name() != "dots..ok.jpg" {
		t.Fatal("unexpected output")
	}
}

func TestExportStops(t *testing.T) {
	for _, stop := range []bool{false, true} {
		out := t.TempDir()
		readFixture(t, fixture.Standard(), func(s *Store) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			n := 0
			err := s.ExportMedia(ctx, fixture.JIDAlice, out, ExportFilter{}, func(ExportResult) error {
				n++
				if stop {
					cancel()
					return nil
				}
				return syscall.EPIPE
			})
			var want error = syscall.EPIPE
			if stop {
				want = context.Canceled
			}
			if n != 1 || !errors.Is(err, want) {
				t.Fatalf("calls %d, %v", n, err)
			}
		})
	}
}

func TestExportOptionalMediaSchema(t *testing.T) {
	spec := fixture.Standard()
	out := t.TempDir()
	for _, tc := range []fixture.Spec{
		spec.WithoutTable(fixture.TMedia),
		spec.WithoutColumn(fixture.TMessage, "ZMEDIAITEM"),
		spec.WithoutColumn(fixture.TMedia, "Z_PK"),
	} {
		readFixture(t, tc, func(s *Store) {
			if len(export(t, s, "3", out, ExportFilter{})) != 0 {
				t.Fatal("unexpected attachment without media join")
			}
		})
	}
	readFixture(t, spec.WithoutColumn(fixture.TMedia, "ZMEDIALOCALPATH"), func(s *Store) {
		r := export(t, s, "3", out, ExportFilter{})
		if len(r) != 1 || r[0].Status != media.Pending {
			t.Fatal("expected pending")
		}
	})
}

func TestExportRelativeAndSanitized(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	name := "sub/..-photo\u202e\n.jpg"
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{{Media: &fixture.Media{Path: &name, File: fixture.FileRegular}}}}}}
	readFixture(t, spec, func(s *Store) {
		results := export(t, s, "1", "./photos", ExportFilter{})
		if len(results) != 1 || !value(results[0].OutputPath, "./photos/_-photo.jpg") {
			t.Fatal("unsafe or non-relative output path")
		}
	})
}

func TestExportProtectsAdditionalDirectories(t *testing.T) {
	other := fixture.Build(t, fixture.Standard())
	second := t.TempDir()
	base := t.TempDir()
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(other.MediaRoot(), alias); err != nil {
		t.Fatal(err)
	}
	before := e2e.Record(t, other.Dir)
	filter := ExportFilter{ProtectedDirs: []string{filepath.Join(base, "absent"), second, other.Dir}}
	readFixture(t, fixture.Standard(), func(s *Store) {
		for _, out := range []string{other.Dir, other.MediaRoot(), alias, filepath.Join(alias, "new"), second, filepath.Join(second, "new")} {
			err := s.ExportMedia(t.Context(), "3", out, filter, func(ExportResult) error { t.Fatal("wrote to protected folder"); return nil })
			if !errors.Is(err, ErrDestination) {
				t.Fatal("unprotected destination")
			}
		}
		r := export(t, s, "3", filepath.Join(base, "safe"), filter)
		if len(r) != 1 || r[0].Status != media.Copied {
			t.Fatal("missing optional root blocked safe export")
		}
	})
	e2e.AssertSame(t, other.Dir, before)
	entries, err := os.ReadDir(second)
	if err != nil || len(entries) != 0 {
		t.Fatal("created a directory in the second protected root")
	}
}

func TestExportOutputError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can bypass permissions")
	}
	out := t.TempDir()
	if err := os.Chmod(out, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(out, 0700) })
	readFixture(t, fixture.Standard(), func(s *Store) {
		err := s.ExportMedia(t.Context(), "3", out, ExportFilter{}, func(ExportResult) error { t.Fatal("unexpected result"); return nil })
		if !errors.Is(err, ErrOutput) || err.Error() != "cannot write to the --out directory" {
			t.Fatalf("output error: %v", err)
		}
	})
}
