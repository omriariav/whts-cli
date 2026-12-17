package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

func coreSeconds(t time.Time) float64 {
	return float64(t.Unix()-coreEpoch) + float64(t.Nanosecond())/1e9
}

type names struct {
	saved, push, aliases map[string]string
}

// Read the two directories once per group stream. They depend on contacts,
// never on the number of messages, and duplicates cannot multiply a result.
func (s *Store) loadNames(ctx context.Context) (names, error) {
	n := names{saved: map[string]string{}, push: map[string]string{}, aliases: nameAliases(s.phones)}
	load := func(query string, dst map[string]string, directOnly bool) error {
		return visit(ctx, s.db, query, nil, func(rows *sql.Rows) (bool, error) {
			var key, value sql.NullString
			if err := rows.Scan(&key, &value); err != nil {
				return false, dbError(ctx, err)
			}
			id := strings.TrimSpace(key.String)
			if id != "" && dst[id] == "" && (!directOnly || chatKind(id) == "direct") {
				if name := realName(value.String); name != nil {
					dst[id] = *name
				}
			}
			return true, nil
		})
	}
	if err := load("SELECT ZCONTACTJID, ZPARTNERNAME FROM ZWACHATSESSION ORDER BY Z_PK", n.saved, true); err != nil {
		return names{}, err
	}
	if s.schema.has("ZWAPROFILEPUSHNAME", "ZJID") && s.schema.has("ZWAPROFILEPUSHNAME", "ZPUSHNAME") {
		if err := load("SELECT ZJID, ZPUSHNAME FROM ZWAPROFILEPUSHNAME ORDER BY ZJID, ZPUSHNAME", n.push, false); err != nil {
			return names{}, err
		}
	}
	return n, nil
}

// Messages streams one chat in chronological order. Both the filter and the
// newest-N selection operate on stored timestamps before display conversion.
func (s *Store) Messages(ctx context.Context, selector string, f MessageFilter, emit func(Message) error) (bool, error) {
	c, err := s.resolve(ctx, selector)
	if err != nil {
		return false, err
	}
	chat := s.chat(c)
	jid := strings.TrimSpace(c.jid.String)
	var directory names
	if chat.Kind != "direct" {
		directory, err = s.loadNames(ctx)
		if err != nil {
			return false, err
		}
	}
	filter := rangeFilter(c.pk, f)
	truncated := false
	if f.Max > 0 {
		// Test for one more key on this immutable snapshot. Keep the
		// descending selection narrow even for large message bodies.
		check := "SELECT EXISTS(SELECT m.Z_PK FROM ZWAMESSAGE m " + filter.where + " LIMIT ? OFFSET ?)"
		args := append(filter.args, 1, f.Max)
		if err := s.db.QueryRowContext(ctx, check, args...).Scan(&truncated); err != nil {
			return false, dbError(ctx, err)
		}
		if truncated {
			filter.where = "WHERE m.Z_PK IN (SELECT m.Z_PK FROM ZWAMESSAGE m " + filter.where + " ORDER BY m.ZMESSAGEDATE DESC, m.Z_PK DESC LIMIT ?)"
			filter.args = append(filter.args, f.Max)
		}
	}
	query := s.schema.messageSelect() + " " + filter.where + " ORDER BY m.ZMESSAGEDATE, m.Z_PK"
	err = visit(ctx, s.db, query, filter.args, func(rows *sql.Rows) (bool, error) {
		var r messageRow
		if err := scanMessage(rows, &r); err != nil {
			return false, dbError(ctx, err)
		}
		return true, emit(s.message(chat, jid, directory, r))
	})
	return truncated, err
}

type predicate struct {
	where string
	args  []any
}

func rangeFilter(pk int64, f MessageFilter) predicate {
	p := predicate{where: "WHERE m.ZCHATSESSION = ?", args: []any{pk}}
	if f.Since != nil {
		p.where += " AND m.ZMESSAGEDATE >= ?"
		p.args = append(p.args, coreSeconds(*f.Since))
	}
	if f.Until != nil {
		p.where += " AND m.ZMESSAGEDATE < ?"
		p.args = append(p.args, coreSeconds(*f.Until))
	}
	return p
}

// Use only fixed projections and join clauses. A missing optional column
// becomes SQL NULL, keeping the scan order independent of schema version.
func (s schema) messageSelect() string {
	fields, joins := s.messageColumns()
	return "SELECT " + strings.Join(fields, ", ") + " FROM ZWAMESSAGE m" + joins
}

// messageColumns returns the projection scanned into a messageRow and the
// joins it needs, with ZWAMESSAGE as m.
func (s schema) messageColumns() (fields []string, joins string) {
	fields = []string{"m.Z_PK", "CAST(m.ZMESSAGEDATE AS REAL)", "m.ZISFROMME", "m.ZTEXT"}
	add := func(enabled bool, table, alias string, cols ...string) {
		for _, col := range cols {
			expr := "NULL"
			if enabled && s.has(table, col) {
				expr = alias + "." + col
			}
			fields = append(fields, expr)
		}
	}
	add(true, "ZWAMESSAGE", "m", "ZMESSAGETYPE", "ZFROMJID")
	member := s.has("ZWAMESSAGE", "ZGROUPMEMBER") && s.has("ZWAGROUPMEMBER", "Z_PK")
	if member {
		joins += " LEFT JOIN ZWAGROUPMEMBER g ON g.Z_PK = m.ZGROUPMEMBER"
	}
	add(member, "ZWAGROUPMEMBER", "g", "ZMEMBERJID", "ZCONTACTNAME")
	media := s.has("ZWAMESSAGE", "ZMEDIAITEM") && s.has("ZWAMEDIAITEM", "Z_PK")
	if media {
		joins += " LEFT JOIN ZWAMEDIAITEM a ON a.Z_PK = m.ZMEDIAITEM"
	}
	add(media, "ZWAMEDIAITEM", "a", "Z_PK", "ZMEDIALOCALPATH", "ZTITLE", "ZVCARDSTRING", "ZFILESIZE")
	return fields, joins
}

// scanMessage scans the messageColumns projection, then extra destinations.
func scanMessage(rows *sql.Rows, r *messageRow, extra ...any) error {
	dest := []any{&r.pk, &r.date, &r.fromMe, &r.text, &r.rawType, &r.fromJID, &r.memberID, &r.memberName,
		&r.mediaPK, &r.path, &r.title, &r.mime, &r.size}
	return rows.Scan(append(dest, extra...)...)
}
