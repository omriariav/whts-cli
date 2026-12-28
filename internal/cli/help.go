package cli

import (
	"fmt"
	"io"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/omriariav/whts-cli/internal/output"
)

// version overrides the version from the build info when set at build time
// with -ldflags "-X github.com/omriariav/whts-cli/internal/cli.version=v0.1.0".
// It is not needed for go install ...@v0.1.0, which records the tag itself.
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
	b.WriteString("\n" + rangeNote)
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
	info, _ := debug.ReadBuildInfo()
	return writeAll(w, fmt.Sprintf("whts %s (%s, %s/%s)\n%s\n",
		versionString(version, info), runtime.Version(), runtime.GOOS, runtime.GOARCH, Disclaimer))
}

// release matches a tagged module version (v0.1.0, v0.2.0-rc.1) and
// pseudo matches the version Go stamps on an untagged commit.
var (
	release = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	pseudo  = regexp.MustCompile(`(^|[.-])(0\.)?[0-9]{14}-[0-9a-f]{12}$`)
)

// versionString is the version --version prints: a -X override if set,
// else the release tag the module was built at (go install ...@v0.1.0),
// else "dev"; followed by the commit when the build recorded one, with
// "-dirty" for uncommitted changes.
func versionString(override string, info *debug.BuildInfo) string {
	v := "dev"
	rev, dirty := "", false
	if info != nil {
		if mv := strings.TrimSuffix(info.Main.Version, "+dirty"); release.MatchString(mv) && !pseudo.MatchString(mv) {
			v = mv
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if override != "" && override != "dev" {
		v = override
	}
	if len(rev) >= 12 {
		v += " " + rev[:12]
		if dirty {
			v += "-dirty"
		}
	}
	return v
}

func writeAll(w io.Writer, s string) error {
	if _, err := io.WriteString(w, s); err != nil {
		return output.Wrap(err, output.CodeIO, "cannot write output")
	}
	return nil
}
