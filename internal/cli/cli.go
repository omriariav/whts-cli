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
	out             string

	valueErr *output.Error // first bad flag value, see flagError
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
	if output.IsBrokenPipe(err) {
		// The reader took what it wanted (whts chats | head).
		return output.ExitOK
	}
	e, cleanup := classify(err)
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		e = output.Wrap(err, output.CodeInterrupted, "interrupted")
	}
	output.WriteError(stderr, f, e)
	if cleanup {
		output.WriteNotice(stderr, f, output.CleanupNotice)
	}
	return e.ExitCode()
}

// sentinels maps errors of other packages, matched with errors.Is, to codes.
// The snapshot and store sentinels are added here when those packages land.
// Sentinels that are themselves *output.Error need no entry.
var sentinels []struct {
	target error
	err    *output.Error
}

// classify maps an error from any package to the *output.Error to report,
// and whether a cleanup failure must also be reported as a notice. Errors
// that match nothing become "internal" and their text is dropped.
func classify(err error) (*output.Error, bool) {
	// Every matching sentinel is kept: a joined error can hold several (for
	// example a snapshot error plus a cleanup failure), and output.Classify
	// decides which one sets the exit code.
	var matched []error
	for _, s := range sentinels {
		if errors.Is(err, s.target) {
			matched = append(matched, s.err)
		}
	}
	return output.Classify(errors.Join(append(matched, err)...))
}

func run(ctx context.Context, o *options, args []string, stdout, stderr io.Writer) error {
	// Global flags before the command name.
	gfs := newFlagSet("whts")
	globalFlags(gfs, o)
	if err := gfs.Parse(args); err != nil {
		return flagError(err, o)
	}
	rest := gfs.Args()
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
	pos, err := parseInterspersed(fs, o, rest)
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
	if o.since != nil && o.until != nil && o.until.Before(*o.since) {
		return output.New(output.CodeInvalidArgument, "--until is before --since")
	}

	e := &env{stdout: stdout, stderr: stderr, format: o.format, loc: time.Local}
	if e.dbDir, e.dbDirDefault, err = resolveDBDir(o.dbDir); err != nil {
		return err
	}
	return cmd.run(ctx, e, o, pos)
}

func globalFlags(fs *flag.FlagSet, o *options) {
	fs.Var(formatValue{&o.format, o}, "format", "")
	fs.StringVar(&o.dbDir, "db-dir", "", "")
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
