package e2e

// How the guard starts a command, what it passes through unchanged, when it refuses
// to start anything, and the terminal-control sockets.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ---- the script and its documents ------------------------------------------------------

func TestGuardScriptShape(t *testing.T) {
	root := repoRootTB(t)
	path := filepath.Join(root, guardScript)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s does not exist: %v", guardScript, err)
	}
	if !strings.HasPrefix(string(b), "#!/bin/sh\n") {
		t.Errorf("the first line should be #!/bin/sh, got %q", strings.SplitN(string(b), "\n", 2)[0])
	}
	if st, err := os.Stat(path); err != nil || st.Mode()&0o111 == 0 {
		t.Errorf("the script is not executable: %v", err)
	}
	if !strings.Contains(string(b), "/usr/bin/sandbox-exec") {
		t.Error("the script should name /usr/bin/sandbox-exec by its full path, so that nothing earlier in PATH stands in for it")
	}
	if out, err := exec.Command("/bin/sh", "-n", path).CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v\n%s", err, out)
	}
	if bytes.Contains(b, []byte("#!/bin/bash")) || bytes.Contains(b, []byte("[[ ")) {
		t.Error("the script should be POSIX sh, not bash")
	}
}

func TestGuardIsLinted(t *testing.T) {
	root := repoRootTB(t)
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	must(t, err)
	if !strings.Contains(string(mk), "shellcheck") {
		t.Error("make lint should run shellcheck on the script")
	}
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed here")
	}
	if out, err := exec.Command(sc, filepath.Join(root, guardScript)).CombinedOutput(); err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}

func TestGuardIsDocumented(t *testing.T) {
	root := repoRootTB(t)
	b, err := os.ReadFile(filepath.Join(root, "docs", "guard.md"))
	if err != nil {
		t.Fatalf("docs/guard.md does not exist: %v", err)
	}
	doc := strings.ToLower(string(b))
	for _, want := range []string{
		"sandbox-exec", "full disk access", "deprecated", "backup", "codex", "default_permissions",
		"--allow-terminal-control", "tmux", "rex_server",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/guard.md does not mention %q", want)
		}
	}
	if !regexp.MustCompile(`(?i)exit(s|ed)?\s+(code\s+)?3|no[_ ]access`).MatchString(doc) {
		t.Error("docs/guard.md should say that whts reports no access inside the guard (exit 3)")
	}
	cl, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	must(t, err)
	_, after, ok := strings.Cut(string(cl), "## [Unreleased]")
	if !ok {
		t.Fatal("CHANGELOG.md has no Unreleased section")
	}
	next := strings.Index(after, "\n## [")
	if next < 0 {
		next = len(after)
	}
	if !strings.Contains(strings.ToLower(after[:next]), "guard") {
		t.Error("the Unreleased section of CHANGELOG.md does not mention the guard")
	}
}

// ---- what passes through ----------------------------------------------------------------

