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
	CodeNoAccess:           "grant Full Disk Access to the app that runs whts (System Settings > Privacy & Security), then retry",
	CodeSourceMissing:      "is WhatsApp Desktop installed and signed in? use --db-dir to point at another folder",
	CodeSchemaUnrecognised: "WhatsApp may have changed its database format; run whts doctor and report the missing names",
	CodeSnapshotUnstable:   "WhatsApp kept writing while the database was copied; retry, or quit WhatsApp first",
	CodeNotFound:           "run whts chats to list chat ids",
	CodeAmbiguous:          "more than one chat matched; pass the chat id from whts chats",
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

// Classify picks the error to report from err, which may be a tree built
// with errors.Join or %w. The first *Error in the tree whose code is not
// cleanup_failed decides the exit code; cleanup reports whether a
// cleanup_failed error is also in the tree (print CleanupNotice then). A
// tree whose only *Error is cleanup_failed reports that error. A tree with
// no *Error is internal.
func Classify(err error) (primary *Error, cleanup bool) {
	var cleanupErr *Error
	walk(err, func(e *Error) bool {
		if e.code == CodeCleanupFailed {
			if cleanupErr == nil {
				cleanupErr = e
			}
			return true
		}
		if primary == nil {
			primary = e
		}
		return true
	})
	switch {
	case primary != nil:
		return primary, cleanupErr != nil
	case cleanupErr != nil:
		return cleanupErr, false
	default:
		return Wrap(err, CodeInternal, "unexpected internal error"), false
	}
}

// walk visits every *Error in err's tree, depth first, until visit returns false.
func walk(err error, visit func(*Error) bool) bool {
	if err == nil {
		return true
	}
	if e, ok := err.(*Error); ok && !visit(e) { //nolint:errorlint // walks the tree itself
		return false
	}
	switch u := err.(type) { //nolint:errorlint // walks the tree itself
	case interface{ Unwrap() []error }:
		for _, c := range u.Unwrap() {
			if !walk(c, visit) {
				return false
			}
		}
	case interface{ Unwrap() error }:
		return walk(u.Unwrap(), visit)
	}
	return true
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
