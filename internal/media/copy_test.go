package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/omriariav/whts-cli/internal/e2e"
	"golang.org/x/sys/unix"
)

func sourceFile(t *testing.T, content []byte) (string, string) {
	t.Helper()
	db := t.TempDir()
	root := filepath.Join(db, "Message")
	must(t, os.Mkdir(root, 0700))
	must(t, os.WriteFile(filepath.Join(root, "photo.jpg"), content, 0600))
	return db, root
}

func TestCopyCollisions(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 100000)
	db, root := sourceFile(t, data)
	dst := t.TempDir()
	wrong := bytes.Clone(data)
	wrong[len(wrong)-1] = 'y'
	must(t, os.WriteFile(filepath.Join(dst, "photo.jpg"), wrong, 0600))
	must(t, os.Symlink(filepath.Join(root, "photo.jpg"), filepath.Join(dst, "photo (2).jpg")))
	must(t, unix.Mkfifo(filepath.Join(dst, "photo (3).jpg"), 0600))
	before := e2e.Record(t, db)
	target := filepath.Join(dst, "photo (4).jpg")
	must(t, WithDestination(t.Context(), db, dst, func(d *Destination) error {
		for _, want := range []string{Copied, Exists} {
			r, err := d.Copy(t.Context(), "photo.jpg", nil)
			must(t, err)
			if r.Status != want || r.OutputPath == nil || *r.OutputPath != target || r.SizeBytes == nil || *r.SizeBytes != int64(len(data)) {
				t.Fatalf("unexpected copy result: %s", r.Status)
			}
		}
		return nil
	}))
	e2e.AssertSame(t, db, before)
	st, err := os.Stat(target)
	must(t, err)
	if st.Mode().Perm() != 0600 {
		t.Fatal("insecure permissions")
	}
	for path, want := range map[string][]byte{target: data, filepath.Join(dst, "photo.jpg"): wrong} {
		got, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Equal(got, want) {
			t.Fatal("content mismatch")
		}
	}
}

func TestCopyRefusesUnsafeSources(t *testing.T) {
	db, root := sourceFile(t, []byte("ok"))
	dst := t.TempDir()
	must(t, unix.Mkfifo(filepath.Join(root, "fifo"), 0600))
	must(t, os.Symlink("photo.jpg", filepath.Join(root, "link")))
	size := int64(9)
	before := e2e.Record(t, db)
	must(t, WithDestination(t.Context(), db, dst, func(d *Destination) error {
		for name, want := range map[string]string{"": Pending, "photo.jpg": Pending, "fifo": Refused, "link": Refused, "absent": Missing, "../bad": Refused, "nul\x00": Refused, "/bad": Refused} {
			r, err := d.Copy(t.Context(), name, &size)
			must(t, err)
			if r.Status != want || r.OutputPath != nil || r.SizeBytes != nil {
				t.Fatalf("unexpected result %s want %s", r.Status, want)
			}
		}
		return nil
	}))
	e2e.AssertSame(t, db, before)
	assertEmpty(t, dst)
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("temporary or partial file left behind")
	}
}

// Cancel at a chunk boundary after observing bytes under the temporary name.
// This avoids timing assumptions about the speed of the copy.
type duringCopy struct {
	context.Context
	observe func()
}

func (c duringCopy) Err() error { c.observe(); return c.Context.Err() }

func TestInterruptedCopy(t *testing.T) {
	for _, kind := range []string{"cancel", "truncate", "publish race"} {
		t.Run(kind, func(t *testing.T) {
			db, root := sourceFile(t, make([]byte, 200000))
			dst := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			observed := false
			hook := duringCopy{ctx, func() {
				if observed {
					return
				}
				files, err := os.ReadDir(dst)
				must(t, err)
				if len(files) == 0 {
					return
				}
				if !strings.HasPrefix(files[0].Name(), ".whts-") {
					t.Fatal("premature final name")
				}
				st, err := files[0].Info()
				must(t, err)
				if st.Size() == 0 {
					return
				}
				observed = true
				switch kind {
				case "cancel":
					cancel()
				case "truncate":
					must(t, os.Truncate(filepath.Join(root, "photo.jpg"), 1))
				case "publish race":
					must(t, os.WriteFile(filepath.Join(dst, "photo.jpg"), []byte("winner"), 0600))
				}
			}}
			err := WithDestination(ctx, db, dst, func(d *Destination) error {
				_, err := d.Copy(hook, "photo.jpg", nil)
				return err
			})
			if !observed {
				t.Fatal("test never interrupted the copy")
			}
			if kind == "publish race" {
				must(t, err)
				got, err := os.ReadFile(filepath.Join(dst, "photo.jpg"))
				must(t, err)
				if string(got) != "winner" {
					t.Fatal("overwrote a concurrent file")
				}
				st, err := os.Stat(filepath.Join(dst, "photo (2).jpg"))
				must(t, err)
				if st.Size() != 200000 {
					t.Fatal("copy incomplete")
				}
				return
			}
			want := ErrIO
			if kind == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
			assertEmpty(t, dst)
		})
	}
}

func TestConcurrentCopies(t *testing.T) {
	db, _ := sourceFile(t, make([]byte, 10000))
	dst := t.TempDir()
	must(t, WithDestination(t.Context(), db, dst, func(d *Destination) error {
		var wg sync.WaitGroup
		statuses := make(chan string, 8)
		for range cap(statuses) {
			wg.Go(func() {
				r, err := d.Copy(t.Context(), "photo.jpg", nil)
				if err != nil {
					t.Error(err)
				}
				statuses <- r.Status
			})
		}
		wg.Wait()
		close(statuses)
		counts := map[string]int{}
		for status := range statuses {
			counts[status]++
		}
		if counts[Copied] != 1 || counts[Exists] != 7 {
			t.Fatal(counts)
		}
		return nil
	}))
	files, err := os.ReadDir(dst)
	must(t, err)
	if len(files) != 1 {
		t.Fatal("unexpected leftover file")
	}
}

func TestSafeNames(t *testing.T) {
	for src, want := range map[string]string{"a/b/.hidden.jpg": "hidden.jpg", "..\x00\x1bfoo\u202e.txt": "foo.txt", "...": "attachment", "a:b\\c": "abc", "foo..bar": "foo..bar"} {
		if got := safeName(src); got != want {
			t.Errorf("name %q want %q", got, want)
		}
	}
	got := safeName(strings.Repeat("界", 100) + ".jpg")
	if !utf8.ValidString(got) || len(got) > 180 || !strings.HasSuffix(got, ".jpg") {
		t.Fatal("invalid shortened name")
	}
}
