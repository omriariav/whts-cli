package snapshot

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func TestRestartDuringCopy(t *testing.T) {
	live := fixture.OpenLive(t, fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Messages: []fixture.Message{{WALOnly: true}}},
	}})
	setup(t)
	tries := 0
	c := copyFunc(func(ctx context.Context, src, dst string, size int64) error {
		if err := (fileCopier{fallback}).copy(ctx, src, dst, size); err != nil {
			return err
		}
		if filepath.Base(src) == ChatStorage+"-wal" {
			tries++
			if tries == 1 {
				live.RestartWAL(t)
			}
		}
		return nil
	})
	err := with(t.Context(), live.Dir, ChatStorage, c, 0, func(string) error {
		if tries != 2 {
			t.Fatalf("snapshot accepted after %d attempts", tries)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
