package snapshot

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Run in an isolated test process. The caller owns process signal handling.
func TestSignalCleanupHarness(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			dir, _ := setup(t)
			write(t, filepath.Join(dir, ChatStorage), []byte("fixture"))
			ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			err := With(ctx, dir, ChatStorage, func(path string) error {
				if _, err := os.Stat(path); err != nil {
					t.Fatal(err)
				}
				self, err := os.FindProcess(os.Getpid())
				if err != nil {
					t.Fatal(err)
				}
				if err := self.Signal(sig); err != nil {
					t.Fatal(err)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(5 * time.Second):
					t.Fatal("signal was not received")
					return nil
				}
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}
