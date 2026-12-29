// Package cli implements the whts command line: argument parsing, dispatch,
// exit codes and error rendering.
package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
)

// Disclaimer is printed by --help and --version.
const Disclaimer = "Not affiliated with, endorsed by or supported by WhatsApp or Meta."

// defaultDBDir is the WhatsApp Desktop folder, relative to the home directory.
const defaultDBDir = "Library/Group Containers/group.net.whatsapp.WhatsApp.shared"

// env is what a command needs to run.
type env struct {
	stdout, stderr io.Writer
	format         output.Format
	dbDir          string // never printed
	dbDirDefault   bool
	loc            *time.Location
}

// options holds every flag. Commands read the ones they register.
type options struct {
	format  output.Format
	dbDir   string
	help    bool
	version bool

	max, days       int64
	maxSet, daysSet bool
	since, until    *time.Time
	chat            string
	kind            string
	nameKey         string
	out             string

	valueErr *output.Error // first bad flag value, see options.reject
}

type command struct {
	name    string
	summary string
	usage   string // after "whts <name>"
	details string
	minArgs int
	maxArgs int
	hidden  bool // left out of help (test-only commands)
	flags   func(fs *flag.FlagSet, o *options)
	run     func(ctx context.Context, e *env, o *options, args []string) error
}

// Main runs whts with args (without the program name) and returns the exit
// code. Errors are printed to stderr as metadata only.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	o := &options{}
	err := run(ctx, o, args, stdout, stderr)
	return finish(ctx, o.format, err, stderr)
}

func finish(ctx context.Context, f output.Format, err error, stderr io.Writer) int {
	if err == nil {
		return output.ExitOK
	}
	c := classify(err)
	if output.IsBrokenPipe(err) {
		// The reader took what it wanted (whts chats | head). A private copy
		// that could not be removed must still be reported.
		if c.Cleanup == nil {
			return output.ExitOK
		}
		output.WriteError(stderr, f, c.Cleanup)
		return c.Cleanup.ExitCode()
	}
	e, cleanupNotice := resolve(ctx, c)
	output.WriteError(stderr, f, e)
	if cleanupNotice {
		output.WriteNotice(stderr, f, output.CleanupNotice)
	}
	return e.ExitCode()
}

// resolve picks the error to report for a classified error tree, and
// whether the cleanup notice must follow it. Once the context is cancelled
// (a signal arrived), any failure is reported as interrupted: a read that
// fails because its query was cancelled is not an internal error.
func resolve(ctx context.Context, c output.Classified) (*output.Error, bool) {
	e, cleanupNotice := c.Report()
	if ctx.Err() != nil {
		e = output.Wrap(errors.Join(ctx.Err(), c.Err()), output.CodeInterrupted, "interrupted")
		// Interrupted replaces even a lone cleanup failure, which must then
		// still be reported: a private copy may remain.
		cleanupNotice = c.Cleanup != nil
	}
	return e, cleanupNotice
}

// codeFor returns the error code that will be reported for err, for closing
// a json envelope with Writer.Abort before the error reaches finish.
func codeFor(ctx context.Context, err error) output.Code {
	e, _ := resolve(ctx, classify(err))
	return e.Code()
}

// sentinel maps an error value of another package to the error to report.
// The table is in sentinels.go. Errors that match nothing become "internal"
// and their text is dropped.
type sentinel struct {
	target error
	err    *output.Error
}

// classify classifies err with the sentinel table. Each node of the tree is
// mapped on its own (see output.Classify); when several sentinels other than
// a cleanup failure are present, the earliest in the table becomes Primary.
// A Primary that is not from the table (an *output.Error made by the CLI)
// is kept.
func classify(err error) output.Classified {
	best := len(sentinels)
	c := output.Classify(err, func(n error) *output.Error {
		i := sentinelIndex(n)
		if i < 0 {
			return nil
		}
		if sentinels[i].err.Code() != output.CodeCleanupFailed && i < best {
			best = i
		}
		return sentinels[i].err
	})
	if best < len(sentinels) && sentinelIndex(c.Primary) >= 0 {
		c.Primary = sentinels[best].err
	}
	return c
}

// sentinelIndex returns the table index of node n, or of the reported
// error n, or -1. It compares the node itself, not its descendants.
func sentinelIndex(n error) int {
	for i, s := range sentinels {
		//nolint:errorlint // node-level match; Classify walks the tree
		if n == s.target || (n != nil && n == error(s.err)) {
			return i
		}
	}
	return -1
}

func run(ctx context.Context, o *options, args []string, stdout, stderr io.Writer) error {
	// Global flags before the command name.
	gfs := newFlagSet("whts")
	globalFlags(gfs, o)
	rest, err := parseArgs(gfs, o, args, true)
	if err != nil {
		return err
	}
	if o.version {
		return printVersion(stdout)
	}
	if len(rest) == 0 {
		if o.help {
			return printMainHelp(stdout)
		}
		_ = printMainHelp(stderr)
		return output.New(output.CodeUsage, "missing command")
	}
	name, rest := rest[0], rest[1:]
	if name == "help" {
		return runHelp(stdout, rest)
	}
	cmd := lookup(name)
	if cmd == nil {
		return output.New(output.CodeUsage, "unknown command")
	}

	fs := newFlagSet("whts " + cmd.name)
	globalFlags(fs, o)
	if cmd.flags != nil {
		cmd.flags(fs, o)
	}
	pos, err := parseArgs(fs, o, rest, false)
	if err != nil {
		return err
	}
	if o.version {
		return printVersion(stdout)
	}
	if o.help {
		return printCommandHelp(stdout, cmd)
	}
	if len(pos) < cmd.minArgs {
		return output.New(output.CodeUsage, "missing argument")
	}
	if len(pos) > cmd.maxArgs {
		return output.New(output.CodeUsage, "too many arguments")
	}
	if o.daysSet && o.since != nil {
		return output.New(output.CodeUsage, "--days and --since cannot be combined")
	}
	// Resolve --days once so validation and the store use the same instant.
	if o.daysSet {
		since := daysStart(time.Now(), o.days)
		o.since = &since
	}
	if o.since != nil && o.until != nil && !o.until.After(*o.since) {
		return output.New(output.CodeInvalidArgument, "--until is exclusive and must be later than the start. For one day use --since 2024-03-01 --until 2024-03-02")
	}

	e := &env{stdout: stdout, stderr: stderr, format: o.format, loc: time.Local}
	if e.dbDir, e.dbDirDefault, err = resolveDBDir(o.dbDir); err != nil {
		return err
	}
	return cmd.run(ctx, e, o, pos)
}

func globalFlags(fs *flag.FlagSet, o *options) {
	fs.Var(formatValue{&o.format, o}, "format", "")
	fs.Var(textValue{&o.dbDir, o}, "db-dir", "")
	fs.BoolVar(&o.help, "help", false, "")
	fs.BoolVar(&o.help, "h", false, "")
	fs.BoolVar(&o.version, "version", false, "")
}

func resolveDBDir(flagValue string) (dir string, isDefault bool, err error) {
	if flagValue != "" {
		return flagValue, false, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", true, output.Wrap(err, output.CodeSourceMissing, "cannot find the home directory")
	}
	return filepath.Join(home, defaultDBDir), true, nil
}

func lookup(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}