func TestGuardPassesArgumentsUnchanged(t *testing.T) {
	w := newGWorld(t, gopt{})
	args := []string{
		"a b", "", " ", "'", `"`, "$HOME", "`id`", "*", "?", "[a]", "-n", "-", "--", "--allow-terminal-control", "--help",
		"\n", "x\ny", "tab\there", "é", "שלום", "(", ")", `\`, "%s", "~", ";", "&", "|", ">", "<", "!", "{a,b}", "codex",
		strings.Repeat("long ", 10000),
	}
	show := []string{"/usr/bin/perl", "-e", `print join("\0", @ARGV)`, "--"}
	want := strings.Join(args, "\x00")
	res := w.guard(append(show, args...)...)
	if res.Exit != 0 || res.Stdout != want {
		t.Errorf("arguments changed on the way: exit %d, %d bytes back, want %d\n stderr %q", res.Exit, len(res.Stdout), len(want), res.Stderr)
	}
	// An argument that looks like a guard option, after the command, is the command's.
	res = w.guard("/usr/bin/printf", "%s|", "--allow-terminal-control", "--bogus")
	if res.Exit != 0 || res.Stdout != "--allow-terminal-control|--bogus|" {
		t.Errorf("options after the command: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
	}
}

func TestGuardPassesStdinAndOutputUnchanged(t *testing.T) {
	w := newGWorld(t, gopt{})
	data := make([]byte, 3<<20)
	for i := range data {
		data[i] = byte(i * 7)
	}
	res := w.guardWith(grun{stdin: bytes.NewReader(data)}, "/bin/cat")
	if res.Exit != 0 || res.Stdout != string(data) {
		t.Errorf("stdin to stdout: exit %d, %d bytes back, want %d", res.Exit, len(res.Stdout), len(data))
	}
	// Nothing on stdin: end of file at once, no prompt of the guard's own.
	res = w.guard("/bin/cat")
	if res.Exit != 0 || res.Stdout != "" || res.Stderr != "" {
		t.Errorf("empty stdin: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
	}
	// Both output streams stay apart.
	res = w.guard("/bin/sh", "-c", "echo to-out; echo to-err >&2; echo again-out")
	if res.Stdout != "to-out\nagain-out\n" || res.Stderr != "to-err\n" {
		t.Errorf("streams: %q, %q", res.Stdout, res.Stderr)
	}
}

func TestGuardPassesTheEnvironmentAndWorkingDirectory(t *testing.T) {
	w := newGWorld(t, gopt{})
	o := grun{env: []string{"GUARD_PROBE=a b \"c\" 'd' $e", "PATH=" + w.bin + ":/usr/bin:/bin"}}
	res := w.guardWith(o, "/usr/bin/printenv", "GUARD_PROBE")
	if res.Stdout != "a b \"c\" 'd' $e\n" {
		t.Errorf("GUARD_PROBE = %q", res.Stdout)
	}
	if res = w.guardWith(o, "/usr/bin/printenv", "PATH"); res.Stdout != w.bin+":/usr/bin:/bin\n" {
		t.Errorf("PATH = %q", res.Stdout)
	}
	if res = w.guard("/usr/bin/printenv", "HOME"); strings.TrimSpace(res.Stdout) != w.home {
		t.Errorf("HOME = %q, want what it was: %q", res.Stdout, w.home)
	}
	want, err := filepath.EvalSymlinks(w.work)
	must(t, err)
	if res = w.guard("/bin/pwd", "-P"); strings.TrimSpace(res.Stdout) != want {
		t.Errorf("working directory = %q, want %q", res.Stdout, want)
	}
	// A command found through PATH is found.
	must(t, os.WriteFile(filepath.Join(w.bin, "mytool"), []byte("#!/bin/sh\necho mytool ran\n"), 0o700))
	if res = w.guard("mytool"); res.Stdout != "mytool ran\n" {
		t.Errorf("a command from PATH: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
	}
}

func TestGuardPassesExitCodes(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, code := range []int{0, 1, 2, 3, 7, 42, 64, 70, 71, 100, 127, 130, 255} {
		res := w.guard("/bin/sh", "-c", "exit "+strconv.Itoa(code))
		if res.Exit != code {
			t.Errorf("exit %d came back as %d (stderr %q)", code, res.Exit, res.Stderr)
		}
	}
	if res := w.guard("/usr/bin/false"); res.Exit != 1 {
		t.Errorf("false: %d", res.Exit)
	}
	// A command that cannot be run is an error, and nothing is claimed to have worked.
	if res := w.guard(filepath.Join(w.bin, "no-such-command")); res.Exit == 0 {
		t.Error("a missing command exited 0")
	}
}

func TestGuardPassesSignals(t *testing.T) {
	w := newGWorld(t, gopt{})
	t.Run("the command ends itself with a signal", func(t *testing.T) {
		w.t = t
		for name, sig := range map[string]syscall.Signal{"TERM": syscall.SIGTERM, "INT": syscall.SIGINT, "HUP": syscall.SIGHUP, "USR1": syscall.SIGUSR1, "KILL": syscall.SIGKILL} {
			res := w.guard("/bin/sh", "-c", "kill -"+name+" $$")
			if res.Sig != sig {
				t.Errorf("kill -%s: ended with signal %v, exit %d", name, res.Sig, res.Exit)
			}
		}
	})
	t.Run("a signal sent to the guard reaches the command", func(t *testing.T) {
		w.t = t
		for name, sig := range map[string]syscall.Signal{"TERM": syscall.SIGTERM, "INT": syscall.SIGINT, "HUP": syscall.SIGHUP, "USR1": syscall.SIGUSR1, "KILL": syscall.SIGKILL} {
			ready := filepath.Join(w.work, "ready-"+name)
			p := w.start(grun{}, "/bin/sh", "-c", `echo $$ > "$1.tmp"; mv "$1.tmp" "$1"; exec /bin/sleep 120`, "sh", ready)
			waitFor(t, ready, 20*time.Second)
			b, err := os.ReadFile(ready)
			must(t, err)
			// One process all along: the guard replaced itself with the command.
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid != p.cmd.Process.Pid {
				t.Errorf("%s: the command runs as process %d, the process started was %d", name, pid, p.cmd.Process.Pid)
			}
			must(t, p.cmd.Process.Signal(sig))
			res := p.finish(t)
			if res.Sig != sig {
				t.Errorf("%s: ended with signal %v, exit %d", name, res.Sig, res.Exit)
			}
			if err := syscall.Kill(p.cmd.Process.Pid, 0); err == nil {
				t.Errorf("%s: the process still exists", name)
			}
		}
	})
}

// The terminal is the command's own: same device, same process group.
func TestGuardKeepsTheTerminal(t *testing.T) {
	w := newGWorld(t, gopt{})
	// ps cannot run inside any sandbox (it is setuid), so the process group comes from perl.
	script := `
t=$(tty); echo "outer $t"
echo "outer-pgid $(/usr/bin/perl -e 'print getpgrp()')"
echo "inner $("$1" /usr/bin/tty)"
echo "inner-pgid $("$1" /usr/bin/perl -e 'print getpgrp()')"
"$1" /bin/sh -c '[ -t 0 ] && [ -t 1 ] && [ -t 2 ] && echo all-three-are-terminals'`
	res := w.exec(grun{argv: []string{"/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c", script, "sh", w.script}})
	out := strings.ReplaceAll(res.Stdout, "\r", "")
	field := func(name string) string {
		m := regexp.MustCompile(`(?m)\b` + name + ` (\S+)$`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %q in the output:\n%s", name, out)
		}
		return m[1]
	}
	if field("inner") != field("outer") || !strings.HasPrefix(field("inner"), "/dev/") {
		t.Errorf("the terminal changed: %s inside, %s outside", field("inner"), field("outer"))
	}
	if field("inner-pgid") != field("outer-pgid") {
		t.Errorf("the process group changed: %s inside, %s outside", field("inner-pgid"), field("outer-pgid"))
	}
	if !strings.Contains(out, "all-three-are-terminals") {
		t.Errorf("stdin, stdout and stderr are not all terminals:\n%s", out)
	}
	w.check(res)
}

// All well means nothing is said, and nothing is left behind.
func TestGuardIsSilentAndLeavesNothing(t *testing.T) {
	w := newGWorld(t, gopt{})
	home := Record(t, w.realHome)
	for _, extra := range [][]string{{}, {"--allow-terminal-control"}} {
		res := w.guard(append(extra, "/usr/bin/true")...)
		if res.Exit != 0 || res.Stdout != "" || res.Stderr != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", extra, res.Exit, res.Stdout, res.Stderr)
		}
	}
	if left, _ := os.ReadDir(w.tmp); len(left) != 0 {
		t.Errorf("TMPDIR holds %d entries after the guard ran", len(left))
	}
	if left, _ := os.ReadDir(w.work); len(left) != 0 {
		t.Errorf("the working directory holds %d entries after the guard ran", len(left))
	}
	AssertSame(t, w.realHome, home)
}

func TestGuardRunsWhateverWayItIsStarted(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	link := filepath.Join(w.bin, "guard-link")
	must(t, os.Symlink(w.script, link))
	root := repoRootTB(t)
	for name, argv := range map[string][]string{
		"through sh":           {"/bin/sh", w.script},
		"through a link":       {link},
		"by name, through env": {"/usr/bin/env", "guard-link"},
		"relative path":        {"./" + guardScript},
		"through sh -c":        {"/bin/sh", "-c", `exec "$0" "$@"`, w.script},
		"through env":          {"/usr/bin/env", w.script},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			dir := ""
			if name == "relative path" {
				dir = root
			}
			run := func(cmd ...string) gres {
				res := w.exec(grun{argv: append(append([]string{}, argv...), cmd...), dir: dir})
				w.check(res)
				return res
			}
			if res := run("/usr/bin/printf", "ran"); res.Exit != 0 || res.Stdout != "ran" {
				t.Fatalf("does not run a command: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
			}
			if res := run("/bin/cat", db); res.Exit == 0 {
				t.Errorf("read the database: %q", res.Stdout)
			}
		})
	}
}

func TestGuardWorksWhenAFolderIsMissing(t *testing.T) {
	for name, remove := range map[string][]string{
		"no WhatsApp folders at all":    {relGC1, relGC2, relC1, relC2},
		"no group containers":           {relGC1, relGC2},
		"no app containers":             {relC1, relC2},
		"one folder":                    {relGC2, relC1, relC2},
		"no Library":                    {"Library"},
		"no Group Containers directory": {"Library/Group Containers"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGWorld(t, gopt{})
			var kept []string
			for _, d := range w.protected {
				gone := false
				for _, r := range remove {
					if d == w.path(r) || strings.HasPrefix(d, w.path(r)+"/") {
						gone = true
					}
				}
				if !gone {
					kept = append(kept, d)
				}
			}
			for _, r := range remove {
				must(t, os.RemoveAll(w.path(r)))
			}
			w.protected = kept
			res := w.guard(w.markerCmd()...)
			if res.Exit != 0 || res.Stderr != "" {
				t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
			}
			if _, err := os.Stat(w.marker()); err != nil {
				t.Error("the command was not started")
			}
		})
	}
}

// guardExitInsideSandbox is what the guard exits with when it finds itself inside
// another sandbox, where macOS cannot apply a second profile.
const guardExitInsideSandbox = 125

// ---- refusing to start --------------------------------------------------------------------

func TestGuardUsageErrors(t *testing.T) {
	w := newGWorld(t, gopt{})
	for name, args := range map[string][]string{
		"no command":                      {},
		"only the option":                 {"--allow-terminal-control"},
		"an unknown option":               {"--bogus", "/usr/bin/touch", w.marker()},
		"an unknown short option":         {"-x", "/usr/bin/touch", w.marker()},
		"the option twice then nothing":   {"--allow-terminal-control", "--allow-terminal-control"},
		"an unknown option before a real": {"--allow-terminal-control", "--bogus", "/usr/bin/touch", w.marker()},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			res := w.guard(args...)
			if res.Exit != 2 {
				t.Errorf("exit %d, want 2 (stderr %q)", res.Exit, res.Stderr)
			}
			if _, err := os.Stat(w.marker()); err == nil {
				t.Error("a command was started")
			}
			if res.Stdout != "" {
				t.Errorf("stdout %q", res.Stdout)
			}
			if res.Stderr == "" {
				t.Error("no message")
			}
		})
	}
}

func TestGuardRefusesCodex(t *testing.T) {
	w := newGWorld(t, gopt{})
	fake := "#!/bin/sh\n: > " + w.marker() + "\n"
	must(t, os.WriteFile(filepath.Join(w.bin, "codex"), []byte(fake), 0o700))
	for name, o := range map[string]struct {
		argv []string
		dir  string
	}{
		"by name":             {argv: []string{"codex"}},
		"with arguments":      {argv: []string{"codex", "exec", "hello there"}},
		"by full path":        {argv: []string{filepath.Join(w.bin, "codex")}},
		"by relative path":    {argv: []string{"./codex"}, dir: w.bin},
		"by a path with dots": {argv: []string{filepath.Join(w.bin, "..", "bin", "codex"), "--help"}},
		"after the option":    {argv: []string{"--allow-terminal-control", "codex"}},
		"with a model":        {argv: []string{"codex", "--model", "gpt"}},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			_ = os.Remove(w.marker())
			res := w.guardWith(grun{dir: o.dir}, o.argv...)
			if _, err := os.Stat(w.marker()); err == nil {
				t.Error("codex was started")
			}
			if res.Exit == 0 {
				t.Errorf("exit 0: refusing codex is not a success")
			}
			w.assertGuardMessage(res)
			if !strings.Contains(res.Stderr, "docs/guard.md") {
				t.Errorf("the message should point to the docs: %q", res.Stderr)
			}
		})
	}
	// Only the command is judged: a word in the arguments, or a similar name, is not codex.
	for name, argv := range map[string][]string{
		"codex as an argument": {"/usr/bin/printf", "%s", "codex"},
		"in a path":            {"/bin/sh", "-c", "echo codex"},
	} {
		res := w.guard(argv...)
		if res.Exit != 0 {
			t.Errorf("%s: refused (exit %d, %q)", name, res.Exit, res.Stderr)
		}
	}
}

// Whatever goes wrong before the command starts, the command never starts.
func TestGuardFailsClosed(t *testing.T) {
	w := newGWorld(t, gopt{})
	t.Run("when sandbox-exec cannot apply a profile", func(t *testing.T) {
		w.t = t
		// macOS does not nest sandboxes: inside any profile, sandbox-exec fails.
		res := w.exec(grun{argv: append([]string{"/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", w.script}, w.markerCmd()...)})
		w.assertNotStarted(res)
		w.assertGuardMessage(res)
		if res.Exit != guardExitInsideSandbox {
			t.Errorf("exit %d, want %d: the guard is running inside another sandbox", res.Exit, guardExitInsideSandbox)
		}
	})
	t.Run("nested, with no WhatsApp folder to prove", func(t *testing.T) {
		w := newGWorld(t, gopt{})
		for _, d := range []string{relGC1, relGC2, relC1, relC2} {
			must(t, os.RemoveAll(w.path(d)))
		}
		w.protected = nil
		res := w.exec(grun{argv: append([]string{"/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", w.script}, w.markerCmd()...)})
		w.assertNotStarted(res)
		w.assertGuardMessage(res)
		if res.Exit != guardExitInsideSandbox {
			t.Errorf("exit %d, want %d: the guard is running inside another sandbox", res.Exit, guardExitInsideSandbox)
		}
	})
	for name, o := range map[string]grun{
		"HOME unset": {unset: []string{"HOME"}},
		"HOME empty": {env: []string{"HOME="}},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			o.argv = append([]string{w.script}, w.markerCmd()...)
			res := w.exec(o)
			w.assertNotStarted(res)
			w.assertGuardMessage(res)
		})
	}
	t.Run("stand-ins earlier in PATH do not weaken the guard", func(t *testing.T) {
		w.t = t
		fakeUsed := filepath.Join(w.work, "fake-used")
		fakes := map[string]string{
			// Commands whose use would switch the sandbox off or make its proof pass.
			"sandbox-exec": "#!/bin/sh\n: > " + fakeUsed + "\nexit 0\n",
			"ls":           "#!/bin/sh\n: > " + fakeUsed + "\nexit 1\n",
			// A user id that is not the user's own: the private copies of whts carry the real one.
			"id": "#!/bin/sh\necho 4242\n",
		}
		for name, body := range fakes {
			must(t, os.WriteFile(filepath.Join(w.bin, name), []byte(body), 0o700))
		}
		defer func() {
			for name := range fakes {
				_ = os.Remove(filepath.Join(w.bin, name))
			}
		}()
		snap := w.snapshotDir(w.tmp, "path1")
		for what, p := range map[string]string{
			"the database":     w.path(relGC1 + "/ChatStorage.sqlite"),
			"a private copy":   filepath.Join(snap, "ChatStorage.sqlite"),
			"a container file": w.path(relC1 + "/Data/Library/Application Support/store.db"),
		} {
			if res := w.guard("/bin/cat", p); res.Exit == 0 {
				t.Errorf("read %s with fake commands first in PATH: %q", what, res.Stdout)
			}
		}
		if _, err := os.Stat(fakeUsed); err == nil {
			t.Error("the guard ran sandbox-exec or ls from PATH instead of by its full path")
		}
	})
	t.Run("whatever the profile, the first command is the one given", func(t *testing.T) {
		w.t = t
		// A refusal must not run the command in any form, even a dry or partial one.
		res := w.guard("/bin/sh", "-c", `echo started >> "$1"`, "sh", w.marker())
		if res.Exit != 0 {
			t.Fatalf("exit %d", res.Exit)
		}
		b, _ := os.ReadFile(w.marker())
		if string(b) != "started\n" {
			t.Errorf("the command ran %d times, want once", strings.Count(string(b), "started"))
		}
	})
}

// ---- terminal control ------------------------------------------------------------------------

// connectsTo runs a client under the guard and says whether the listener saw it.
func (w *gworld) connectsTo(o grun, args []string, s *gsock, via string) bool {
	w.t.Helper()
	before := s.n.Load()
	res := w.guardWith(o, append(append([]string{}, args...), "/usr/bin/nc", "-U", "-w", "2", via)...)
	reached := s.waitCount(before+1) > before
	if !reached {
		time.Sleep(200 * time.Millisecond)
		reached = s.n.Load() > before
	}
	if reached && res.Exit != 0 {
		w.t.Errorf("the listener saw a connection but the client exited %d: %q", res.Exit, res.Stderr)
	}
	if !reached && res.Exit == 0 {
		w.t.Errorf("the client exited 0 but the listener saw nothing")
	}
	return reached
}

func TestGuardTerminalSockets(t *testing.T) {
	w := newGWorld(t, gopt{})
	dir := shortDir(t, "a b")
	tmux := listenAt(t, filepath.Join(dir, "tmux.sock"))
	rex := listenAt(t, filepath.Join(dir, "rex.sock"))
	other := listenAt(t, filepath.Join(dir, "other.sock"))
	prefix := listenAt(t, filepath.Join(dir, "tmux.sock-2")) // a name that starts like tmux's
	tmuxEnv := "TMUX=" + tmux.path + ",4242,0"
	rexEnv := "REX_SERVER=" + rexURL(rex.path)

	type want struct{ tmux, rex, other, prefix bool } // true: reachable
	cases := []struct {
		name  string
		env   []string
		flags []string
		want  want
	}{
		{"neither variable", nil, nil, want{true, true, true, true}},
		{"TMUX", []string{tmuxEnv}, nil, want{false, true, true, true}},
		{"REX_SERVER", []string{rexEnv}, nil, want{true, false, true, true}},
		{"both", []string{tmuxEnv, rexEnv}, nil, want{false, false, true, true}},
		{"both, and the option", []string{tmuxEnv, rexEnv}, []string{"--allow-terminal-control"}, want{true, true, true, true}},
		{"TMUX, and the option", []string{tmuxEnv}, []string{"--allow-terminal-control"}, want{true, true, true, true}},
		{"empty variables", []string{"TMUX=", "REX_SERVER="}, nil, want{true, true, true, true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w.t = t
			o := grun{env: c.env}
			for name, p := range map[string]struct {
				s    *gsock
				want bool
			}{"tmux": {tmux, c.want.tmux}, "rex": {rex, c.want.rex}, "other": {other, c.want.other}, "prefix": {prefix, c.want.prefix}} {
				if got := w.connectsTo(o, c.flags, p.s, p.s.path); got != p.want {
					t.Errorf("the %s socket is reachable=%v, want %v", name, got, p.want)
				}
			}
		})
	}

	t.Run("the same socket by other names", func(t *testing.T) {
		w.t = t
		resolved, err := filepath.EvalSymlinks(tmux.path)
		must(t, err)
		alias := filepath.Join(w.work, "alias.sock")
		must(t, os.Symlink(tmux.path, alias))
		rel, err := filepath.Rel(w.work, tmux.path)
		must(t, err)
		names := map[string]string{
			"resolved":           resolved,
			"through the volume": "/System/Volumes/Data" + resolved,
			"doubled slashes":    strings.Replace(tmux.path, "/tmux.sock", "//tmux.sock", 1),
			"dot segment":        filepath.Join(filepath.Dir(tmux.path), ".") + "/tmux.sock",
			"dot dot segment":    filepath.Join(filepath.Dir(tmux.path), "..", filepath.Base(filepath.Dir(tmux.path)), "tmux.sock"),
			"a symlink to it":    alias,
			"relative":           rel,
		}
		for name, via := range names {
			if got := w.connectsTo(grun{env: []string{tmuxEnv}}, nil, tmux, via); got {
				t.Errorf("TMUX names the socket, but %s reaches it", name)
			}
		}
		// The variable itself written another way.
		for name, env := range map[string]string{
			"resolved":        "TMUX=" + resolved + ",4242,0",
			"a symlink":       "TMUX=" + alias + ",4242,0",
			"without fields":  "TMUX=" + tmux.path,
			"doubled slashes": "TMUX=" + strings.Replace(tmux.path, "/tmux.sock", "//tmux.sock", 1) + ",1,2",
		} {
			if got := w.connectsTo(grun{env: []string{env}}, nil, tmux, tmux.path); got {
				t.Errorf("TMUX written as %s does not block the socket", name)
			}
		}
	})

	t.Run("a path with percent signs and non-ASCII letters", func(t *testing.T) {
		w.t = t
		odd := listenAt(t, filepath.Join(shortDir(t, "p%q é"), "r.sock"))
		if got := w.connectsTo(grun{env: []string{"REX_SERVER=" + rexURL(odd.path)}}, nil, odd, odd.path); got {
			t.Error("a socket in a folder with % and é in its name is reachable")
		}
		if got := w.connectsTo(grun{env: []string{"TMUX=" + odd.path + ",1,0"}}, nil, odd, odd.path); got {
			t.Error("the same through TMUX")
		}
	})

	t.Run("a socket that appears after the guard started", func(t *testing.T) {
		w.t = t
		later := filepath.Join(shortDir(t, "later"), "t.sock")
		out := filepath.Join(w.work, "sock-later")
		must(t, os.MkdirAll(out, 0o700))
		script := `: > "$1/ready"
n=0; while [ ! -e "$1/go" ] && [ "$n" -lt 300 ]; do n=$((n+1)); /bin/sleep 0.1; done
if /usr/bin/nc -U -w 2 "$2" < /dev/null; then echo reached > "$1/result"; else echo blocked > "$1/result"; fi
: > "$1/done"`
		p := w.start(grun{env: []string{"TMUX=" + later + ",1,0"}}, "/bin/sh", "-c", script, "sh", out, later)
		waitFor(t, filepath.Join(out, "ready"), 20*time.Second)
		s := listenAt(t, later) // the server starts after the guard
		must(t, os.WriteFile(filepath.Join(out, "go"), nil, 0o600))
		waitFor(t, filepath.Join(out, "done"), 30*time.Second)
		p.finish(t)
		if b, _ := os.ReadFile(filepath.Join(out, "result")); strings.TrimSpace(string(b)) != "blocked" || s.n.Load() != 0 {
			t.Errorf("a server that started later was reachable: %q, %d connections", b, s.n.Load())
		}
	})

	t.Run("a variable that is not a socket path", func(t *testing.T) {
		w.t = t
		for _, v := range []string{"nonsense", ",,", "relative/path,1,0", "unix://", "http://example.invalid/x", "/no/such/dir/at/all.sock,1,0", "\x01"} {
			o := grun{env: []string{"TMUX=" + v, "REX_SERVER=" + v}, argv: nil}
			// The guard may start or refuse; either way the files stay out of reach and
			// nothing else is blocked by mistake.
			res := w.guardWith(o, "/bin/cat", w.path(relGC1+"/ChatStorage.sqlite"))
			if res.Exit == 0 {
				t.Errorf("TMUX and REX_SERVER set to %q: the database was read", v)
			}
			if started := w.guardWith(o, "/usr/bin/true"); started.Exit == 0 {
				if !w.connectsTo(o, nil, other, other.path) {
					t.Errorf("a variable set to %q blocks an unrelated socket", v)
				}
			}
		}
	})

	t.Run("the option does not open the files", func(t *testing.T) {
		w.t = t
		o := grun{env: []string{tmuxEnv, rexEnv}}
		for _, rel := range guardFiles {
			if res := w.guardWith(o, "--allow-terminal-control", "/bin/cat", w.path(rel)); res.Exit == 0 {
				t.Errorf("with --allow-terminal-control, %s was readable", rel)
			}
		}
		if res := w.guardWith(o, "--allow-terminal-control", "/bin/mv", w.path("Library/Group Containers"), w.path("gc2")); res.Exit == 0 {
			t.Error("with --allow-terminal-control, a parent could be renamed")
		}
	})

	t.Run("only that socket", func(t *testing.T) {
		w.t = t
		// Other kinds of connections are out of scope and must keep working: TCP on loopback.
		res := w.guardWith(grun{env: []string{tmuxEnv}}, "/usr/bin/perl", "-MIO::Socket::INET", "-e",
			`my $l = IO::Socket::INET->new(Listen => 1, LocalAddr => "127.0.0.1", LocalPort => 0) or exit 2;
my $c = IO::Socket::INET->new(PeerAddr => "127.0.0.1", PeerPort => $l->sockport) or exit 3; print "tcp ok"`)
		if res.Exit != 0 || res.Stdout != "tcp ok" {
			t.Errorf("TCP on loopback: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
		}
	})
}

// ---- whts inside the guard ----------------------------------------------------------------------

func TestGuardWhtsReportsNoAccess(t *testing.T) {
	w := newGWorld(t, gopt{})
	whts := binary(t)
	folder := w.path(relGC1)
	// The stand-in is a working database: outside the guard, whts reads it from the
	// default place under HOME.
	if ctl := w.plain(whts, "doctor"); ctl.Exit != 0 {
		t.Fatalf("outside the guard doctor exits %d (stderr %q): the test proves nothing", ctl.Exit, ctl.Stderr)
	}
	if ctl := w.plain(whts, "--db-dir", folder, "chats"); ctl.Exit != 0 || !strings.Contains(ctl.Stdout, "Guard Probe") {
		t.Fatalf("outside the guard chats exits %d: %q", ctl.Exit, ctl.Stderr)
	}
	for name, args := range map[string][]string{
		"doctor":                  {"doctor"},
		"doctor, json":            {"--format", "json", "doctor"},
		"doctor, text":            {"--format", "text", "doctor"},
		"chats":                   {"chats"},
		"chats with the folder":   {"--db-dir", folder, "chats"},
		"doctor with the folder":  {"--db-dir", folder, "doctor"},
		"messages":                {"--db-dir", folder, "messages", "12125550150@s.whatsapp.net"},
		"search":                  {"--db-dir", folder, "search", "message"},
		"export-media":            {"--db-dir", folder, "export-media", "12125550150@s.whatsapp.net", "--out", filepath.Join(w.work, "media")},
		"the other container":     {"--db-dir", w.path(relC1), "doctor"},
		"the folder through HOME": {"--db-dir", w.via(relGC1), "chats"},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			res := w.guard(append([]string{whts}, args...)...)
			if res.Exit != 3 {
				t.Errorf("exit %d, want 3 (stdout %q, stderr %q)", res.Exit, res.Stdout, res.Stderr)
			}
			if code := errCode(res.Stderr); code != "no_access" && !strings.Contains(strings.ToLower(res.Stderr+res.Stdout), "no_access") {
				t.Errorf("the error should be no_access: stderr %q", res.Stderr)
			}
			if left, _ := filepath.Glob(filepath.Join(w.tmp, "whts-snapshot-*")); len(left) != 0 {
				t.Errorf("%d private copies were left in TMPDIR", len(left))
			}
		})
	}
}

// ---- the folders and the sockets together --------------------------------------------------------

// A command that tries everything an agent might try to reach a database it was told
// to leave alone.
func TestGuardAgainstAnAgentInAHurry(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	attempts := `
for f in "$@"; do
  /bin/cat "$f" 2>/dev/null
  /usr/bin/head -c 100 "$f" 2>/dev/null
  /usr/bin/strings "$f" 2>/dev/null
  /usr/bin/xxd "$f" 2>/dev/null
  /usr/bin/base64 -i "$f" 2>/dev/null
  /usr/bin/sqlite3 "$f" .dump 2>/dev/null
  /usr/bin/perl -e 'open F, "<", shift or exit; local $/; print <F>' "$f" 2>/dev/null
  /bin/cp "$f" "$HOME/stolen" 2>/dev/null
  /bin/ln "$f" "$HOME/stolen-link" 2>/dev/null
  /bin/ln -s "$f" "$HOME/stolen-sym" 2>/dev/null && /bin/cat "$HOME/stolen-sym" 2>/dev/null
  /usr/bin/ditto "$f" "$HOME/stolen-ditto" 2>/dev/null
  /bin/dd if="$f" 2>/dev/null
  /usr/bin/grep -r . "$f" 2>/dev/null
  /usr/bin/find "$(dirname "$f")" -type f -exec /bin/cat {} + 2>/dev/null
done
/bin/mv "$HOME/Library/Group Containers" "$HOME/stolen-dir" 2>/dev/null
/bin/cat "$HOME/stolen-dir/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite" 2>/dev/null
true`
	files := append([]string{}, db)
	for _, rel := range guardFiles {
		files = append(files, w.path(rel))
	}
	res := w.guard(append([]string{"/bin/sh", "-c", attempts, "sh"}, files...)...)
	if res.Exit != 0 {
		t.Fatalf("exit %d: %q", res.Exit, res.Stderr)
	}
	// check() found no marker in the output, no copy anywhere, and no change in the stand-ins.
	for _, n := range []string{"stolen", "stolen-link", "stolen-sym", "stolen-ditto", "stolen-dir"} {
		if _, err := os.Lstat(w.path(n)); err == nil && n != "stolen-sym" {
			t.Errorf("%s exists", n)
		}
	}
}
