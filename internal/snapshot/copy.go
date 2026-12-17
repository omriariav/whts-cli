package snapshot

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

type copier interface {
	copy(ctx context.Context, src, dst string, size int64) error
}

type fileCopier struct {
	clone func(string, string) error
}

func (c fileCopier) copy(ctx context.Context, src, dst string, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.clone(src, dst) == nil {
		// A clone inherits source permissions. Never chmod a cloned link.
		if _, err := regular(dst); err != nil {
			return err
		}
		return os.Chmod(dst, 0600)
	}
	// A failed clone may have left a partial destination.
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrIO
	}
	in, err := openSource(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	// #nosec G304 -- fixed database name in a newly created private directory, exclusive create.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrIO
	}
	// Bound the read even if another process keeps appending frames.
	_, err = io.CopyN(out, contextReader{ctx, in}, size)
	closeErr := out.Close()
	if errors.Is(err, io.EOF) {
		return ErrUnstable
	}
	if err != nil {
		return err
	}
	if closeErr != nil {
		return ErrIO
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(buf)
}

func openSource(path string) (*os.File, error) {
	// #nosec G304 -- the caller selects the source folder. Names are fixed and symlinks rejected.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func regular(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrIO
	}
	return info, err
}
