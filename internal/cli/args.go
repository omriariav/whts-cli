package cli

import (
	"flag"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

// newFlagSet returns a FlagSet used only as a registry of flags: parseArgs
// does the tokenising, and the flag package never prints (its messages quote
// the offending argument, and errors must not echo input).
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseArgs parses args against the flags registered in fs and returns the
// positional arguments. Flags may come before, between or after positional
// arguments ("whts messages <chat> --max 5"). Forms: --name value,
// --name=value, -name value; boolean flags take no separate value. A "--"
// that stands where a flag could start ends flag parsing and everything
// after it is positional; a "--" that is the value of a flag ("--chat --")
// is just a value. "-" alone is positional.
//
// With stopAtPositional, parsing stops at the first positional argument and
// the rest is returned unparsed (for global flags before the command name).
func parseArgs(fs *flag.FlagSet, o *options, args []string, stopAtPositional bool) ([]string, error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(pos, args[i+1:]...), nil
		}
		if len(a) < 2 || a[0] != '-' {
			if stopAtPositional {
				return append(pos, args[i:]...), nil
			}
			pos = append(pos, a)
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		value, hasValue := "", false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name, value, hasValue = name[:eq], name[eq+1:], true
		}
		f := fs.Lookup(name)
		if name == "" || f == nil {
			return nil, output.New(output.CodeUsage, "unknown flag")
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			if !hasValue {
				value = "true"
			}
		} else if !hasValue {
			next := args[i+1:]
			if len(next) == 0 {
				return nil, output.New(output.CodeInvalidArgument, "flag needs a value")
			}
			value = next[0]
			i++
		}
		if err := fs.Set(name, value); err != nil {
			if o.valueErr != nil {
				return nil, o.valueErr
			}
			// The flag package's text quotes the value; keep only the cause.
			return nil, output.Wrap(err, output.CodeInvalidArgument, "invalid flag value")
		}
	}
	return pos, nil
}

// reject records the first bad flag value and returns it. A Value's Set
// error passes through the flag package, which formats it with %v; the typed
// error is taken from o.valueErr instead.
func (o *options) reject(err *output.Error) error {
	if o.valueErr == nil {
		o.valueErr = err
	}
	return err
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

// textValue is a string flag that must not be empty. An empty value usually
// means an unset shell variable ("--db-dir $DIR"); silently falling back to
// the default would read the real WhatsApp folder instead of a fixture.
type textValue struct {
	s *string
	o *options
}

func (v textValue) String() string {
	if v.s == nil {
		return ""
	}
	return *v.s
}

func (v textValue) Set(s string) error {
	if s == "" {
		return v.o.reject(output.New(output.CodeInvalidArgument, "flag value must not be empty"))
	}
	*v.s = s
	return nil
}

func (o *options) setName(text string) error {
	if !utf8.ValidString(text) {
		return o.reject(output.New(output.CodeInvalidArgument, "--name must be valid UTF-8"))
	}
	key := store.ChatNameKey(text)
	if strings.TrimSpace(key) == "" {
		return o.reject(output.New(output.CodeInvalidArgument, "--name needs text beyond whitespace and direction marks"))
	}
	o.nameKey = key
	return nil
}

// kindValue is the --kind flag of chats.
type kindValue struct {
	s *string
	o *options
}

func (v kindValue) String() string {
	if v.s == nil {
		return ""
	}
	return *v.s
}

func (v kindValue) Set(s string) error {
	switch s {
	case "direct", "group", "channel", "broadcast", "other":
		*v.s = s
		return nil
	}
	return v.o.reject(output.New(output.CodeInvalidArgument,
		"unknown chat kind; use direct, group, channel, broadcast or other"))
}

// countValue is a positive whole number flag such as --max or --days. Zero
// is rejected: no limit means leaving the flag out.
type countValue struct {
	n   *int64
	set *bool
	o   *options
}

func (v countValue) String() string {
	if v.n == nil {
		return ""
	}
	return strconv.FormatInt(*v.n, 10)
}

func (v countValue) Set(s string) error {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return v.o.reject(output.New(output.CodeInvalidArgument, "expected a whole number of at least 1"))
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

func parseTime(s string, loc *time.Location) (time.Time, *output.Error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return t, nil
	}
	return time.Time{}, output.New(output.CodeInvalidArgument, "expected a date (YYYY-MM-DD) or an RFC 3339 time")
}
