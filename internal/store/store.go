// Package store reads SQLite databases exclusively through private snapshots.
package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"

	"github.com/omriariav/whts-cli/internal/snapshot"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var ErrSchema = errors.New("database schema not recognised")

// Keep the connection lifetime inside the snapshot lifetime, including on
// panic or cancellation. Callbacks must use ctx for queries, classify SQL
// failures at the call site with dbError, and only return data-free errors.
// Caller errors such as a closed output pipe pass through unchanged.
func withDB(ctx context.Context, dir, name string, fn func(*sql.DB) error) error {
	return snapshot.With(ctx, dir, name, func(path string) (err error) {
		uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)"}
		db, err := sql.Open("sqlite", uri.String())
		if err != nil {
			return dbError(ctx, err)
		}
		db.SetMaxOpenConns(1)
		defer func() {
			if closeErr := db.Close(); closeErr != nil && err == nil {
				err = snapshot.ErrIO
			}
		}()
		return fn(db)
	})
}

// SQLite errors may contain schema text and paths. Never wrap them.
func dbError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	var e *sqlite.Error
	if errors.As(err, &e) {
		switch e.Code() & 0xff {
		case sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT:
			return ErrSchema
		}
	}
	return snapshot.ErrIO
}
