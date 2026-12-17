package cli

import (
	"strconv"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// The records are the store's types (their JSON is the contract in
// docs/output.md); these local definitions add the text form only.
type (
	chatRow    store.Chat
	messageRow store.Message
)

// WriteText prints a chat as
//
//	2026-11-30 18:04  direct     42  Alex Example  12025550100@s.whatsapp.net
func (c chatRow) WriteText(l *output.Line) {
	l.Time(c.LastMessageAt)
	l.Padded(c.Kind, 9)
	l.Padded(strconv.FormatInt(c.MessageCount, 10), 6)
	l.Text(str(c.Name))
	l.Text(c.ID)
}

// WriteText prints a message as
//
//	2026-11-30 18:04  Alex Example  see you at 6
//	2026-11-30 18:05  me  [image photo.jpg, pending] the view
//
// Continuation lines of multi-line text are indented.
func (m messageRow) WriteText(l *output.Line) {
	l.Time(m.Time)
	l.Text(m.senderLabel())
	l.Body(m.body())
}

// senderLabel is "me", else the first known of name, phone and id, else "?".
func (m messageRow) senderLabel() string {
	if m.FromMe {
		return "me"
	}
	if s := m.Sender; s != nil {
		for _, v := range []*string{s.Name, s.Phone, s.ID} {
			if v != nil && *v != "" {
				return *v
			}
		}
	}
	return "?"
}

// body is the message text, preceded by a bracketed tag for anything that is
// not plain text: an attachment, a system row, a deleted message, or a type
// whts does not know.
func (m messageRow) body() string {
	tag := ""
	switch {
	case m.Attachment != nil:
		tag = "[" + m.Attachment.Kind
		if f := str(m.Attachment.FileName); f != "" {
			tag += " " + f
		}
		if m.Attachment.Status != "available" && m.Attachment.Status != "" {
			tag += ", " + m.Attachment.Status
		}
		tag += "]"
	case m.Type == "unknown":
		tag = "[unknown type"
		if m.RawType != nil {
			tag += " " + strconv.FormatInt(*m.RawType, 10)
		}
		tag += "]"
	case m.Type != "text":
		tag = "[" + m.Type + "]"
	}
	text := str(m.Text)
	switch {
	case tag == "":
		return text
	case text == "":
		return tag
	default:
		return tag + " " + text
	}
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
