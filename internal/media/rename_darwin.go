package media

import "golang.org/x/sys/unix"

func publish(dir int, temp, name string) error {
	return unix.RenameatxNp(dir, temp, dir, name, unix.RENAME_EXCL)
}
