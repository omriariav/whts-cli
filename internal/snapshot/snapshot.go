// Package snapshot isolates SQLite from the source database and its sidecars.
package snapshot

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	ChatStorage = "ChatStorage.sqlite"
	LID         = "LID.sqlite"
	attempts    = 5
)

var (
	ErrAccess   = errors.New("database access denied; grant Full Disk Access to your terminal or the application running whts")
	ErrMissing  = errors.New("database folder or file missing")
	ErrUnstable = errors.New("database changed during snapshot; try again")
	ErrCleanup  = errors.New("private database snapshot cleanup failed")
	ErrIO       = errors.New("database I/O error")
)

func sourceError(err error) error {
	switch {
	case errors.Is(err, os.ErrPermission):
		return ErrAccess
	case errors.Is(err, os.ErrNotExist):
		return ErrMissing
	case errors.Is(err, ErrUnstable):
		return ErrUnstable
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return ErrIO
	}
}

// With calls fn once with a private database path valid only until fn returns.
// The caller must close all handles before returning, honor ctx during reads,
// and provide data-free callback errors, which pass through unchanged.
func With(ctx context.Context, dir, name string, fn func(string) error) error {
	return with(ctx, dir, name, fileCopier{clone}, 100*time.Millisecond, fn)
}

func with(ctx context.Context, dir, name string, c copier, delay time.Duration, fn func(string) error) error {
	if name != ChatStorage && name != LID {
		return ErrIO
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, source, err := tempRoot(dir)
	if err != nil {
		return err
	}
	sweep(root, source)
	for i := range attempts {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		retry, err := attempt(ctx, root, filepath.Join(source, name), c, fn)
		if !retry {
			return err
		}
	}
	return ErrUnstable
}

type walState struct {
	info   os.FileInfo
	header [32]byte // includes both salts, which change when the WAL restarts
}

func inspectWAL(path string) (walState, error) {
	var w walState
	info, err := regular(path)
	if errors.Is(err, os.ErrNotExist) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	w.info = info
	if info.Size() == 0 {
		return w, nil
	}
	f, err := openSource(path)
	if err != nil {
		return w, changedIfMissing(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := io.ReadFull(f, w.header[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return w, ErrUnstable
		}
		return w, err
	}
	return w, nil
}

func changedIfMissing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return ErrUnstable
	}
	return err
}

func copyOnce(ctx context.Context, src, dst string, c copier) error {
	main, err := regular(src)
	if err != nil {
		return err
	}
	before, err := inspectWAL(src + "-wal")
	if err != nil {
		return err
	}
	shm, err := regular(src + "-shm")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, file := range []struct {
		suffix string
		info   os.FileInfo
	}{{"", main}, {"-wal", before.info}, {"-shm", shm}} {
		if file.info != nil {
			if err := c.copy(ctx, src+file.suffix, dst+file.suffix, file.info.Size()); err != nil {
				return changedIfMissing(err)
			}
		}
	}
	after, err := inspectWAL(src + "-wal")
	if err != nil {
		return err
	}
	end, err := regular(src)
	if err != nil {
		return changedIfMissing(err)
	}
	if !os.SameFile(main, end) || main.Size() != end.Size() || !main.ModTime().Equal(end.ModTime()) {
		return ErrUnstable
	}
	if before.info == nil {
		if after.info != nil {
			return ErrUnstable
		}
		// A closed WAL-mode database may need an empty local WAL for mode=ro.
		if err := os.WriteFile(dst+"-wal", nil, 0600); err != nil {
			return ErrIO
		}
		return nil
	}
	copied, err := inspectWAL(dst + "-wal")
	if err != nil {
		return err
	}
	// Append-only growth is safe. A reset can reuse the same inode and size.
	if after.info == nil || copied.info == nil || !os.SameFile(before.info, after.info) ||
		before.header != after.header || before.header != copied.header ||
		copied.info.Size() < before.info.Size() || after.info.Size() < copied.info.Size() {
		return ErrUnstable
	}
	return nil
}
