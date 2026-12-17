//go:build darwin

// Command renamehelper renames or swaps two paths with renamex_np, the call behind
// RENAME_SWAP. The guard tests run it inside the guard, as an agent could. It lives
// under testdata so that go build ./... and the linters never see it.
package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: renamehelper plain|swap|excl FROM TO")
		os.Exit(2)
	}
	flags := map[string]uint32{"plain": 0, "swap": unix.RENAME_SWAP, "excl": unix.RENAME_EXCL}
	flag, ok := flags[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, "unknown mode")
		os.Exit(2)
	}
	if err := unix.RenamexNp(os.Args[2], os.Args[3], flag); err != nil {
		fmt.Fprintln(os.Stderr, "renamex_np:", err)
		os.Exit(1)
	}
}
