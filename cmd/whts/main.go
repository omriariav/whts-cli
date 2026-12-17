// Command whts reads the local WhatsApp Desktop database on macOS and prints
// chats and messages as structured output. It is read-only.
//
// Not affiliated with, endorsed by or supported by WhatsApp or Meta.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/omriariav/whts-cli/internal/cli"
)

func main() {
	// Writes to a closed stdout must return EPIPE instead of killing the
	// process, so deferred cleanup (the private database copy) always runs.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := cli.Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	// The only exit point: every deferred cleanup has returned by now.
	os.Exit(code)
}
