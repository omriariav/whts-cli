// Package output writes command results to stdout and errors to stderr in the
// formats documented in docs/output.md.
package output

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"syscall"
	"time"
)

// SchemaVersion is the version of the output contract in docs/output.md.
const SchemaVersion = 1

// Format is an output format.
type Format int

// Output formats.
const (
	JSON Format = iota
	JSONL
	Text
)

// ParseFormat parses a --format value.
func ParseFormat(s string) (Format, bool) {
	switch s {
	case "json":
		return JSON, true
	case "jsonl":
		return JSONL, true
	case "text":
		return Text, true
	}
	return JSON, false
}

func (f Format) String() string {
	switch f {
	case JSONL:
		return "jsonl"
	case Text:
		return "text"
	default:
		return "json"
	}
}

// TextRecord is implemented by records that can be printed in the text format.
type TextRecord interface {
	WriteText(l *Line)
}

// ErrNoTextForm is returned when a record without a text form is written in
// the text format. It is a programming error.
var ErrNoTextForm = New(CodeInternal, "record has no text form")

// IsBrokenPipe reports whether err comes from writing to a closed pipe.
func IsBrokenPipe(err error) bool { return errors.Is(err, syscall.EPIPE) }

type mode int

const (
	modeNone mode = iota
	modeItems
	modeResult
	modeDone
)

// Writer streams one command's result. Items are encoded and written one at a
// time through a fixed-size buffer; nothing holds the whole result set. A write
// error is sticky: once one happens every later call returns it.
type Writer struct {
	format  Format
	command string
	out     *bufio.Writer
	buf     bytes.Buffer
	enc     *json.Encoder
	loc     *time.Location
	mode    mode
	count   int
	err     error
}

// NewWriter returns a Writer for command in format f. loc is the time zone for
// the text format; nil means time.Local.
func NewWriter(w io.Writer, f Format, command string, loc *time.Location) *Writer {
	if loc == nil {
		loc = time.Local
	}
	wr := &Writer{format: f, command: command, out: bufio.NewWriterSize(w, 64<<10), loc: loc}
	wr.enc = json.NewEncoder(&wr.buf)
	wr.enc.SetEscapeHTML(false)
	return wr
}

// Count returns the number of items written.
func (w *Writer) Count() int { return w.count }

// Item writes one record of a list command.
func (w *Writer) Item(v any) error {
	if w.err != nil {
		return w.err
	}
	if w.mode != modeNone && w.mode != modeItems {
		return w.fail(New(CodeInternal, "item written after result"))
	}
	switch w.format {
	case Text:
		r, ok := v.(TextRecord)
		if !ok {
			return w.fail(ErrNoTextForm)
		}
		w.mode = modeItems
		w.writeText(r)
	case JSONL:
		w.mode = modeItems
		if err := w.encode(v); err != nil {
			return err
		}
		w.write(w.buf.Bytes())
		w.flush()
	default:
		if err := w.encode(v); err != nil {
			return err
		}
		if w.mode == modeNone {
			w.header("items")
			w.writeString("[\n")
		} else {
			w.writeString(",\n")
		}
		w.mode = modeItems
		w.write(bytes.TrimSuffix(w.buf.Bytes(), []byte{'\n'}))
	}
	if w.err == nil {
		w.count++
	}
	return w.err
}

// Result writes the single record of a command such as doctor.
func (w *Writer) Result(v any) error {
	if w.err != nil {
		return w.err
	}
	if w.mode != modeNone {
		return w.fail(New(CodeInternal, "result written twice or after items"))
	}
	switch w.format {
	case Text:
		r, ok := v.(TextRecord)
		if !ok {
			return w.fail(ErrNoTextForm)
		}
		w.writeText(r)
	case JSONL:
		if err := w.encode(v); err != nil {
			return err
		}
		w.write(w.buf.Bytes())
	default:
		if err := w.encode(v); err != nil {
			return err
		}
		w.header("result")
		w.write(bytes.TrimSuffix(w.buf.Bytes(), []byte{'\n'}))
	}
	w.mode = modeResult
	return w.err
}

// Close finishes a successful run. truncated reports that --max stopped a
// listing while more items existed.
func (w *Writer) Close(truncated bool) error {
	if w.err != nil || w.mode == modeDone {
		return w.err
	}
	if w.format == JSON {
		switch w.mode {
		case modeNone:
			w.header("items")
			w.writeString("[\n")
			fallthrough
		case modeItems:
			w.writeString("\n],\"count\":")
			w.writeString(strconv.Itoa(w.count))
			w.writeString(",\"truncated\":")
			w.writeString(strconv.FormatBool(truncated))
			w.writeString(",\"complete\":true}\n")
		case modeResult:
			w.writeString(",\"complete\":true}\n")
		}
	}
	w.mode = modeDone
	w.flush()
	return w.err
}

// Abort finishes a failed run. When output already started in the json format
// it closes the envelope with "complete":false and the error code, so the
// document stays valid JSON. When nothing was written it writes nothing.
func (w *Writer) Abort(code Code) error {
	if w.err != nil || w.mode == modeDone {
		return w.err
	}
	if w.format == JSON && w.mode != modeNone {
		if w.mode == modeItems {
			w.writeString("\n],\"count\":")
			w.writeString(strconv.Itoa(w.count))
			w.writeString(",\"truncated\":false")
		}
		w.writeString(",\"complete\":false,\"error\":{\"code\":")
		w.writeString(strconv.Quote(string(code)))
		w.writeString("}}\n")
	}
	w.mode = modeDone
	w.flush()
	return w.err
}

func (w *Writer) header(field string) {
	w.writeString(`{"schema_version":`)
	w.writeString(strconv.Itoa(SchemaVersion))
	w.writeString(`,"command":`)
	w.writeString(strconv.Quote(w.command))
	w.writeString(`,"` + field + `":`)
}

func (w *Writer) encode(v any) error {
	w.buf.Reset()
	if err := w.enc.Encode(v); err != nil {
		// The encoder's message can quote a value; keep only the cause.
		return w.fail(Wrap(err, CodeInternal, "cannot encode record"))
	}
	return nil
}

func (w *Writer) writeText(r TextRecord) {
	l := &Line{loc: w.loc}
	r.WriteText(l)
	l.end()
	w.write(l.buf.Bytes())
}

func (w *Writer) write(p []byte) {
	if w.err != nil {
		return
	}
	if _, err := w.out.Write(p); err != nil {
		w.err = writeErr(err)
	}
}

func (w *Writer) writeString(s string) {
	if w.err != nil {
		return
	}
	if _, err := w.out.WriteString(s); err != nil {
		w.err = writeErr(err)
	}
}

func (w *Writer) flush() {
	if w.err != nil {
		return
	}
	if err := w.out.Flush(); err != nil {
		w.err = writeErr(err)
	}
}

func (w *Writer) fail(err error) error {
	if w.err == nil {
		w.err = err
	}
	return w.err
}

func writeErr(err error) error {
	// os.PathError from stdout carries only "/dev/stdout"; drop it anyway.
	return Wrap(err, CodeIO, "cannot write output")
}
