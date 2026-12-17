package cli

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// protectedDirs are the WhatsApp application folders, relative to the
// home directory, that export-media never writes into. The --db-dir folder
// is protected by the store itself.
var protectedDirs = []string{
	defaultDBDir,
	filepath.Join("Library", "Containers", "net.whatsapp.WhatsApp"),
}

// runExport copies the attachments of one message or of a chat's time
// range into --out and prints one result per attachment.
func runExport(ctx context.Context, e *env, o *options, args []string) error {
	if o.out == "" {
		return output.New(output.CodeUsage, "missing --out")
	}
	if isMessageID(args[0]) && (o.since != nil || o.until != nil || o.daysSet) {
		return output.New(output.CodeUsage, "--since, --until and --days select a chat's messages, not one message")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return output.Wrap(err, output.CodeSourceMissing, "cannot find the home directory")
	}
	f := store.ExportFilter{Since: o.since, Until: o.until}
	for _, d := range protectedDirs {
		f.ProtectedDirs = append(f.ProtectedDirs, filepath.Join(home, d))
	}
	if o.daysSet {
		since := daysStart(time.Now(), o.days)
		f.Since = &since
	}
	return readList(ctx, e, o, "export-media", func(s *store.Store, w *output.Writer) (bool, error) {
		return false, s.ExportMedia(ctx, args[0], o.out, f, func(r store.ExportResult) error {
			return w.Item(exportRow(r))
		})
	})
}

// isMessageID reports whether a selector is a message id: a bare decimal
// number, as the store reads it. Chat ids never are (JIDs hold "@", the
// fallback is "pk:N").
func isMessageID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

type exportRow store.ExportResult

// WriteText prints a result as
//
//	copied   4211  out/photo.jpg
//	pending  4212  -
func (r exportRow) WriteText(l *output.Line) {
	l.Padded(r.Status, 7)
	l.Text(r.MessageID)
	if r.OutputPath != nil {
		l.Text(*r.OutputPath)
	} else {
		l.Text("-")
	}
}
