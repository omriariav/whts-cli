package snapshot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T) (string, string) {
	t.Helper()
	source, root := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", root)
	t.Cleanup(func() {
		files, err := os.ReadDir(root)
		if err != nil || len(files) > 0 {
			t.Errorf("snapshot leak: %v %v", files, err)
		}
	})
	return source, root
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != want {
		t.Fatalf("want permissions %o, got %v %v", want, st, err)
	}
}

func fallback(_, _ string) error { return errors.ErrUnsupported }

func TestPrivateCopy(t *testing.T) {
	for name, cloneFile := range map[string]func(string, string) error{
		"native": clone,
		"partial clone": func(_, dst string) error {
			write(t, dst, []byte("leftover bytes"))
			return errors.ErrUnsupported
		},
		"clone inherits permissions": func(src, dst string) error {
			write(t, dst, read(t, src))
			return os.Chmod(dst, 0644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := setup(t)
			main := filepath.Join(dir, ChatStorage)
			files := map[string][]byte{"": []byte("main"), "-wal": bytes.Repeat([]byte{5}, 64), "-shm": []byte("shm")}
			for suffix, data := range files {
				write(t, main+suffix, data)
			}
			err := with(t.Context(), dir, ChatStorage, fileCopier{cloneFile}, 0, func(path string) error {
				mode(t, filepath.Dir(path), 0700)
				for suffix, data := range files {
					mode(t, path+suffix, 0600)
					if !bytes.Equal(read(t, path+suffix), data) {
						t.Fatalf("bad copy of %q", suffix)
					}
					write(t, path+suffix, nil)
					if !bytes.Equal(read(t, main+suffix), data) {
						t.Fatalf("source changed for %q", suffix)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

type copyFunc func(context.Context, string, string, int64) error

func (f copyFunc) copy(ctx context.Context, src, dst string, size int64) error {
	return f(ctx, src, dst, size)
}

func TestConsistency(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tries int
		want  error
	}{
		{"restart", attempts, ErrUnstable},
		{"changed copy", attempts, ErrUnstable},
		{"shrink", 2, nil},
		{"disappear", 2, nil},
		{"appear", 2, nil},
		{"grow", 1, nil},
		{"main size", 2, nil},
		{"main mtime", 2, nil},
		{"short header", 0, ErrUnstable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, _ := setup(t)
			main := filepath.Join(dir, ChatStorage)
			wal := main + "-wal"
			write(t, main, []byte("main"))
			if tc.name != "appear" {
				write(t, wal, make([]byte, 64))
			}
			if tc.name == "short header" {
				write(t, wal, make([]byte, 20))
			}
			tries, calls := 0, 0
			c := copyFunc(func(ctx context.Context, src, dst string, size int64) error {
				if err := (fileCopier{fallback}).copy(ctx, src, dst, size); err != nil {
					return err
				}
				if filepath.Base(src) == ChatStorage {
					tries++
					if tries == 1 {
						switch tc.name {
						case "main size":
							write(t, main, []byte("changed"))
						case "main mtime":
							age(t, main)
						case "appear":
							write(t, wal, make([]byte, 64))
						}
					}
				}
				if filepath.Base(src) == ChatStorage+"-wal" {
					switch tc.name {
					case "restart", "changed copy":
						target := wal
						if tc.name == "changed copy" {
							target = dst
						}
						b := read(t, target)
						b[16]++ // first salt, same size
						write(t, target, b)
					case "shrink":
						write(t, wal, make([]byte, 32))
					case "grow":
						write(t, wal, make([]byte, 96))
					case "disappear":
						if err := os.Remove(wal); err != nil {
							t.Fatal(err)
						}
					}
				}
				return nil
			})
			err := with(t.Context(), dir, ChatStorage, c, 0, func(path string) error {
				calls++
				if tc.name == "disappear" && len(read(t, path+"-wal")) != 0 {
					t.Fatal("stale WAL reused")
				}
				return nil
			})
			if !errors.Is(err, tc.want) || tries != tc.tries || (calls == 1) != (tc.want == nil) {
				t.Fatalf("got %v after %d tries and %d calls", err, tries, calls)
			}
		})
	}
}

func TestErrorsAndCleanup(t *testing.T) {
	dir, _ := setup(t)
	ctx := t.Context()
	never := func(string) error { t.Fatal("unexpected callback"); return nil }
	if err := With(ctx, dir, ChatStorage, never); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	if err := With(ctx, dir, "../"+LID, never); !errors.Is(err, ErrIO) {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ChatStorage), []byte("main"))
	for _, cause := range []error{os.ErrPermission, errors.New("private")} {
		c := copyFunc(func(context.Context, string, string, int64) error {
			return &os.PathError{Op: "open", Path: dir, Err: cause}
		})
		err := with(ctx, dir, ChatStorage, c, 0, never)
		if errors.Is(cause, os.ErrPermission) {
			if !errors.Is(err, ErrAccess) || !strings.Contains(err.Error(), "Full Disk Access") {
				t.Fatal(err)
			}
		} else if !errors.Is(err, ErrIO) {
			t.Fatal(err)
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "private") {
			t.Fatal("error disclosed data")
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	err := With(cancelled, dir, ChatStorage, func(string) error {
		cancel()
		return cancelled.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := With(cancelled, dir, ChatStorage, never); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	calls := 0
	err = With(ctx, dir, ChatStorage, func(string) error { calls++; return ErrUnstable })
	if calls != 1 || !errors.Is(err, ErrUnstable) {
		t.Fatalf("callback ran %d times: %v", calls, err)
	}
	defer func() {
		if recover() != "test panic" {
			t.Fatal("panic not propagated")
		}
	}()
	_ = With(ctx, dir, ChatStorage, func(string) error { panic("test panic") })
}

func age(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-2 * staleAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestSweep(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	for _, name := range []string{"old", "live", "recent", "foreign", "unmarked"} {
		dir := filepath.Join(root, prefix()+name)
		if name == "foreign" {
			dir = filepath.Join(root, name)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "unmarked" {
			f, err := lock(dir, true)
			if err != nil {
				t.Fatal(err)
			}
			if name == "live" {
				defer func() { _ = f.Close() }()
			} else if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if name != "recent" {
			age(t, dir)
		}
	}
	link := filepath.Join(root, prefix()+"link")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	sweep(root, source)
	items, err := os.ReadDir(root)
	if err != nil || len(items) != 5 {
		t.Fatalf("survivors: %v %v", items, err)
	}
	if _, err := os.Stat(filepath.Join(root, prefix()+"old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale directory survived")
	}
}

func TestNestedAndUnsafeTemp(t *testing.T) {
	dir, _ := setup(t)
	write(t, filepath.Join(dir, ChatStorage), []byte("main"))
	write(t, filepath.Join(dir, LID), []byte("lid"))
	err := With(t.Context(), dir, ChatStorage, func(path string) error {
		age(t, filepath.Dir(filepath.Dir(path)))
		return With(t.Context(), dir, LID, func(other string) error {
			if string(read(t, path)) != "main" || string(read(t, other)) != "lid" {
				t.Fatal("snapshot lost")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	if err := With(t.Context(), dir, LID, nil); !errors.Is(err, ErrIO) {
		t.Fatal(err)
	}
}

func TestCleanupPreservesError(t *testing.T) {
	dir := t.TempDir()
	marker, err := lock(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := marker.Close(); err != nil {
		t.Fatal(err)
	}
	original := errors.New("query failed")
	err = cleanup(dir, marker, original)
	if !errors.Is(err, original) || !errors.Is(err, ErrCleanup) || strings.Contains(err.Error(), dir) {
		t.Fatalf("cleanup: %v", err)
	}
}
