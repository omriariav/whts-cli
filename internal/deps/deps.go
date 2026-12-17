//go:build tools

// Package deps pins the module's planned runtime dependencies in go.mod until
// the packages that use them land. It is excluded from every normal build.
package deps

import (
	_ "golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)
