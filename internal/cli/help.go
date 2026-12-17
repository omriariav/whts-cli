package cli

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/omriariav/whts-cli/internal/output"
)

// version is set at build time with
// -ldflags "-X github.com/omriariav/whts-cli/internal/cli.version=v0.1.0".
var version = "dev"

const globalHelp = "" +
	"Global flags:\n" +
	"  --format F    output format: json (default), jsonl, text\n" +
	"  --db-dir DIR  read this folder instead of the WhatsApp Desktop folder\n" +
	"  --help, -h    show help\n" +
	"  --version     show the version\n"

func printMainHelp(w io.Writer) error {
	var b strings.Builder
	b.WriteString("whts: read-only access to WhatsApp Desktop chats on this Mac.\n\n")
	b.WriteString("Usage: whts [global flags] <command> [arguments]\n\nCommands:\n")
	for _, c := range commands {
		if c.hidden {
			continue
		}
		fmt.Fprintf(&b, "  %-13s %s\n", c.name, c.summary)
	}
	b.WriteString("  help          Show help for a command\n\n")
	b.WriteString(globalHelp)
	b.WriteString("\nOutput fields and exit codes: docs/output.md\n")
	b.WriteString("whts never sends anything, never changes WhatsApp files and has no network code of its own.\n")
	b.WriteString(Disclaimer + "\n")
	return writeAll(w, b.String())
}

func printCommandHelp(w io.Writer, c *command) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nUsage: whts %s", c.summary, c.name)
	if c.usage != "" {
		b.WriteString(" " + c.usage)
	}
	b.WriteString(" [flags]\n")
	if c.details != "" {
		b.WriteString("\n" + strings.TrimRight(c.details, "\n") + "\n")
	}
	b.WriteString("\n" + globalHelp)
	b.WriteString("\n" + Disclaimer + "\n")
	return writeAll(w, b.String())
}

func runHelp(w io.Writer, args []string) error {
	if len(args) == 0 {
		return printMainHelp(w)
	}
	if len(args) > 1 {
		return output.New(output.CodeUsage, "too many arguments")
	}
	c := lookup(args[0])
	if c == nil || c.hidden {
		return output.New(output.CodeUsage, "unknown command")
	}
	return printCommandHelp(w, c)
}

func printVersion(w io.Writer) error {
	rev := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				rev = " " + s.Value[:12]
			}
		}
	}
	return writeAll(w, fmt.Sprintf("whts %s%s (%s, %s/%s)\n%s\n",
		version, rev, runtime.Version(), runtime.GOOS, runtime.GOARCH, Disclaimer))
}

func writeAll(w io.Writer, s string) error {
	if _, err := io.WriteString(w, s); err != nil {
		return output.Wrap(err, output.CodeIO, "cannot write output")
	}
	return nil
}
