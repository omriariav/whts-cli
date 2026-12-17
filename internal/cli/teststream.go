//go:build whtstest

package cli

import (
	"context"
	"os"

	"github.com/omriariav/whts-cli/internal/output"
)

// This file is compiled only with -tags whtstest. It adds a hidden command
// that streams records forever (or up to --max) through the real writer, so
// tests can run the real binary against a closed pipe or a signal. Like a
// real command it creates a private temporary directory under --db-dir and
// removes it on the way out; a test checks that it is gone.

type streamItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func (s streamItem) WriteText(l *output.Line) {
	l.Text(s.ID)
	l.Body(s.Text)
}

func init() {
	commands = append(commands, command{
		name:   "__stream",
		hidden: true,
		flags:  maxFlag,
		run:    runStream,
	})
}

func runStream(ctx context.Context, e *env, o *options, _ []string) error {
	dir, err := os.MkdirTemp(e.dbDir, "snapshot-")
	if err != nil {
		return output.Wrap(err, output.CodeIO, "cannot create temporary directory")
	}
	defer func() { _ = os.RemoveAll(dir) }()

	w := output.NewWriter(e.stdout, e.format, "__stream", e.loc)
	for i := int64(0); !o.maxSet || i < o.max; i++ {
		if err := ctx.Err(); err != nil {
			_ = w.Abort(output.CodeInterrupted)
			return err
		}
		if err := w.Item(streamItem{ID: "m" + itoa(i), Text: "invented test message"}); err != nil {
			return err
		}
	}
	return w.Close(false)
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}
