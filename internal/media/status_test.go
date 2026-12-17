package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
	"golang.org/x/sys/unix"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatus(t *testing.T) {
	db := t.TempDir()
	root := filepath.Join(db, "Message")
	if Status(db, "photo", nil) != Missing {
		t.Fatal("missing media root")
	}
	dir := filepath.Join(root, "sub")
	must(t, os.MkdirAll(dir, 0700))
	// No read permission: stat can find it, but opening for reading fails.
	must(t, os.WriteFile(filepath.Join(dir, "a..b"), []byte("abc"), 0000))
	must(t, unix.Mkfifo(filepath.Join(dir, "pipe"), 0600))
	must(t, os.Symlink("a..b", filepath.Join(dir, "link")))
	must(t, os.Symlink("missing", filepath.Join(dir, "dangling")))
	must(t, os.Symlink("sub", filepath.Join(root, "alias")))
	must(t, os.Symlink(t.TempDir(), filepath.Join(root, "external")))
	for _, tc := range []struct {
		path string
		size *int64
		want string
	}{
		{"", nil, Pending},
		{"sub/a..b", nil, Available},
		{"sub/a..b", fixture.Ptr(int64(3)), Available},
		{"sub/a..b", fixture.Ptr(int64(2)), Available},
		{"sub/a..b", fixture.Ptr(int64(4)), Pending},
		{"./sub/./a..b", nil, Available},
		{"sub/file", nil, Missing},
		{"no/sub/file", nil, Missing},
		{"sub/link", nil, Refused},
		{"sub/dangling", nil, Refused},
		{"alias/a..b", nil, Refused},
		{"external/missing", nil, Refused},
		{"sub/pipe", nil, Refused},
		{"sub/pipe/file", nil, Refused},
		{"sub", nil, Refused},
		{"sub/a..b/nested", nil, Refused},
		{"sub/a..b/", nil, Refused},
		{"sub/../sub/a..b", nil, Refused},
		{"bad/missing/../a..b", nil, Refused},
		{"..", nil, Refused},
		{".", nil, Refused},
		{"/absolute", nil, Refused},
		{"C:/absolute", nil, Refused},
		{"nul\x00name", nil, Refused},
		{`..\escape`, nil, Refused},
	} {
		if got := Status(db, tc.path, tc.size); got != tc.want {
			t.Errorf("%q: got %s want %s", tc.path, got, tc.want)
		}
	}
}

func TestRejectLinkedRoot(t *testing.T) {
	db := t.TempDir()
	target := t.TempDir()
	must(t, os.WriteFile(filepath.Join(target, "photo"), nil, 0600))
	must(t, os.Symlink(target, filepath.Join(db, "Message")))
	if Status(db, "photo", nil) != Refused {
		t.Fatal("followed a linked root")
	}
}

func TestParentPinned(t *testing.T) {
	db := t.TempDir()
	sub := filepath.Join(db, "Message", "sub")
	must(t, os.MkdirAll(sub, 0700))
	must(t, os.WriteFile(filepath.Join(sub, "photo"), []byte("abc"), 0600))
	replacement := t.TempDir()
	must(t, os.WriteFile(filepath.Join(replacement, "photo"), []byte("replacement"), 0600))
	got := withParent(db, "sub/photo", func(fd int, name string) string {
		must(t, os.Rename(sub, sub+"-old"))
		must(t, os.Symlink(replacement, sub))
		var st unix.Stat_t
		must(t, unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW))
		if st.Size != 3 {
			t.Fatal("parent path was reopened")
		}
		return Available
	})
	if got != Available || Status(db, "sub/photo", nil) != Refused {
		t.Fatal("replacement was followed")
	}
}

func TestReadOnlyTree(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	e2e.ReadOnlyTree(t, f.Dir)
	e2e.AssertUnchanged(t, f.Dir, func() {
		if Status(f.Dir, "Media/alice-9c4/photo-one.jpg", nil) != Available {
			t.Fatal("expected a regular file")
		}
	})
}

func TestLinkedDatabaseDirectory(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	linked := filepath.Join(t.TempDir(), "selected")
	must(t, os.Symlink(f.Dir, linked))
	if got := Status(linked, "Media/alice-9c4/photo-one.jpg", nil); got != Available {
		t.Fatalf("user-selected symlink: %s", got)
	}
	if got := Status(linked, "Media/mallory-3b/link-out.jpg", nil); got != Refused {
		t.Fatalf("stored symlink: %s", got)
	}
}

func TestRetryInterrupted(t *testing.T) {
	for _, last := range []error{nil, unix.ENOENT} {
		calls := 0
		err := retryInterrupted(func() error {
			calls++
			if calls < 3 {
				return unix.EINTR
			}
			return last
		})
		if calls != 3 || !errors.Is(err, last) {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	}
}
