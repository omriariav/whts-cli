package cli

import (
	"flag"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
)

// newFlagSet returns a FlagSet that never prints: the flag package's own
// messages quote the offending argument, and errors must not echo input.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseInterspersed parses flags that may appear before, between or after
// positional arguments, so "whts messages <chat> --max 5" works. A "--"
// ends flag parsing; everything after it is positional.
func parseInterspersed(fs *flag.FlagSet, o *options, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, flagError(err, o)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			return append(pos, rest...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// flagError turns a flag package error into a usage error without its text,
// which quotes the argument. The flag package formats a Value's error with
// %v, so the typed error a Value returned is taken from o.valueErr instead.
func flagError(err error, o *options) error {
	if o.valueErr != nil {
		return o.valueErr
	}
	if strings.HasPrefix(err.Error(), "flag provided but not defined") {
		return output.Wrap(err, output.CodeUsage, "unknown flag")
	}
	return output.Wrap(err, output.CodeInvalidArgument, "invalid flag value or missing value")
}

// formatValue is the --format flag.
type formatValue struct {
	f *output.Format
	o *options
}

func (v formatValue) String() string {
	if v.f == nil {
		return "json"
	}
	return v.f.String()
}

func (v formatValue) Set(s string) error {
	f, ok := output.ParseFormat(s)
	if !ok {
		return v.o.reject(output.New(output.CodeInvalidArgument, "unknown format; use json, jsonl or text"))
	}
	*v.f = f
	return nil
}

// countValue is a non-negative integer flag such as --max or --days.
type countValue struct {
	n   *int64
	set *bool
	o   *options
}

func (v countValue) String() string {
	if v.n == nil {
		return "0"
	}
	return strconv.FormatInt(*v.n, 10)
}

func (v countValue) Set(s string) error {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return v.o.reject(output.New(output.CodeInvalidArgument, "expected a non-negative whole number"))
	}
	*v.n = n
	*v.set = true
	return nil
}

// timeValue is --since or --until: an RFC 3339 time, or a date (YYYY-MM-DD)
// meaning local midnight at the start of that day.
type timeValue struct {
	t **time.Time
	o *options
}

func (v timeValue) String() string {
	if v.t == nil || *v.t == nil {
		return ""
	}
	return (*v.t).Format(time.RFC3339)
}

func (v timeValue) Set(s string) error {
	t, err := parseTime(s, time.Local)
	if err != nil {
		return v.o.reject(err)
	}
	*v.t = &t
	return nil
}

// reject records the first bad flag value and returns it.
func (o *options) reject(err *output.Error) error {
	if o.valueErr == nil {
		o.valueErr = err
	}
	return err
}

func parseTime(s string, loc *time.Location) (time.Time, *output.Error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return t, nil
	}
	return time.Time{}, output.New(output.CodeInvalidArgument, "expected a date (YYYY-MM-DD) or an RFC 3339 time")
}
