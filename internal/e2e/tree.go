// Package e2e holds the proofs that run against every command: the source folder
// is unchanged, nothing private leaks into stderr or errors, and the repository
// carries no database. The helpers here are importable from other packages' tests.
package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Entry is what is recorded about one path. Nothing is followed through a symlink
// and a FIFO or device is never opened, so recording cannot block or change anything.
type Entry struct {
	Kind    string // "file", "dir", "symlink", "fifo", "other"
	Size    int64
	Mode    fs.FileMode // permission bits plus type bits
	MtimeNS int64
	SHA256  string // regular files only
	Target  string // symlinks only: the link text
}

// Tree is a recording of everything under a root, keyed by slash-separated path
// relative to it ("." is the root itself).
type Tree map[string]Entry

// Record walks root and records every path: name, size, mode, mtime in
// nanoseconds, and for regular files the SHA-256 of the content.
func Record(t testing.TB, root string) Tree {
	t.Helper()
	tr, err := RecordErr(root)
	if err != nil {
		t.Fatalf("record tree: %v", err)
	}
	return tr
}

// RecordErr is Record without a testing.TB.
func RecordErr(root string) (Tree, error) {
	tr := Tree{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path) // Lstat: never follow
		if err != nil {
			return err
		}
		e := Entry{Size: info.Size(), Mode: info.Mode(), MtimeNS: info.ModTime().UnixNano()}
		switch m := info.Mode(); {
		case m.IsRegular():
			e.Kind = "file"
			if e.SHA256, err = hashFile(path); err != nil {
				return err
			}
		case m.IsDir():
			e.Kind = "dir"
			e.Size = 0 // directory sizes are filesystem-specific noise
		case m&fs.ModeSymlink != 0:
			e.Kind = "symlink"
			if e.Target, err = os.Readlink(path); err != nil {
				return err
			}
		case m&fs.ModeNamedPipe != 0:
			e.Kind = "fifo"
		default:
			e.Kind = "other"
		}
		tr[filepath.ToSlash(rel)] = e
		return nil
	})
	return tr, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- read-only; path comes from walking the root the caller chose
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Change kinds reported by Diff.
const (
	Added   = "added"
	Removed = "removed"
	Type    = "type changed"
	Content = "content changed"
	Size    = "size changed"
	Mode    = "mode changed"
	Mtime   = "mtime changed"
	Target  = "symlink target changed"
)

// Change is one difference between two recordings.
type Change struct {
	Path string
	Kind string
}

func (c Change) String() string { return c.Path + ": " + c.Kind }

// Diff lists every difference between before and after, sorted by path. A path
// can appear more than once (for example content and mtime).
func Diff(before, after Tree) []Change {
	var out []Change
	for p, b := range before {
		a, ok := after[p]
		if !ok {
			out = append(out, Change{p, Removed})
			continue
		}
		if a.Kind != b.Kind {
			out = append(out, Change{p, Type})
			continue
		}
		if a.SHA256 != b.SHA256 {
			out = append(out, Change{p, Content})
		}
		if a.Size != b.Size {
			out = append(out, Change{p, Size})
		}
		if a.Mode != b.Mode {
			out = append(out, Change{p, Mode})
		}
		if a.MtimeNS != b.MtimeNS {
			out = append(out, Change{p, Mtime})
		}
		if a.Target != b.Target {
			out = append(out, Change{p, Target})
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, Change{p, Added})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// AssertUnchanged records root, runs fn, records again and fails the test on any
// difference: a changed, added or removed file, directory or symlink, a different
// mode, or a different mtime. fn is the function or command under test.
func AssertUnchanged(t testing.TB, root string, fn func()) {
	t.Helper()
	before := Record(t, root)
	fn()
	AssertSame(t, root, before)
}

// AssertSame fails the test if root no longer matches an earlier recording.
func AssertSame(t testing.TB, root string, before Tree) {
	t.Helper()
	after := Record(t, root)
	if changes := Diff(before, after); len(changes) > 0 {
		lines := make([]string, len(changes))
		for i, c := range changes {
			lines[i] = c.String()
		}
		t.Fatalf("source folder was modified:\n  %s", strings.Join(lines, "\n  "))
	}
}

// ReadOnlyTree makes every file under root mode 0444 and every directory 0555, so a
// command that tries to write, create or lock anything there fails loudly. The
// original modes are restored at cleanup. Under root (uid 0) permissions do not
// stop writes, so the test is skipped with that reason.
func ReadOnlyTree(t testing.TB, root string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root: file permissions do not prevent writes, so a read-only tree proves nothing")
	}
	type saved struct {
		path string
		mode fs.FileMode
	}
	var modes []saved
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		modes = append(modes, saved{path, info.Mode().Perm()})
		return nil
	})
	if err != nil {
		t.Fatalf("read-only tree: %v", err)
	}
	t.Cleanup(func() { // directories first so their children can be reached
		for _, s := range modes {
			_ = os.Chmod(s.path, s.mode|0o700)
		}
		for _, s := range modes {
			_ = os.Chmod(s.path, s.mode)
		}
	})
	for i := len(modes) - 1; i >= 0; i-- { // children before parents
		s := modes[i]
		ro := fs.FileMode(0o444)
		if info, err := os.Lstat(s.path); err == nil && info.IsDir() {
			ro = 0o555
		}
		if err := os.Chmod(s.path, ro); err != nil {
			t.Fatalf("read-only tree: %v", err)
		}
	}
}

// String summarises a recording without any paths, for logs.
func (tr Tree) String() string {
	n := map[string]int{}
	for _, e := range tr {
		n[e.Kind]++
	}
	return fmt.Sprintf("%d files, %d dirs, %d symlinks, %d fifos", n["file"], n["dir"], n["symlink"], n["fifo"])
}
