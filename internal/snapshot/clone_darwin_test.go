package snapshot

import (
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestProtectedSource(t *testing.T) {
	for _, kind := range []string{"immutable", "ACL"} {
		t.Run(kind, func(t *testing.T) {
			dir, _ := setup(t)
			path := filepath.Join(dir, ChatStorage)
			write(t, path, []byte("fixture"))
			if kind == "immutable" {
				if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
					t.Skip(err)
				}
				t.Cleanup(func() {
					if err := unix.Chflags(path, 0); err != nil {
						t.Error(err)
					}
				})
			} else {
				if out, err := exec.Command("/bin/chmod", "+a", "everyone deny delete", path).CombinedOutput(); err != nil {
					t.Skipf("ACL unavailable: %v %s", err, out)
				}
				t.Cleanup(func() {
					if err := exec.Command("/bin/chmod", "-N", path).Run(); err != nil {
						t.Error(err)
					}
				})
			}
			err := With(t.Context(), dir, ChatStorage, func(dst string) error {
				mode(t, dst, 0600)
				if string(read(t, dst)) != "fixture" {
					t.Fatal("copy unreadable")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
