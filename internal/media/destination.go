package media

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	ErrDestination = errors.New("cannot use the output directory")
	ErrIO          = errors.New("media I/O error")
)

// Destination holds both directories open for an export. All source lookups
// and destination writes are relative to these descriptors.
type Destination struct {
	db, dir int
	out     string
	source  unix.Stat_t
}

// WithDestination validates the resolved destination before allowing writes.
// The directory handles are valid only during fn. Its errors pass through.
func WithDestination(ctx context.Context, dbDir, out string, fn func(*Destination) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if out == "" || strings.ContainsRune(out, 0) {
		return ErrDestination
	}
	db, err := openDirectory(dbDir)
	if err != nil {
		return ErrIO
	}
	defer func() { _ = unix.Close(db) }()
	source, err := statFD(db)
	if err != nil {
		return ErrIO
	}
	dir, err := outputDir(ctx, out, source)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(dir) }()
	if err := outsideSource(dir, source); err != nil {
		return err
	}
	return fn(&Destination{db: db, dir: dir, out: out, source: source})
}

func outputDir(ctx context.Context, out string, source unix.Stat_t) (int, error) {
	fd, err := openDirectory(out)
	if err == nil {
		return fd, nil
	}
	if !errors.Is(err, unix.ENOENT) {
		return -1, destinationError(err)
	}

	// Split without cleaning: links followed by ".." must have the same
	// meaning as in the caller's path. Only the leaf may be missing.
	parent, name := filepath.Split(strings.TrimRight(out, "/"))
	if name == "" || name == "." || name == ".." {
		return -1, ErrDestination
	}
	if parent == "" {
		parent = "."
	}
	base, err := openDirectory(parent)
	if err != nil {
		return -1, destinationError(err)
	}
	defer func() { _ = unix.Close(base) }()
	if err := outsideSource(base, source); err != nil {
		return -1, err
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	err = retryInterrupted(func() error { return unix.Mkdirat(base, name, 0700) })
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, destinationError(err)
	}
	fd, err = openAt(base, name, dirFlags, 0)
	if err != nil {
		return -1, destinationError(err)
	}
	return fd, nil
}

func destinationError(err error) error {
	switch {
	case errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ENOENT), errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENAMETOOLONG):
		return ErrDestination
	default:
		return ErrIO
	}
}

func statFD(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := retryInterrupted(func() error { return unix.Fstat(fd, &st) })
	return st, err
}

func sameFile(a, b unix.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino }

// Compare filesystem identities all the way to the root. Path prefixes
// cannot distinguish aliases on case-insensitive filesystems.
func outsideSource(dir int, source unix.Stat_t) error {
	current, err := statFD(dir)
	if err != nil {
		return ErrIO
	}
	fd := dir
	defer func() {
		if fd != dir {
			_ = unix.Close(fd)
		}
	}()
	for {
		if sameFile(current, source) {
			return ErrDestination
		}
		parent, err := openAt(fd, "..", dirFlags, 0)
		if err != nil {
			return ErrIO
		}
		if fd != dir {
			_ = unix.Close(fd)
		}
		fd = parent
		next, err := statFD(fd)
		if err != nil {
			return ErrIO
		}
		if sameFile(current, next) {
			return nil
		}
		current = next
	}
}
