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
	ErrOutput      = errors.New("cannot write to the --out directory")
	ErrIO          = errors.New("media I/O error")
)

// Destination holds both directories open for an export. All source lookups
// and destination writes are relative to these descriptors.
type Destination struct {
	db, dir   int
	out       string
	protected []unix.Stat_t
	publish   func(int, string, string) error
}

// WithDestination validates the resolved destination before allowing writes.
// The directory handles are valid only during fn. Its errors pass through.
func WithDestination(ctx context.Context, dbDir, out string, protectedDirs []string, fn func(*Destination) error) (err error) {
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
	// The selected database might itself be a copy. Protect the caller's
	// additional roots even when they are reached through a different name.
	protected := []unix.Stat_t{source}
	for _, root := range protectedDirs {
		var st unix.Stat_t
		err := retryInterrupted(func() error { return unix.Stat(root, &st) })
		if errors.Is(err, unix.ENOENT) {
			// A dangling link exists, but its target cannot be identified.
			if errors.Is(retryInterrupted(func() error { return unix.Lstat(root, &st) }), unix.ENOENT) {
				continue
			}
		}
		if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return ErrDestination
		}
		protected = append(protected, st)
	}
	dir, err := outputDir(ctx, out, protected)
	if err != nil {
		return err
	}
	defer func() {
		if unix.Close(dir) != nil {
			err = errors.Join(err, ErrOutput)
		}
	}()
	if err := outsideProtected(dir, protected); err != nil {
		return err
	}
	return fn(&Destination{db: db, dir: dir, out: out, protected: protected, publish: publish})
}

func outputDir(ctx context.Context, out string, protected []unix.Stat_t) (int, error) {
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
		return -1, ErrDestination
	}
	defer func() { _ = unix.Close(base) }()
	if err := outsideProtected(base, protected); err != nil {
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
		return ErrOutput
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
func outsideProtected(dir int, protected []unix.Stat_t) error {
	current, err := statFD(dir)
	if err != nil {
		return ErrDestination
	}
	fd := dir
	defer func() {
		if fd != dir {
			_ = unix.Close(fd)
		}
	}()
	for {
		for _, root := range protected {
			if sameFile(current, root) {
				return ErrDestination
			}
		}
		parent, err := openAt(fd, "..", dirFlags, 0)
		if err != nil {
			return ErrDestination
		}
		if fd != dir {
			_ = unix.Close(fd)
		}
		fd = parent
		next, err := statFD(fd)
		if err != nil {
			return ErrDestination
		}
		if sameFile(current, next) {
			return nil
		}
		current = next
	}
}
