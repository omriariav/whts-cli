package snapshot

import "golang.org/x/sys/unix"

func clone(src, dst string) error {
	return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)
}
