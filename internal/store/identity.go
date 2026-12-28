package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/omriariav/whts-cli/internal/snapshot"
)

func nonempty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func formatting(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("+().-", r) || directionMark(r)
}

func directionMark(r rune) bool {
	return r == '\u200e' || r == '\u200f' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}

func realName(value string) *string {
	v := strings.TrimSpace(value)
	for _, r := range v {
		if !unicode.IsDigit(r) && !formatting(r) {
			return &v
		}
	}
	return nil
}

func domain(id string) string {
	user, d, ok := strings.Cut(id, "@")
	if !ok || user == "" {
		return ""
	}
	return strings.ToLower(d)
}

func chatKind(id string) string {
	switch domain(id) {
	case "s.whatsapp.net", "c.us", "lid":
		return "direct"
	case "g.us":
		return "group"
	case "newsletter":
		return "channel"
	case "broadcast":
		return "broadcast"
	default:
		return "other"
	}
}

var digits = regexp.MustCompile(`^[0-9]{5,20}$`)
var device = regexp.MustCompile(`^[0-9]+$`)

// A mapping may contain bare digits, a formatted phone, or a device JID.
// Reject unexpected domains and junk rather than guessing an identity.
func account(value string, lid bool) string {
	local, d, hasDomain := strings.Cut(strings.TrimSpace(value), "@")
	if hasDomain {
		d = strings.ToLower(d)
		if lid && d != "lid" || !lid && d != "s.whatsapp.net" && d != "c.us" {
			return ""
		}
	}
	local, suffix, hasDevice := strings.Cut(local, ":")
	if hasDevice && !device.MatchString(suffix) {
		return ""
	}
	local = strings.TrimSpace(local)
	if !lid {
		local = strings.Map(func(r rune) rune {
			if formatting(r) {
				return -1
			}
			return r
		}, local)
	}
	if !digits.MatchString(local) {
		return ""
	}
	return local
}

func loadPhones(ctx context.Context, dir string) (map[string]string, error) {
	phones := make(map[string]string)
	err := withDB(ctx, dir, snapshot.LID, func(db *sql.DB) error {
		sc, err := inspect(ctx, db, lidSchema)
		if err != nil {
			return err
		}
		if missing, _ := sc.missing(lidSchema); len(missing) > 0 {
			return ErrSchema
		}
		return visit(ctx, db, "SELECT ZPHONENUMBER, ZIDENTIFIER FROM ZWAZACCOUNT", nil, func(rows *sql.Rows) (bool, error) {
			var number, id sql.NullString
			if err := rows.Scan(&number, &id); err != nil {
				return false, dbError(ctx, err)
			}
			phone, key := account(number.String, false), account(id.String, true)
			if phone != "" && key != "" {
				if old, ok := phones[key]; ok && old != phone {
					phone = "" // conflicting mappings must never attribute a phone
				}
				phones[key] = phone
			}
			return true, nil
		})
	})
	if errors.Is(err, snapshot.ErrCleanup) {
		return nil, snapshot.ErrCleanup
	}
	if err != nil {
		return nil, ctx.Err()
	} // optional database, discard partial maps
	return phones, nil
}

func (s *Store) phone(id string) *string {
	switch domain(id) {
	case "lid":
		return nonempty(s.phones[account(id, true)])
	case "s.whatsapp.net", "c.us":
		return nonempty(account(id, false))
	default:
		return nil
	}
}

// Cross-identity names are safe only for a one-to-one mapping. loadPhones
// already drops conflicting phones for a LID. Also exclude the reverse case.
func nameAliases(phones map[string]string) map[string][2]string {
	byPhone := make(map[string]string)
	for lid, phone := range phones {
		if phone == "" {
			continue
		}
		if _, seen := byPhone[phone]; seen {
			lid = ""
		}
		byPhone[phone] = lid
	}
	aliases := make(map[string][2]string)
	for phone, lid := range byPhone {
		if lid != "" {
			p, c, l := phone+"@s.whatsapp.net", phone+"@c.us", lid+"@lid"
			aliases[l] = [2]string{p, c}
			aliases[p], aliases[c] = [2]string{l}, [2]string{l}
		}
	}
	return aliases
}
