package media

import "golang.org/x/sys/unix"

func publish(dir int, temp, name string) error {
	return unix.Renameat2(dir, temp, dir, name, unix.RENAME_NOREPLACE)
}
