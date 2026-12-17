package cli

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// doctorRow is the doctor report with its text form; its JSON is the
// store's (docs/output.md, "Doctor").
type doctorRow store.Report

// runDoctor prints the report on stdout even when a check failed, then
// returns the error so the exit code says which check.
func runDoctor(ctx context.Context, e *env, _ *options, _ []string) error {
	rep, err := store.Doctor(ctx, e.dbDir)
	w := output.NewWriter(e.stdout, e.format, "doctor", e.loc)
	if werr := w.Result(doctorRow(rep)); werr != nil {
		return errors.Join(werr, err)
	}
	if err != nil {
		if aerr := w.Abort(codeFor(ctx, err)); aerr != nil {
			return errors.Join(aerr, err)
		}
		return err
	}
	return w.Close(false)
}

// WriteText prints one "name  value" line per field.
func (r doctorRow) WriteText(l *output.Line) {
	row := func(name, value string) {
		l.Padded(name, 16)
		l.Text(value)
		l.NewLine()
	}
	row("access", yesNo(r.Access))
	row("chat_storage", yesNo(r.ChatStorage))
	row("lid", r.LID)
	row("schema_ok", yesNo(r.SchemaOK))
	if len(r.MissingRequired) > 0 {
		row("missing_required", strings.Join(r.MissingRequired, ", "))
	}
	if len(r.MissingOptional) > 0 {
		row("missing_optional", strings.Join(r.MissingOptional, ", "))
	}
	row("chats", countText(r.Chats))
	row("messages", countText(r.Messages))
	row("has_store_id", yesNo(r.HasStoreID))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func countText(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatInt(*n, 10)
}
