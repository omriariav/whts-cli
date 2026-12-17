package snapshot

import "golang.org/x/sys/unix"

func clone(src, dst string) error {
	// Clones can inherit flags that prevent chmod or unlink. Fall back to
	// copying the bytes in that case. Do not request CLONE_ACL.
	var st unix.Stat_t
	if err := unix.Lstat(src, &st); err != nil {
		return err
	}
	const protected = unix.UF_IMMUTABLE | unix.UF_APPEND | unix.SF_IMMUTABLE | unix.SF_APPEND | unix.SF_NOUNLINK
	if st.Flags&protected != 0 {
		return unix.ENOTSUP
	}
	return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW|unix.CLONE_NOOWNERCOPY)
}
