package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

type session struct {
	pk        int64
	jid, name sql.NullString
}

func (s *Store) chat(c session) Chat {
	id := strings.TrimSpace(c.jid.String)
	if id == "" {
		id = "pk:" + strconv.FormatInt(c.pk, 10)
	}
	return Chat{ID: id, Name: realName(c.name.String), Phone: s.phone(id), Kind: chatKind(id)}
}

// Chats streams sessions newest first. An extra matching row, not merely
// reaching Max, establishes truncation.
func (s *Store) Chats(ctx context.Context, f ChatFilter, emit func(Chat) error) (bool, error) {
	const query = `SELECT c.Z_PK, c.ZCONTACTJID, c.ZPARTNERNAME, stats.latest, stats.total
		FROM ZWACHATSESSION AS c
		LEFT JOIN (
			SELECT ZCHATSESSION, MAX(ZMESSAGEDATE) AS latest, COUNT(*) AS total
			FROM ZWAMESSAGE GROUP BY ZCHATSESSION
		) AS stats ON stats.ZCHATSESSION = c.Z_PK
		ORDER BY stats.latest DESC, c.Z_PK ASC`
	truncated := false
	emitted := 0
	err := visit(ctx, s.db, query, nil, func(rows *sql.Rows) (bool, error) {
		var c session
		var latest *float64
		var count sql.NullInt64
		if err := rows.Scan(&c.pk, &c.jid, &c.name, &latest, &count); err != nil {
			return false, dbError(ctx, err)
		}
		chat := s.chat(c)
		if f.Kind != "" && chat.Kind != f.Kind {
			return true, nil
		}
		if f.Max > 0 && emitted == f.Max {
			truncated = true
			return false, nil
		}
		chat.LastMessageAt = displayTime(latest)
		chat.MessageCount = count.Int64
		emitted++
		return true, emit(chat)
	})
	return truncated, err
}

// resolve ranks exact matches over phone aliases. Count candidates at the
// best rank only, so even several aliases cannot obscure an exact id.
func (s *Store) resolve(ctx context.Context, selector string) (session, error) {
	const query = "SELECT Z_PK, ZCONTACTJID, ZPARTNERNAME FROM ZWACHATSESSION"
	if raw, ok := strings.CutPrefix(selector, "pk:"); ok {
		pk, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return session{}, ErrNotFound
		}
		var c session
		err = s.db.QueryRowContext(ctx, query+" WHERE Z_PK = ?", pk).Scan(&c.pk, &c.jid, &c.name)
		if errors.Is(err, sql.ErrNoRows) {
			return session{}, ErrNotFound
		}
		return c, dbError(ctx, err)
	}
	if strings.TrimSpace(selector) == "" {
		return session{}, ErrNotFound
	}
	var exact, alias session
	var exactCount, aliasCount int
	var phone string
	if d := domain(selector); d == "s.whatsapp.net" || d == "c.us" {
		phone = account(selector, false)
	}
	err := visit(ctx, s.db, query, nil, func(rows *sql.Rows) (bool, error) {
		var c session
		if err := rows.Scan(&c.pk, &c.jid, &c.name); err != nil {
			return false, dbError(ctx, err)
		}
		jid := strings.TrimSpace(c.jid.String)
		if jid == selector {
			exact, exactCount = c, exactCount+1
		} else if phone != "" && domain(jid) == "lid" && s.phones[account(jid, true)] == phone {
			alias, aliasCount = c, aliasCount+1
		}
		return exactCount < 2, nil
	})
	switch {
	case err != nil:
		return session{}, err
	case exactCount == 1:
		return exact, nil
	case exactCount > 1 || aliasCount > 1:
		return session{}, ErrAmbiguous
	case aliasCount == 1:
		return alias, nil
	default:
		return session{}, ErrNotFound
	}
}
