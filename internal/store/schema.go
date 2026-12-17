package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
)

type table struct {
	name               string
	required, optional []string
}

// All names used in reports come from these lists, never database output.
var chatSchema = []table{
	{name: "ZWACHATSESSION", required: []string{"Z_PK", "ZCONTACTJID", "ZPARTNERNAME", "ZSESSIONTYPE"}},
	{name: "ZWAMESSAGE", required: []string{"Z_PK", "ZCHATSESSION", "ZTEXT", "ZMESSAGEDATE", "ZISFROMME"},
		optional: []string{"ZMESSAGETYPE", "ZMEDIAITEM", "ZGROUPMEMBER", "ZFROMJID", "ZSTANZAID"}},
	{name: "ZWAMEDIAITEM", optional: []string{"Z_PK", "ZMEDIALOCALPATH", "ZTITLE", "ZVCARDSTRING", "ZFILESIZE"}},
	{name: "ZWAGROUPMEMBER", optional: []string{"Z_PK", "ZMEMBERJID", "ZCONTACTNAME"}},
	{name: "ZWAPROFILEPUSHNAME", optional: []string{"ZJID", "ZPUSHNAME"}},
	{name: "Z_METADATA", optional: []string{"Z_UUID"}},
}

var lidSchema = []table{
	{name: "ZWAZACCOUNT", required: []string{"ZPHONENUMBER", "ZIDENTIFIER"}},
}

type schema map[string]map[string]bool

// has reports usable columns to query builders. Doctor still inspects
// the raw column set so it can identify a missing join key precisely.
func (s schema) has(table, column string) bool {
	cols := s[table]
	if (table == "ZWAMEDIAITEM" || table == "ZWAGROUPMEMBER") && !cols["Z_PK"] {
		return false
	}
	return cols[column]
}

func inspect(ctx context.Context, db *sql.DB, tables []table) (schema, error) {
	s := schema{}
	for _, t := range tables {
		// Exclude views and virtual tables before inspecting or counting.
		// SQLite folds ASCII only. Its upper() keeps Unicode lookalikes
		// distinct from whitelisted identifiers.
		rows, err := db.QueryContext(ctx, `
			SELECT upper(c.name) FROM pragma_table_list AS t
			JOIN pragma_table_info(t.name, t.schema) AS c
			WHERE t.schema = ? AND t.type = ? AND t.name = ? COLLATE NOCASE`,
			"main", "table", t.name)
		if err != nil {
			return nil, dbError(ctx, err)
		}
		cols := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				_ = rows.Close()
				return nil, dbError(ctx, err)
			}
			cols[name] = true
		}
		if err := rows.Err(); err != nil {
			return nil, dbError(ctx, err)
		}
		if len(cols) != 0 {
			s[t.name] = cols
		}
	}
	return s, nil
}

func (s schema) missing(tables []table) (required, optional []string) {
	required, optional = []string{}, []string{}
	for _, t := range tables {
		cols, found := s[t.name]
		if !found {
			if len(t.required) > 0 {
				required = append(required, t.name)
			} else {
				optional = append(optional, t.name)
			}
			continue
		}
		for _, name := range t.required {
			if !cols[name] {
				required = append(required, t.name+"."+name)
			}
		}
		for _, name := range t.optional {
			if !cols[name] {
				optional = append(optional, t.name+"."+name)
			}
		}
	}
	slices.Sort(required)
	slices.Sort(optional)
	return required, optional
}

// A missing, blank or ambiguous identity is unusable. Never expose the
// identifier in doctor output.
func storeID(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, "SELECT Z_UUID FROM Z_METADATA LIMIT ?", 2)
	if err != nil {
		return "", dbError(ctx, err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return "", dbError(ctx, rows.Err())
	}
	var v any
	if err := rows.Scan(&v); err != nil {
		return "", dbError(ctx, err)
	}
	if rows.Next() {
		return "", nil
	}
	id, _ := v.(string)
	return strings.TrimSpace(id), dbError(ctx, rows.Err())
}
