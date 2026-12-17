package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/omriariav/whts-cli/internal/snapshot"
)

// Report contains shareable diagnostic facts only. Nil counts mean unknown.
type Report struct {
	Access          bool     `json:"access"`
	ChatStorage     bool     `json:"chat_storage"`
	LID             string   `json:"lid"`
	SchemaOK        bool     `json:"schema_ok"`
	MissingRequired []string `json:"missing_required"`
	MissingOptional []string `json:"missing_optional"`
	Chats           *int64   `json:"chats"`
	Messages        *int64   `json:"messages"`
	HasStoreID      bool     `json:"has_store_id"`
}

// Doctor returns whatever could be established even on error. A problem
// with the optional identity mapping database alone is never fatal.
func Doctor(ctx context.Context, dir string) (Report, error) {
	r := Report{LID: "unreadable", MissingRequired: []string{}, MissingOptional: []string{}}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		// A missing file in a searchable directory is distinct from a
		// missing folder or lack of permission to search it.
		_, err := os.Lstat(filepath.Join(dir, snapshot.ChatStorage))
		r.Access = err == nil || errors.Is(err, os.ErrNotExist)
	}
	err := withDB(ctx, dir, snapshot.ChatStorage, func(db *sql.DB) error {
		r.ChatStorage = true
		return r.inspectChat(ctx, db)
	})
	if ctx.Err() == nil {
		var lidErr error
		r.LID, lidErr = inspectLID(ctx, dir)
		// Failure to delete a private copy matters even for an optional DB.
		if errors.Is(lidErr, snapshot.ErrCleanup) {
			err = errors.Join(err, snapshot.ErrCleanup)
		}
	}
	if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = errors.Join(err, ctx.Err())
	}
	return r, err
}

func (r *Report) inspectChat(ctx context.Context, db *sql.DB) error {
	s, err := inspect(ctx, db, chatSchema)
	if err != nil {
		return err
	}
	r.MissingRequired, r.MissingOptional = s.missing(chatSchema)
	r.SchemaOK = len(r.MissingRequired) == 0

	// Keep independent counts even when a required table or column is missing.
	var firstErr error
	if s["ZWACHATSESSION"] != nil {
		r.Chats, firstErr = count(ctx, db, "SELECT count(*) FROM ZWACHATSESSION")
	}
	if s["ZWAMESSAGE"] != nil {
		r.Messages, err = count(ctx, db, "SELECT count(*) FROM ZWAMESSAGE")
		if firstErr == nil {
			firstErr = err
		}
	}
	if s.has("Z_METADATA", "Z_UUID") {
		id, err := storeID(ctx, db)
		r.HasStoreID = err == nil && id != ""
		if firstErr == nil {
			firstErr = err
		}
	}
	if !r.SchemaOK {
		return ErrSchema
	}
	return firstErr
}

func count(ctx context.Context, db *sql.DB, query string) (*int64, error) {
	var n int64
	if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return nil, dbError(ctx, err)
	}
	return &n, nil
}

func inspectLID(ctx context.Context, dir string) (string, error) {
	err := withDB(ctx, dir, snapshot.LID, func(db *sql.DB) error {
		s, err := inspect(ctx, db, lidSchema)
		if err != nil {
			return err
		}
		if missing, _ := s.missing(lidSchema); len(missing) != 0 {
			return ErrSchema
		}
		return nil
	})
	switch {
	case err == nil:
		return "ok", err
	case errors.Is(err, snapshot.ErrMissing):
		return "absent", err
	case errors.Is(err, ErrSchema):
		return "unrecognised", err
	default:
		return "unreadable", err
	}
}
