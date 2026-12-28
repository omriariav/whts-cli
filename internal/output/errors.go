package output

import (
	"errors"
	"strconv"
	"strings"
)

// Code is a stable, documented error code (see docs/output.md).
type Code string

// Error codes. Each maps to one exit code.
const (
	CodeInternal           Code = "internal"
	CodeIO                 Code = "io"
	CodeUsage              Code = "usage"
	CodeInvalidArgument    Code = "invalid_argument"
	CodeNoAccess           Code = "no_access"
	CodeSourceMissing      Code = "source_missing"
	CodeSchemaUnrecognised Code = "schema_unrecognised"
	CodeSnapshotUnstable   Code = "snapshot_unstable"
	CodeNotFound           Code = "not_found"
	CodeAmbiguous          Code = "ambiguous"
	CodeNotImplemented     Code = "not_implemented"
	CodeInterrupted        Code = "interrupted"
	// CodeCleanupFailed: the private copy of the database could not be
	// removed. Alone it exits 1; joined with another error it becomes a notice
	// and the other error decides the exit code (see Classify).
	CodeCleanupFailed Code = "cleanup_failed"
)

// Exit codes (see docs/output.md).
const (
	ExitOK             = 0
	ExitInternal       = 1
	ExitUsage          = 2
	ExitNoAccess       = 3
	ExitSchema         = 4
	ExitUnstable       = 5
	ExitNotFound       = 6
	ExitNotImplemented = 7
	ExitInterrupted    = 130
)

var exitCodes = map[Code]int{
	CodeInternal:           ExitInternal,
	CodeIO:                 ExitInternal,
	CodeUsage:              ExitUsage,
	CodeInvalidArgument:    ExitUsage,
	CodeNoAccess:           ExitNoAccess,
	CodeSourceMissing:      ExitNoAccess,
	CodeSchemaUnrecognised: ExitSchema,
	CodeSnapshotUnstable:   ExitUnstable,
	CodeNotFound:           ExitNotFound,
	CodeAmbiguous:          ExitNotFound,
	CodeNotImplemented:     ExitNotImplemented,
	CodeInterrupted:        ExitInterrupted,
	CodeCleanupFailed:      ExitInternal,
}

// ExitCode returns the process exit code for c. Unknown codes are internal.
func (c Code) ExitCode() int {
	if n, ok := exitCodes[c]; ok {
		return n
	}
	return ExitInternal
}

var hints = map[Code]string{
	CodeInternal:           "this is a bug; please report the error code and the output of whts --version",
	CodeUsage:              "run whts --help",
	CodeInvalidArgument:    "run whts <command> --help",
	CodeNoAccess:           "a sandbox such as whatsapp-guard.sh blocks this on purpose: run whts outside it; otherwise grant Full Disk Access to the app that runs whts (System Settings > Privacy & Security), then retry",
	CodeSourceMissing:      "is WhatsApp Desktop installed and signed in? use --db-dir to point at another folder",
	CodeSchemaUnrecognised: "WhatsApp may have changed its database format; run whts doctor and report the missing names",
	CodeSnapshotUnstable:   "WhatsApp kept writing while the database was copied; retry, or quit WhatsApp first",
	CodeNotFound:           "run whts chats --name TEXT first to find the exact chat id",
	CodeAmbiguous:          "run whts chats --name TEXT first and choose the exact chat id",
	CodeCleanupFailed:      "a private temporary copy of the database may remain; the next whts run removes it",
}

// constText is deliberately unexported. Outside this package the only values
// assignable to it are untyped string constants, so a caller cannot pass a
// runtime string (a message, a name, a path, an argument) into an Error.
type constText string

// Detail is one key/value pair of error metadata: a count, a size, or a fixed
// identifier such as a schema name. It cannot carry runtime strings.
type Detail struct {
	key   constText
	text  constText
	num   int64
	isNum bool
}

// Num is a numeric detail.
func Num(key constText, n int64) Detail { return Detail{key: key, num: n, isNum: true} }

// Name is a detail whose value is a compile-time constant, such as a table
// name from the schema whitelist.
func Name(key, value constText) Detail { return Detail{key: key, text: value} }

