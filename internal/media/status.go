// Package media checks untrusted attachment paths relative to the selected
// database directory. Neither the path nor OS errors belong in output.
package media

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	Available = "available"
	Pending   = "pending"
	Missing   = "missing"
	Refused   = "refused"
)

// Status inspects metadata only. It never opens the leaf, even when the
// database claims it names a regular file.
func Status(dbDir, storedPath string, size *int64) string {
	if storedPath == "" {
		return Pending
	}
	return withParent(dbDir, storedPath, func(parent int, leaf string) string {
		var st unix.Stat_t
		if err := retryInterrupted(func() error { return unix.Fstatat(parent, leaf, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			return failure(err)
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return Refused
		}
		if size != nil && st.Size < *size {
			return Pending
		}
		return Available
	})
}

func failure(err error) string {
	if errors.Is(err, unix.ENOENT) {
		return Missing
	}
	return Refused
}

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK

// withParent anchors the walk at the caller's database directory. Each lookup
// below it is a single component, including Message. Keep the parent pinned
// for fn. Export must use openat there with O_NOFOLLOW and O_NONBLOCK and
// fstat the opened descriptor, never reopen a path based on Status.
func withParent(dbDir, storedPath string, fn func(parent int, leaf string) string) string {
	db, err := openDirectory(dbDir)
	if err != nil {
		return failure(err)
	}
	defer func() { _ = unix.Close(db) }()
	return withParentAt(db, storedPath, fn)
}

// openDirectory follows links only for paths supplied by the caller.
func openDirectory(dir string) (int, error) {
	return openAt(unix.AT_FDCWD, dir, dirFlags&^unix.O_NOFOLLOW, 0)
}

func withParentAt(db int, storedPath string, fn func(parent int, leaf string) string) string {
	if storedPath == "" || strings.HasPrefix(storedPath, "/") || strings.ContainsAny(storedPath, "\x00\\") ||
		(len(storedPath) >= 3 && storedPath[1:3] == ":/") {
		return Refused
	}
	parts := strings.Split(storedPath, "/")
	leaf := parts[len(parts)-1]
	if leaf == "" || leaf == "." {
		return Refused
	}
	// Validate the entire path first. Even a nonexistent ancestor must not
	// mask an attempt to traverse out of the media directory.
	for _, part := range parts {
		if part == ".." {
			return Refused
		}
	}
	parent, err := openAt(db, "Message", dirFlags, 0)
	if err != nil {
		return failure(err)
	}
	defer func() { _ = unix.Close(parent) }()
	for _, part := range parts[:len(parts)-1] {
		if part == "" || part == "." {
			continue
		}
		next, err := openAt(parent, part, dirFlags, 0)
		if err != nil {
			return failure(err)
		}
		_ = unix.Close(parent)
		parent = next
	}
	return fn(parent, leaf)
}

func retryInterrupted(call func() error) error {
	for {
		if err := call(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func openAt(parent int, name string, flags int, mode uint32) (int, error) {
	var fd int
	err := retryInterrupted(func() error {
		var err error
		fd, err = unix.Openat(parent, name, flags, mode)
		return err
	})
	return fd, err
}
