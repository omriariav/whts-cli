package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

var t0 = time.Date(2024, 3, 1, 9, 0, 0, 123456789, time.UTC)

// small makes a tree with a nested file, an empty dir and a symlink, all with a
// fixed mtime so that tests can restore it after changing something else.
func small(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ChatStorage.sqlite", "main database bytes")
	write("ChatStorage.sqlite-wal", "wal bytes")
	write("Message/Media/a/one.jpg", "image one")
	if err := os.MkdirAll(filepath.Join(root, "Empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ChatStorage.sqlite", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	// Fix every mtime (files and dirs, deepest first).
	var paths []string
	_ = filepath.WalkDir(root, func(p string, _ os.DirEntry, _ error) error { paths = append(paths, p); return nil })
	for i := len(paths) - 1; i >= 0; i-- {
		setMtime(t, paths[i], t0)
	}
	return root
}

func setMtime(t *testing.T, p string, ts time.Time) {
	t.Helper()
	if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return // os.Chtimes would follow the link
	}
	if err := os.Chtimes(p, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func TestDiffDetectsEachKindOfChange(t *testing.T) {
	file := "Message/Media/a/one.jpg"
	cases := []struct {
		name   string
		mutate func(t *testing.T, root string)
		want   []Change // exactly these changes, nothing else
	}{
		{"content, same size, same mtime", func(t *testing.T, r string) {
			p := filepath.Join(r, file)
			must(t, os.WriteFile(p, []byte("image two"), 0o644))
			setMtime(t, p, t0)
		}, []Change{{file, Content}}},
		{"content and size, same mtime", func(t *testing.T, r string) {
			p := filepath.Join(r, file)
			must(t, os.WriteFile(p, []byte("image one, longer"), 0o644))
			setMtime(t, p, t0)
		}, []Change{{file, Content}, {file, Size}}},
		{"mtime only, same bytes", func(t *testing.T, r string) {
			setMtime(t, filepath.Join(r, file), t0.Add(time.Nanosecond))
		}, []Change{{file, Mtime}}},
		{"mode only", func(t *testing.T, r string) {
			must(t, os.Chmod(filepath.Join(r, file), 0o600))
		}, []Change{{file, Mode}}},
		{"directory mode only", func(t *testing.T, r string) {
			must(t, os.Chmod(filepath.Join(r, "Empty"), 0o700))
		}, []Change{{"Empty", Mode}}},
		{"file appended then mtime restored", func(t *testing.T, r string) {
			p := filepath.Join(r, "ChatStorage.sqlite-wal")
			f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			must(t, err)
			_, err = f.WriteString("x")
			must(t, err)
			must(t, f.Close())
			setMtime(t, p, t0)
		}, []Change{{"ChatStorage.sqlite-wal", Content}, {"ChatStorage.sqlite-wal", Size}}},
		{"file added", func(t *testing.T, r string) {
			must(t, os.WriteFile(filepath.Join(r, "ChatStorage.sqlite-shm"), nil, 0o644))
			setMtime(t, r, t0)
		}, []Change{{"ChatStorage.sqlite-shm", Added}}},
		{"file removed", func(t *testing.T, r string) {
			must(t, os.Remove(filepath.Join(r, "ChatStorage.sqlite-wal")))
			setMtime(t, r, t0)
		}, []Change{{"ChatStorage.sqlite-wal", Removed}}},
		{"file renamed", func(t *testing.T, r string) {
			must(t, os.Rename(filepath.Join(r, "ChatStorage.sqlite-wal"), filepath.Join(r, "renamed")))
			setMtime(t, r, t0)
		}, []Change{{"ChatStorage.sqlite-wal", Removed}, {"renamed", Added}}},
		{"directory added", func(t *testing.T, r string) {
			must(t, os.Mkdir(filepath.Join(r, "NewDir"), 0o755))
			setMtime(t, filepath.Join(r, "NewDir"), t0)
			setMtime(t, r, t0)
		}, []Change{{"NewDir", Added}}},
		{"directory removed", func(t *testing.T, r string) {
			must(t, os.Remove(filepath.Join(r, "Empty")))
			setMtime(t, r, t0)
		}, []Change{{"Empty", Removed}}},
		{"directory mtime only (entry created and removed)", func(t *testing.T, r string) {
			p := filepath.Join(r, "Empty", "tmp")
			must(t, os.WriteFile(p, nil, 0o644))
			must(t, os.Remove(p))
			// the directory's mtime moved; put nothing back
		}, []Change{{"Empty", Mtime}}},
		{"symlink retargeted", func(t *testing.T, r string) {
			must(t, os.Remove(filepath.Join(r, "link")))
			must(t, os.Symlink("ChatStorage.sqlite-wal", filepath.Join(r, "link")))
			setMtime(t, r, t0)
		}, nil /* checked below: Target must be among the changes */},
		{"symlink added", func(t *testing.T, r string) {
			must(t, os.Symlink("nowhere", filepath.Join(r, "dangling")))
			setMtime(t, r, t0)
		}, []Change{{"dangling", Added}}},
		{"file replaced by directory", func(t *testing.T, r string) {
			p := filepath.Join(r, "ChatStorage.sqlite-wal")
			must(t, os.Remove(p))
			must(t, os.Mkdir(p, 0o755))
			setMtime(t, p, t0)
			setMtime(t, r, t0)
		}, []Change{{"ChatStorage.sqlite-wal", Type}}},
		{"fifo added", func(t *testing.T, r string) {
			must(t, syscall.Mkfifo(filepath.Join(r, "pipe"), 0o644))
			setMtime(t, r, t0)
		}, []Change{{"pipe", Added}}},
		{"nested directory mtime", func(t *testing.T, r string) {
			setMtime(t, filepath.Join(r, "Message/Media"), t0.Add(time.Second))
		}, []Change{{"Message/Media", Mtime}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := small(t)
			before := Record(t, root)
			c.mutate(t, root)
			got := Diff(before, Record(t, root))
			if c.name == "symlink retargeted" {
				if !slices.Contains(got, Change{"link", Target}) {
					t.Fatalf("symlink retarget not detected: %v", got)
				}
				return
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("changes = %v, want %v", got, c.want)
			}
		})
	}
}

func TestDiffIsEmptyWhenNothingChanged(t *testing.T) {
	root := small(t)
	before := Record(t, root)
	// Reading does not count as a change: list, stat, open and read every file.
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if d != nil && d.Type().IsRegular() {
			f, err := os.Open(p)
			must(t, err)
			buf := make([]byte, 64)
			_, _ = f.Read(buf)
			f.Close()
		}
		return nil
	})
	if got := Diff(before, Record(t, root)); len(got) != 0 {
		t.Fatalf("reading changed the recording: %v", got)
	}
}

// failRecorder lets a test observe a Fatalf from a helper without failing itself.
type failRecorder struct {
	testing.TB
	failed bool
	msg    string
}

func (f *failRecorder) Helper() {}
func (f *failRecorder) Fatalf(format string, args ...any) {
	f.failed = true
	f.msg = format
	runtime.Goexit()
}

func runRecorded(fn func(tb testing.TB)) *failRecorder {
	rec := &failRecorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(rec)
	}()
	<-done
	return rec
}

