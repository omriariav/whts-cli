package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/omriariav/whts-cli/internal/snapshot"
)

var (
	ErrNotFound  = errors.New("chat not found")
	ErrAmbiguous = errors.New("more than one chat matches the selector")
)

// Store is valid only during With. Reads are sequential: finish one stream
// before starting another on the same snapshot.
type Store struct {
	dir    string
	db     *sql.DB
	schema schema
	phones map[string]string
	shared map[string]bool
}

// With opens a private snapshot and validates the required schema before fn.
// Callbacks must return data-free errors. Output errors pass through unchanged.
func With(ctx context.Context, dir string, fn func(*Store) error) error {
	return withDB(ctx, dir, snapshot.ChatStorage, func(db *sql.DB) error {
		sc, err := inspect(ctx, db, chatSchema)
		if err != nil {
			return err
		}
		if required, _ := sc.missing(chatSchema); len(required) != 0 {
			return ErrSchema
		}
		phones, err := loadPhones(ctx, dir)
		if err != nil {
			return err
		}
		shared, err := sharedIDs(ctx, db)
		if err != nil {
			return err
		}
		return fn(&Store{dir: dir, db: db, schema: sc, phones: phones, shared: shared})
	})
}

type ChatFilter struct {
	Kind    string
	NameKey string // ChatNameKey of the requested substring, empty for all names
	Max     int    // zero means unlimited
}

type MessageFilter struct {
	Since, Until *time.Time // inclusive lower bound, exclusive upper bound
	Max          int        // zero means unlimited, otherwise keep the newest Max
}

type Chat struct {
	ID            string     `json:"id"`
	Phone         *string    `json:"phone"`
	Name          *string    `json:"name"`
	Kind          string     `json:"kind"`
	LastMessageAt *time.Time `json:"last_message_at"`
	MessageCount  int64      `json:"message_count"`
}

type Message struct {
	ID         string      `json:"id"`
	ChatID     string      `json:"chat_id"`
	Time       *time.Time  `json:"time"`
	FromMe     bool        `json:"from_me"`
	Sender     *Sender     `json:"sender"`
	Type       string      `json:"type"`
	RawType    *int64      `json:"raw_type"`
	Text       *string     `json:"text"`
	Attachment *Attachment `json:"attachment"`
}

type Sender struct {
	ID    *string `json:"id"`
	Phone *string `json:"phone"`
	Name  *string `json:"name"`
}

type Attachment struct {
	Kind      string  `json:"kind"`
	Status    string  `json:"status"` // set by the media resolver
	FileName  *string `json:"file_name"`
	MIMEType  *string `json:"mime_type"`
	SizeBytes *int64  `json:"size_bytes"`
	Title     *string `json:"title"`
	// StoredPath is untrusted input for internal media resolution only.
	// Never print, log or include it in an error.
	StoredPath string `json:"-"`
}

const coreEpoch = 978307200

// Core Data seconds for the four-digit JSON years, with an exclusive upper
// bound. Null out unprintable dates before aggregation, ordering or display.
var (
	firstSecond   = time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC).Unix() - coreEpoch
	endSecond     = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC).Unix() - coreEpoch
	printableDate = fmt.Sprintf("CASE WHEN m.ZMESSAGEDATE >= %d AND m.ZMESSAGEDATE < %d THEN CAST(m.ZMESSAGEDATE AS REAL) END", firstSecond, endSecond)
)

// Round down only after SQLite has filtered and sorted the original values.
func displayTime(seconds *float64) *time.Time {
	if seconds == nil || math.IsNaN(*seconds) || *seconds < float64(firstSecond) || *seconds >= float64(endSecond) {
		return nil
	}
	t := time.Unix(int64(math.Floor(*seconds))+coreEpoch, 0).UTC()
	return &t
}

// visit keeps the query and its error classification separate from errors
// returned by a consumer. A false continuation stops without another Next.
func visit(ctx context.Context, db *sql.DB, query string, args []any, row func(*sql.Rows) (bool, error)) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return dbError(ctx, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		more, err := row(rows)
		if err != nil || !more {
			return err
		}
	}
	return dbError(ctx, rows.Err())
}
