package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	Copied = "copied"
	Exists = "exists"
)

type Result struct {
	Status     string
	OutputPath *string
	SizeBytes  *int64
}

// Copy makes a fresh decision using the actual opened source, never a
// previous Status result. An unavailable source does not abort a batch.
func (d *Destination) Copy(ctx context.Context, storedPath string, size *int64) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if storedPath == "" {
		return Result{Status: Pending}, nil
	}
	var src *os.File
	var info unix.Stat_t
	status := withParentAt(d.db, storedPath, func(parent int, leaf string) string {
		var err error
		src, info, err = openRegular(parent, leaf)
		if err != nil {
			return failure(err)
		}
		return Available
	})
	if status != Available {
		return Result{Status: status}, nil
	}
	defer func() { _ = src.Close() }()
	if size != nil && info.Size < *size {
		return Result{Status: Pending}, nil
	}
	if err := outsideProtected(d.dir, d.protected); err != nil {
		return Result{}, err
	}
	return d.install(ctx, src, info, safeName(storedPath))
}

var errNotRegular = errors.New("not a regular file")

// Avoid opening known devices and pipes. The no-follow, nonblocking open
// and the descriptor check are authoritative even if the entry changed.
func openRegular(parent int, name string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	if err := retryInterrupted(func() error { return unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return nil, st, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, st, errNotRegular
	}
	fd, err := openAt(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, st, err
	}
	actual, err := statFD(fd)
	if err != nil {
		_ = unix.Close(fd)
		return nil, st, err
	}
	if actual.Mode&unix.S_IFMT != unix.S_IFREG || !sameFile(st, actual) {
		_ = unix.Close(fd)
		return nil, st, errNotRegular
	}
	return os.NewFile(uintptr(fd), "media"), actual, nil
}

func safeName(storedPath string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || strings.ContainsRune("/\\:", r) {
			return -1
		}
		return r
	}, path.Base(storedPath))
	name = strings.TrimLeftFunc(strings.TrimSpace(name), func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	if name == "" {
		return "attachment"
	}
	if strings.HasPrefix(name, "-") {
		name = "_" + name
	}
	// Reserve space for collision suffixes and keep a short extension.
	const limit = 180
	if len(name) <= limit {
		return name
	}
	ext := path.Ext(name)
	if len(ext) > 32 {
		ext = ""
	}
	end := limit - len(ext)
	for !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end] + ext
}

func numbered(name string, n int) string {
	if n == 1 {
		return name
	}
	ext := path.Ext(name)
	return strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(n) + ")" + ext
}

func (d *Destination) result(status, name string, size int64) Result {
	// Preserve the user's spelling. Cleaning a symlink followed by ".."
	// can describe a different directory.
	out := strings.TrimRight(d.out, "/") + "/" + name
	return Result{Status: status, OutputPath: &out, SizeBytes: &size}
}

func (d *Destination) install(ctx context.Context, src *os.File, info unix.Stat_t, base string) (result Result, err error) {
	var temp string
	defer func() {
		if temp != "" {
			if e := retryInterrupted(func() error { return unix.Unlinkat(d.dir, temp, 0) }); e != nil && !errors.Is(e, unix.ENOENT) {
				err = errors.Join(err, ErrOutput)
			}
		}
	}()
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		name := numbered(base, n)
		existing, st, lookupErr := openRegular(d.dir, name)
		if lookupErr == nil {
			equal, err := sameContent(ctx, src, info, existing, st)
			if existing.Close() != nil {
				err = errors.Join(err, ErrOutput)
			}
			if err != nil {
				return Result{}, err
			}
			if equal {
				return d.result(Exists, name, info.Size), nil
			}
			continue
		}
		if errors.Is(lookupErr, errNotRegular) || errors.Is(lookupErr, unix.ELOOP) {
			continue // a link, directory or other occupied name
		}
		if !errors.Is(lookupErr, unix.ENOENT) {
			return Result{}, ErrOutput
		}
		if temp == "" {
			filename := ".whts-" + rand.Text()
			fd, e := openAt(d.dir, filename, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
			if e != nil {
				return Result{}, ErrOutput
			}
			temp = filename
			if err := stage(ctx, src, info.Size, os.NewFile(uintptr(fd), "temporary")); err != nil {
				return Result{}, err
			}
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		current, err := statFD(int(src.Fd()))
		if err != nil {
			return Result{}, ErrIO
		}
		if current.Size != info.Size || current.Mtim != info.Mtim {
			return Result{Status: Pending}, nil
		}
		if err := outsideProtected(d.dir, d.protected); err != nil {
			return Result{}, err
		}
		err = retryInterrupted(func() error { return d.publish(d.dir, temp, name) })
		if errors.Is(err, unix.EEXIST) {
			// A concurrent exporter won the rename. Compare its bytes too.
			n--
			continue
		}
		// Never degrade to a replacing rename on unsupported volumes.
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
			return Result{}, ErrDestination
		}
		if err != nil {
			return Result{}, ErrOutput
		}
		temp = ""
		return d.result(Copied, name, info.Size), nil
	}
}

func sameContent(ctx context.Context, src *os.File, a unix.Stat_t, other *os.File, b unix.Stat_t) (bool, error) {
	if a.Size != b.Size {
		return false, nil
	}
	var left, right [32768]byte
	for offset := int64(0); offset < a.Size; {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n := min(int64(len(left)), a.Size-offset)
		if _, err := src.ReadAt(left[:n], offset); err != nil {
			return false, ErrIO
		}
		if _, err := other.ReadAt(right[:n], offset); err != nil {
			return false, ErrOutput
		}
		if !bytes.Equal(left[:n], right[:n]) {
			return false, nil
		}
		offset += n
	}
	return true, nil
}

func stage(ctx context.Context, src io.Reader, size int64, dst *os.File) (err error) {
	defer func() {
		if closeErr := dst.Close(); closeErr != nil {
			err = errors.Join(err, ErrOutput)
		}
	}()
	var buf [64 * 1024]byte
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(src, buf[:min(int64(len(buf)), size)])
		if err != nil {
			return ErrIO
		}
		if _, err := dst.Write(buf[:n]); err != nil {
			return ErrOutput
		}
		size -= int64(n)
	}
	return ctx.Err()
}