func TestAssertUnchanged(t *testing.T) {
	root := small(t)
	if rec := runRecorded(func(tb testing.TB) { AssertUnchanged(tb, root, func() {}) }); rec.failed {
		t.Fatal("AssertUnchanged failed on a no-op")
	}
	for name, fn := range map[string]func(){
		"write":  func() { _ = os.WriteFile(filepath.Join(root, "Message/Media/a/one.jpg"), []byte("image 222"), 0o644) },
		"create": func() { _ = os.WriteFile(filepath.Join(root, "new"), nil, 0o644) },
		"remove": func() { _ = os.Remove(filepath.Join(root, "ChatStorage.sqlite-wal")) },
		"touch": func() {
			_ = os.Chtimes(filepath.Join(root, "ChatStorage.sqlite"), t0.Add(time.Hour), t0.Add(time.Hour))
		},
	} {
		root = small(t)
		if rec := runRecorded(func(tb testing.TB) { AssertUnchanged(tb, root, fn) }); !rec.failed {
			t.Errorf("%s: AssertUnchanged did not fail", name)
		}
	}
}

func TestRecordDoesNotFollowSymlinksOrOpenFIFOs(t *testing.T) {
	f := fixture.Build(t, fixture.Standard()) // has a symlink out, a FIFO and a directory
	done := make(chan Tree, 1)
	go func() { done <- Record(t, f.Dir) }()
	select {
	case tr := <-done:
		link := tr["Message/Media/mallory-3b/link-out.jpg"]
		if link.Kind != "symlink" || link.SHA256 != "" || link.Target != f.OutsideFile() {
			t.Fatalf("symlink entry = %+v", link)
		}
		if tr["Message/Media/mallory-3b/pipe.jpg"].Kind != "fifo" {
			t.Fatal("fifo not recorded as fifo")
		}
		if tr["Message/Media/mallory-3b/folder.jpg"].Kind != "dir" {
			t.Fatal("dir not recorded as dir")
		}
		for p := range tr {
			if filepath.Base(p) == "secret.txt" {
				t.Fatalf("recording escaped the root: %s", p)
			}
		}
		_ = tr.String()
	case <-time.After(10 * time.Second):
		t.Fatal("Record blocked (a FIFO was opened?)")
	}
}

func TestReadOnlyTree(t *testing.T) {
	var root string
	t.Run("inner", func(t *testing.T) {
		f := fixture.Build(t, fixture.Standard())
		root = f.Dir
		ReadOnlyTree(t, root) // skips under root
		if err := os.WriteFile(filepath.Join(root, "Message/Media/alice-9c4/photo-one.jpg"), []byte("x"), 0o644); err == nil {
			t.Error("a file under a read-only tree was writable")
		}
		if err := os.WriteFile(filepath.Join(root, "new-file"), nil, 0o644); err == nil {
			t.Error("a file could be created in a read-only directory")
		}
		if err := os.Remove(filepath.Join(root, fixture.LIDName)); err == nil {
			t.Error("a file could be removed from a read-only directory")
		}
		if _, err := os.ReadFile(filepath.Join(root, fixture.MainName)); err != nil {
			t.Errorf("a read-only tree must stay readable: %v", err)
		}
	})
	if root == "" {
		return // skipped
	}
	// After the inner test the temp dir was removed, which only works if the modes were restored.
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("temp dir still there (modes not restored?): %v", err)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