// Error is the only error type whts renders. Its rendered form is built from
// the code, a constant message and constant or numeric details. The wrapped
// cause is kept for errors.Is/As inside the process and is never printed.
type Error struct {
	code    Code
	msg     constText
	details []Detail
	cause   error
}

// New returns an Error with a constant message.
func New(code Code, msg constText, details ...Detail) *Error {
	return &Error{code: code, msg: msg, details: details}
}

// Wrap returns an Error that keeps cause for errors.Is/As but never renders it.
func Wrap(cause error, code Code, msg constText, details ...Detail) *Error {
	return &Error{code: code, msg: msg, details: details, cause: cause}
}

// Code returns the error code.
func (e *Error) Code() Code { return e.code }

// Message returns the constant message.
func (e *Error) Message() string { return string(e.msg) }

// Hint returns the fixed advice for the code, or "".
func (e *Error) Hint() string { return hints[e.code] }

// ExitCode returns the process exit code.
func (e *Error) ExitCode() int { return e.code.ExitCode() }

// Unwrap returns the cause for errors.Is/As. Never print it.
func (e *Error) Unwrap() error { return e.cause }

// Error renders code, message and details. It never includes the cause.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(string(e.code))
	b.WriteString(": ")
	b.WriteString(string(e.msg))
	for i, d := range e.details {
		if i == 0 {
			b.WriteString(" (")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(string(d.key))
		b.WriteByte('=')
		b.WriteString(d.value())
	}
	if len(e.details) > 0 {
		b.WriteByte(')')
	}
	return b.String()
}

func (d Detail) value() string {
	if d.isNum {
		return strconv.FormatInt(d.num, 10)
	}
	return string(d.text)
}

// Classified is what Classify found in an error tree.
type Classified struct {
	// Primary is the first *Error (direct or mapped) whose code is not
	// cleanup_failed.
	Primary *Error
	// Cleanup is the first cleanup_failed error, if any.
	Cleanup *Error
	// Foreign reports an error in the tree that is neither an *Error nor
	// mapped to one: an unexpected failure.
	Foreign bool

	err error
}

// Err returns the error tree that was classified. Never print it.
func (c Classified) Err() error { return c.err }

// Report returns the error to print and whether CleanupNotice must follow
// it. A classified error wins; then an unexpected failure (internal); a
// cleanup failure on its own is reported as itself.
func (c Classified) Report() (e *Error, cleanupNotice bool) {
	switch {
	case c.Primary != nil:
		return c.Primary, c.Cleanup != nil
	case c.Foreign || c.Cleanup == nil:
		return Wrap(c.err, CodeInternal, "unexpected internal error"), c.Cleanup != nil
	default:
		return c.Cleanup, false
	}
}

// Classify walks err, which may be a tree built with errors.Join or %w.
// mapErr, if not nil, maps a single node of the tree (not its descendants)
// to an *Error, for sentinel errors of other packages; it must compare the
// node itself, for example with ==. Nodes that are *Error or mapped are not
// descended into: their causes are their own business.
func Classify(err error, mapErr func(error) *Error) Classified {
	c := Classified{err: err}
	var visit func(error)
	visit = func(n error) {
		if n == nil {
			return
		}
		e, ok := n.(*Error) //nolint:errorlint // walks the tree node by node
		if !ok && mapErr != nil {
			e = mapErr(n)
		}
		if e != nil {
			if e.code == CodeCleanupFailed {
				if c.Cleanup == nil {
					c.Cleanup = e
				}
			} else if c.Primary == nil {
				c.Primary = e
			}
			return
		}
		switch u := n.(type) { //nolint:errorlint // walks the tree node by node
		case interface{ Unwrap() []error }:
			for _, child := range u.Unwrap() {
				visit(child)
			}
		case interface{ Unwrap() error }:
			visit(u.Unwrap())
		default:
			c.Foreign = true
		}
	}
	visit(err)
	return c
}

// AsError returns err as an *Error. Anything else becomes an internal error
// whose text is not rendered.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return Wrap(err, CodeInternal, "unexpected internal error")
}
