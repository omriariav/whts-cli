package cli

import (
	"strconv"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
)

// The record types below mirror the store types agreed for PR 4 (field
// names, JSON tags and order as in docs/output.md). When the store package
// lands, each becomes a local definition over the store type, for example
//
//	type chatRow store.Chat
//
// so the JSON stays the store's and the text form below is added on top.

type chatRow struct {
	ID            string     `json:"id"`
	Phone         *string    `json:"phone"`
	Name          *string    `json:"name"`
	Kind          string     `json:"kind"`
	LastMessageAt *time.Time `json:"last_message_at"`
	MessageCount  int64      `json:"message_count"`
}

type messageRow struct {
	ID         string         `json:"id"`
	ChatID     string         `json:"chat_id"`
	Time       *time.Time     `json:"time"`
	FromMe     bool           `json:"from_me"`
	Sender     *senderRow     `json:"sender"`
	Type       string         `json:"type"`
	RawType    *int64         `json:"raw_type"`
	Text       *string        `json:"text"`
	Attachment *attachmentRow `json:"attachment"`
}

type senderRow struct {
	ID    *string `json:"id"`
	Phone *string `json:"phone"`
	Name  *string `json:"name"`
}

type attachmentRow struct {
	Kind      string  `json:"kind"`
	Status    string  `json:"status"`
	FileName  *string `json:"file_name"`
	MIMEType  *string `json:"mime_type"`
	SizeBytes *int64  `json:"size_bytes"`
	Title     *string `json:"title"`
}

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
		if m.Attachment.Status != "available" {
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
