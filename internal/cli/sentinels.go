package cli

import (
	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/snapshot"
	"github.com/omriariav/whts-cli/internal/store"
)

// sentinels maps the snapshot and store sentinel errors to what the CLI
// reports. The sentinels' own text is never printed; these messages are.
var sentinels = []sentinel{
	{snapshot.ErrAccess, output.New(output.CodeNoAccess, "cannot read the WhatsApp folder")},
	{snapshot.ErrMissing, output.New(output.CodeSourceMissing, "WhatsApp folder or database not found")},
	{snapshot.ErrUnstable, output.New(output.CodeSnapshotUnstable, "the database kept changing while it was copied")},
	{snapshot.ErrIO, output.New(output.CodeIO, "cannot read or copy the database")},
	{snapshot.ErrCleanup, output.New(output.CodeCleanupFailed, "cannot remove the private copy of the database")},
	{store.ErrSchema, output.New(output.CodeSchemaUnrecognised, "required tables or columns are missing")},
	{store.ErrNotFound, output.New(output.CodeNotFound, "no chat matches")},
	{store.ErrAmbiguous, output.New(output.CodeAmbiguous, "more than one chat matches")},
}
