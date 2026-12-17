package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	lockName = ".whts-lock"
	dataDir  = "data"
	staleAge = time.Minute
)

func prefix() string {
	return "whts-snapshot-" + strconv.Itoa(os.Getuid()) + "-"
}

// A file lock survives a long-running query and is released by the kernel
// even after a crash. Only the marker in the private directory is locked.
func lock(dir string, create bool) (*os.File, error) {
	flags := os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	// #nosec G304 -- fixed marker name in a uid-checked private directory, opened with O_NOFOLLOW.
	f, err := os.OpenFile(filepath.Join(dir, lockName), flags, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !owned(info) ||
		unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = f.Close()
		return nil, ErrIO
	}
	return f, nil
}

func owned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int64(stat.Uid) == int64(os.Getuid())
}

// Resolve symlinks before checking TMPDIR. Never create or sweep snapshots
// inside the source tree, even if the caller overrides the temp location.
func tempRoot(dir string) (string, string, error) {
	source, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", sourceError(err)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return "", "", ErrIO
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", "", sourceError(err)
	}
	if !info.IsDir() {
		return "", "", ErrMissing
	}
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", "", ErrIO
	}
	root, err = filepath.Abs(root)
	if err != nil || contains(info, root) {
		return "", "", ErrIO
	}
	return root, source, nil
}

// Compare file identities so case aliases on macOS cannot bypass the guard.
// Both paths have already been resolved. On uncertainty, skip the operation.
func contains(dir os.FileInfo, path string) bool {
	for {
		info, err := os.Stat(path)
		if err != nil || os.SameFile(dir, info) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func sweep(root, source string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix()) || !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !owned(info) || time.Since(info.ModTime()) < staleAge || contains(info, source) {
			continue
		}
		f, err := lock(dir, false)
		if err != nil {
			continue
		}
		if now, err := os.Lstat(dir); err == nil && os.SameFile(info, now) {
			_ = removeSnapshot(dir)
		}
		_ = f.Close()
	}
}

func attempt(ctx context.Context, root, src string, c copier, fn func(string) error) (retry bool, err error) {
	dir, err := os.MkdirTemp(root, prefix())
	if err != nil {
		return false, ErrIO
	}
	f, err := lock(dir, true)
	if err != nil {
		return false, cleanup(dir, nil, ErrIO)
	}
	defer func() {
		err = cleanup(dir, f, err)
		if errors.Is(err, ErrCleanup) {
			retry = false
		}
	}()

	data := filepath.Join(dir, dataDir)
	if err := os.Mkdir(data, 0700); err != nil {
		return false, ErrIO
	}
	dst := filepath.Join(data, filepath.Base(src))
	if err := copyOnce(ctx, src, dst, c); err != nil {
		err = sourceError(err)
		return errors.Is(err, ErrUnstable), err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Never retry the callback: it may already have streamed output.
	return false, fn(dst)
}

// Keep the marker until all private data is gone. If deletion fails, a
// later sweep can still recognise and lock the abandoned directory.
func removeSnapshot(dir string) error {
	if err := os.RemoveAll(filepath.Join(dir, dataDir)); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func cleanup(dir string, marker *os.File, err error) error {
	removeErr := removeSnapshot(dir)
	var closeErr error
	if marker != nil {
		closeErr = marker.Close()
	}
	if removeErr != nil || closeErr != nil {
		return errors.Join(err, ErrCleanup)
	}
	return err
}
