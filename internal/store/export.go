package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/omriariav/whts-cli/internal/media"
	"github.com/omriariav/whts-cli/internal/snapshot"
)

var (
	ErrDestination = media.ErrDestination
	ErrOutput      = media.ErrOutput
	decimalID      = regexp.MustCompile(`^[0-9]+$`)
)

type ExportFilter struct {
	Since, Until *time.Time
	// ProtectedDirs adds application directories to the automatically protected database directory.
	ProtectedDirs []string
}

type ExportResult struct {
	MessageID  string  `json:"message_id"`
	ChatID     string  `json:"chat_id"`
	Status     string  `json:"status"`
	OutputPath *string `json:"output_path"`
	SizeBytes  *int64  `json:"size_bytes"`
}

// ExportMedia selects one message by decimal id or all attachments in a
// chat's time range. A known selection with no attachments emits nothing.
// As with Messages, emit must return data-free errors.
func (s *Store) ExportMedia(ctx context.Context, selector, out string, f ExportFilter, emit func(ExportResult) error) error {
	chatID, filter, err := s.exportSelection(ctx, selector, f)
	if err != nil {
		return err
	}
	err = media.WithDestination(ctx, s.dir, out, f.ProtectedDirs, func(dst *media.Destination) error {
		if !s.schema.has("ZWAMESSAGE", "ZMEDIAITEM") || !s.schema.has("ZWAMEDIAITEM", "Z_PK") {
			return nil
		}
		// Fetch only the attachment fields needed to copy. Never use an
		// earlier status check as authorization to open a file.
		path, size := "NULL", "NULL"
		if s.schema.has("ZWAMEDIAITEM", "ZMEDIALOCALPATH") {
			path = "a.ZMEDIALOCALPATH"
		}
		if s.schema.has("ZWAMEDIAITEM", "ZFILESIZE") {
			size = "a.ZFILESIZE"
		}
		query := "SELECT m.Z_PK, " + path + ", " + size + " FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM a ON a.Z_PK=m.ZMEDIAITEM " + filter.where + " ORDER BY " + filter.order + ", m.Z_PK"
		return visit(ctx, s.db, query, filter.args, func(rows *sql.Rows) (bool, error) {
			var id int64
			var stored sql.NullString
			var recorded *int64
			if err := rows.Scan(&id, &stored, &recorded); err != nil {
				return false, dbError(ctx, err)
			}
			r, err := dst.Copy(ctx, stored.String, recorded)
			if err != nil {
				return false, err
			}
			return true, emit(ExportResult{MessageID: strconv.FormatInt(id, 10), ChatID: chatID, Status: r.Status, OutputPath: r.OutputPath, SizeBytes: r.SizeBytes})
		})
	})
	if errors.Is(err, media.ErrIO) {
		if errors.Is(err, ErrOutput) {
			return errors.Join(snapshot.ErrIO, ErrOutput, ctx.Err())
		}
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), snapshot.ErrIO)
		}
		return snapshot.ErrIO
	}
	return err
}

func (s *Store) exportSelection(ctx context.Context, selector string, f ExportFilter) (string, predicate, error) {
	if !decimalID.MatchString(selector) {
		c, err := s.resolve(ctx, selector)
		if err != nil {
			return "", predicate{}, err
		}
		filter, err := s.rangeFilter(ctx, c.pk, MessageFilter{Since: f.Since, Until: f.Until})
		return s.chat(c).ID, filter, err
	}
	id, err := strconv.ParseInt(selector, 10, 64)
	if err != nil {
		return "", predicate{}, ErrNotFound
	}
	// Resolve independently of the media join: an existing text-only
	// message is different from an unknown message.
	var c session
	err = s.db.QueryRowContext(ctx, `SELECT c.Z_PK, c.ZCONTACTJID FROM ZWAMESSAGE m
		JOIN ZWACHATSESSION c ON c.Z_PK=m.ZCHATSESSION WHERE m.Z_PK=?`, id).Scan(&c.pk, &c.jid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", predicate{}, ErrNotFound
	}
	if err != nil {
		return "", predicate{}, dbError(ctx, err)
	}
	return s.chat(c).ID, predicate{where: "WHERE m.Z_PK = ?", order: "m.ZMESSAGEDATE", args: []any{id}}, nil
}
