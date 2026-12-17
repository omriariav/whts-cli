package store

import (
	"database/sql"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/omriariav/whts-cli/internal/media"
)

type messageRow struct {
	pk                            int64
	date                          *float64
	fromMe                        sql.NullInt64
	text                          sql.NullString
	rawType                       *int64
	fromJID, memberID, memberName sql.NullString
	mediaPK                       *int64
	path, title, mime             sql.NullString
	size                          *int64
}

// Observed values. Preserve the original number even when unrecognised.
var messageTypes = map[int64]string{
	0: "text", 1: "image", 2: "video", 3: "audio", 4: "contact", 5: "location", 6: "system",
	7: "text", 8: "document", 10: "system", 11: "gif", 14: "deleted", 15: "sticker", 46: "poll",
}

var jidLocal = regexp.MustCompile(`^[0-9]+(-[0-9]+)?(:[0-9]+)?$`)

func jidOnly(text string) bool {
	if !strings.Contains(text, "@") {
		return false
	}
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	for _, part := range parts {
		if part == "status@broadcast" {
			continue
		}
		local, _, _ := strings.Cut(part, "@")
		if !jidLocal.MatchString(local) {
			return false
		}
		switch domain(part) {
		case "s.whatsapp.net", "c.us", "lid", "g.us", "broadcast", "newsletter", "status", "bot", "lid.status":
		default:
			return false
		}
	}
	return len(parts) > 0
}

func (s *Store) message(chat Chat, jid string, directory names, r messageRow) Message {
	m := Message{ID: strconv.FormatInt(r.pk, 10), ChatID: chat.ID, Time: displayTime(r.date),
		FromMe: r.fromMe.Int64 != 0, RawType: r.rawType, Text: nonempty(r.text.String)}
	if r.rawType != nil {
		m.Type = messageTypes[*r.rawType]
	} else if m.Text != nil {
		m.Type = "text"
	}
	if m.Type == "" {
		m.Type = "unknown"
	}
	if !m.FromMe {
		m.Sender = s.sender(chat, jid, directory, r)
	}
	if r.mediaPK != nil {
		a := attachment(r, m.Type)
		a.Status = media.Status(s.dir, a.StoredPath, a.SizeBytes)
		if m.Text == nil && (a.Kind == "image" || a.Kind == "video" || a.Kind == "gif") {
			m.Text, a.Title = a.Title, nil
		}
		m.Attachment = a
	}
	// A deletion stub may carry a sender JID and a stanza identifier.
	// Neither is user content; preserve the more specific deleted type.
	if m.Type == "deleted" {
		m.Text = nil
		if m.Attachment != nil {
			m.Attachment.Title = nil
		}
		return m
	}
	if m.Text != nil && jidOnly(*m.Text) {
		m.Type = "system"
	}
	if m.Type == "system" {
		m.Text = nil
	}
	return m
}

func (s *Store) sender(chat Chat, jid string, directory names, r messageRow) *Sender {
	if chat.Kind == "direct" {
		return &Sender{ID: &jid, Phone: chat.Phone, Name: chat.Name}
	}
	id := strings.TrimSpace(r.memberID.String)
	if id == "" && chatKind(strings.TrimSpace(r.fromJID.String)) == "direct" {
		id = strings.TrimSpace(r.fromJID.String)
	}
	name := realName(r.memberName.String)
	if name == nil {
		name = directory.lookup(id)
	}
	if name == nil && id == "" {
		return nil
	}
	return &Sender{ID: nonempty(id), Phone: s.phone(id), Name: name}
}

// Within each directory the stored identity wins. Conflicting names
// for the same phone are ambiguous even if a lower-priority name exists.
func (n names) lookup(id string) *string {
	for _, source := range []map[string]string{n.saved, n.push} {
		if exact := source[id]; exact != "" {
			return &exact
		}
		var name string
		for _, alias := range n.aliases[id] {
			if candidate := source[alias]; candidate != "" {
				if name != "" && name != candidate {
					return nil
				}
				name = candidate
			}
		}
		if name != "" {
			return &name
		}
	}
	return nil
}

var mimeShape = regexp.MustCompile(`^[a-zA-Z]+/[a-zA-Z0-9][a-zA-Z0-9.+_-]*$`)

func attachment(r messageRow, kind string) *Attachment {
	a := &Attachment{Kind: kind, StoredPath: r.path.String, SizeBytes: r.size, Title: nonempty(r.title.String)}
	if mime := strings.TrimSpace(r.mime.String); mimeShape.MatchString(mime) {
		a.MIMEType = nonempty(strings.ToLower(mime))
	}
	switch kind {
	case "image", "video", "audio", "document", "gif", "sticker":
	default:
		a.Kind = "other"
	}
	if (kind == "unknown" || r.rawType == nil) && a.MIMEType != nil {
		major, _, _ := strings.Cut(*a.MIMEType, "/")
		switch major {
		case "image", "video", "audio":
			a.Kind = major
		default:
			a.Kind = "document"
		}
	}
	if a.StoredPath != "" {
		base := path.Base(strings.ReplaceAll(a.StoredPath, `\`, "/"))
		if base != "." && base != ".." && base != "/" && strings.IndexFunc(base, unicode.IsControl) == -1 {
			a.FileName = nonempty(base)
		}
	}
	return a
}
