package output

import (
	"bytes"
	"strconv"
	"strings"
	"time"
)

// Line builds the text form of one record. Every string it accepts goes
// through Sanitize, so a record cannot write terminal control sequences.
// Fields on a line are separated by two spaces.
type Line struct {
	buf    bytes.Buffer
	loc    *time.Location
	fields int
}

const textIndent = "    "

// Text adds a single-line field such as a name or an id. A newline or tab in
// it is shown as \n or \t. An empty value prints as "-".
func (l *Line) Text(s string) {
	l.sep()
	if s == "" {
		l.buf.WriteByte('-')
		return
	}
	l.buf.WriteString(Sanitize(s))
}

// Padded adds a single-line field padded with spaces to width runes.
func (l *Line) Padded(s string, width int) {
	if s == "" {
		s = "-"
	}
	s = Sanitize(s)
	l.sep()
	l.buf.WriteString(s)
	for n := len([]rune(s)); n < width; n++ {
		l.buf.WriteByte(' ')
	}
}

// Body adds message text. Its newlines are kept and the continuation lines
// indented. An empty value prints as "-".
func (l *Line) Body(s string) {
	l.sep()
	if s == "" {
		l.buf.WriteByte('-')
		return
	}
	s = SanitizeMultiline(s)
	l.buf.WriteString(strings.ReplaceAll(s, "\n", "\n"+textIndent))
}

// Int adds a number.
func (l *Line) Int(n int64) {
	l.sep()
	l.buf.WriteString(strconv.FormatInt(n, 10))
}

// Time adds a time in the writer's zone as "2006-01-02 15:04". A nil or zero
// time prints as "-".
func (l *Line) Time(t *time.Time) {
	l.sep()
	if t == nil || t.IsZero() {
		l.buf.WriteByte('-')
		return
	}
	l.buf.WriteString(t.In(l.loc).Format("2006-01-02 15:04"))
}

// NewLine ends the current line and starts another for the same record.
func (l *Line) NewLine() {
	l.buf.WriteByte('\n')
	l.fields = 0
}

func (l *Line) sep() {
	if l.fields > 0 {
		l.buf.WriteString("  ")
	}
	l.fields++
}

func (l *Line) end() {
	b := l.buf.Bytes()
	if len(b) == 0 || b[len(b)-1] != '\n' {
		l.buf.WriteByte('\n')
	}
}
