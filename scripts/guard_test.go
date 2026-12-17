package scripts

// Tests for whatsapp-guard.sh. They run the script with an invented HOME,
// TMPDIR and PATH, so the real WhatsApp folder is never in reach.

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

const (
	groupDir     = "Library/Group Containers"
	containerDir = "Library/Containers"
	sharedName   = "group.net.whatsapp.WhatsApp.shared"
	appName      = "net.whatsapp.WhatsApp"
	prefix       = "whatsapp-guard: "
)

type world struct {
	home, tmp, outside string
	env                []string
}

// newWorld makes an invented HOME whose path has a quote, a space and
// parentheses, with both WhatsApp folders holding a file.
func newWorld(t *testing.T) *world {
	t.Helper()
	root := t.TempDir()
	w := &world{
		home:    filepath.Join(root, `ho me'(x")=y`),
		tmp:     filepath.Join(root, "tmp"),
		outside: filepath.Join(root, "outside"),
	}
	for _, d := range []string{
		filepath.Join(w.home, groupDir, sharedName),
		filepath.Join(w.home, containerDir, appName),
		filepath.Join(w.home, groupDir, "group.example.other"),
		w.tmp, w.outside,
	} {
		mkdir(t, d)
		write(t, filepath.Join(d, "f"), "content")
	}
	w.env = []string{"HOME=" + w.home, "TMPDIR=" + w.tmp, "PATH=/usr/bin:/bin", "LC_ALL=C"}
	return w
}

func requireSandbox(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the guard runs on macOS only")
	}
	// macOS cannot start a sandbox inside another one, for example inside
	// an agent's own sandbox.
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skip("sandbox-exec cannot start here: " + err.Error())
	}
}

func script(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("whatsapp-guard.sh")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type result struct {
	stdout, stderr string
	code           int
}

func run(t *testing.T, env []string, stdin string, name string, args ...string) result {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run: %v", err)
		}
		code = exit.ExitCode()
	}
	return result{out.String(), errb.String(), code}
}

func (w *world) guard(t *testing.T, args ...string) result {
	t.Helper()
	return run(t, w.env, "", script(t), args...)
}

// readable reports whether path can be listed or read inside the guard.
func (w *world) readable(t *testing.T, path string) bool {
	t.Helper()
	r := w.guard(t, "/bin/ls", "-a", path)
	if r.code != 0 && r.code != 1 {
		t.Fatalf("ls inside the guard: exit %d, stderr %q", r.code, r.stderr)
	}
	return r.code == 0
}

func TestGuardBlocksWhatsAppFolders(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)

	// A WhatsApp entry that is a symlink to a folder elsewhere.
	elsewhere := filepath.Join(w.outside, "linked")
	mkdir(t, elsewhere)
	linked := filepath.Join(w.home, groupDir, "group.net.whatsapp.Linked")
	if err := os.Symlink(elsewhere, linked); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		filepath.Join(w.home, groupDir, sharedName),
		filepath.Join(w.home, groupDir, sharedName, "f"),
		filepath.Join(w.home, containerDir, appName, "f"),
		linked,
		elsewhere,
	} {
		if !exists(p) {
			t.Fatalf("setup: %s missing", filepath.Base(p))
		}
		if w.readable(t, p) {
			t.Errorf("%s is readable inside the guard", rel(w, p))
		}
	}
	for _, p := range []string{
		filepath.Join(w.home, groupDir, "group.example.other", "f"),
		filepath.Join(w.home, groupDir),
		w.outside,
	} {
		if !w.readable(t, p) {
			t.Errorf("%s is not readable inside the guard", rel(w, p))
		}
	}

	// Another case for the same folder, where the file system ignores case.
	upper := filepath.Join(w.home, "library/group containers", strings.ToUpper(sharedName), "f")
	if exists(upper) && w.readable(t, upper) {
		t.Error("a case variant of the WhatsApp folder is readable inside the guard")
	}

	// No writes either: not a new file, not a new WhatsApp-named folder.
	r := w.guard(t, "/usr/bin/touch", filepath.Join(w.home, groupDir, sharedName, "new"))
	if r.code == 0 {
		t.Error("a file could be written in the WhatsApp folder")
	}
	r = w.guard(t, "/bin/mkdir", filepath.Join(w.home, groupDir, "group.net.whatsapp.New"))
	if r.code == 0 {
		t.Error("a new WhatsApp-named folder could be made")
	}
}

func TestGuardSymlinkedHome(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)
	link := filepath.Join(w.outside, "home-link")
	if err := os.Symlink(w.home, link); err != nil {
		t.Fatal(err)
	}
	w.env[0] = "HOME=" + link
	for _, p := range []string{
		filepath.Join(link, groupDir, sharedName, "f"),
		filepath.Join(w.home, groupDir, sharedName, "f"),
	} {
		if w.readable(t, p) {
			t.Errorf("%s is readable with a symlinked HOME", rel(w, p))
		}
	}
}

func TestGuardBlocksSnapshots(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)
	uid := strconv.Itoa(os.Getuid())
	snap := filepath.Join(w.outside, "whts-snapshot-"+uid+"-abc123")
	mkdir(t, filepath.Join(snap, "data"))
	write(t, filepath.Join(snap, "data", "db"), "content")
	if w.readable(t, snap) || w.readable(t, filepath.Join(snap, "data", "db")) {
		t.Error("a whts snapshot is readable inside the guard")
	}
	if r := w.guard(t, "/bin/mkdir", filepath.Join(w.tmp, "whts-snapshot-"+uid+"-new")); r.code == 0 {
		t.Error("a whts snapshot folder could be made inside the guard")
	}
	other := filepath.Join(w.outside, "whts-snapshot-"+uid+"0-abc")
	mkdir(t, other)
	if !w.readable(t, other) {
		t.Error("another user's snapshot name is blocked")
	}
}

func TestGuardPassesThrough(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)
	args := []string{"a b", `'"()`, "", "-x", "--", "$HOME", "*"}
	r := run(t, w.env, "line one\nline two\n", script(t),
		append([]string{"/bin/sh", "-c", `printf '%s\n' "$#" "$@"; cat; exit 9`, "sh"}, args...)...)
	if r.code != 9 {
		t.Errorf("exit code %d, want 9 (stderr %q)", r.code, r.stderr)
	}
	want := "7\n" + strings.Join(args, "\n") + "\nline one\nline two\n"
	if r.stdout != want {
		t.Errorf("stdout %q, want %q", r.stdout, want)
	}
	if r.stderr != "" {
		t.Errorf("stderr %q, want nothing", r.stderr)
	}

	// The proof lists the WhatsApp folders and prints nothing.
	r = w.guard(t, "/usr/bin/true")
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("true: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	// A command name is looked up in PATH; "--" ends the guard's options.
	r = w.guard(t, "--", "sh", "-c", "exit 4")
	if r.code != 4 {
		t.Errorf("exit code %d, want 4", r.code)
	}
	// Nothing is left behind in TMPDIR.
	if entries, err := os.ReadDir(w.tmp); err != nil || len(entries) != 1 {
		t.Errorf("TMPDIR has %d entries, want only the setup file", len(entries))
	}
}

// listen opens a unix socket in a short folder (socket paths are limited to
// 104 bytes) whose name has a space and a comma, and counts connections.
func listen(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sub := filepath.Join(dir, "a b,c")
	mkdir(t, sub)
	path := filepath.Join(sub, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var n atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = c.Close()
		}
	}()
	return path, &n
}

func TestGuardTerminalSockets(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)
	tmux, tmuxConns := listen(t)
	rex, rexConns := listen(t)
	// /tmp is a symlink, so the sockets are named by an unresolved path.
	rexURL := "unix://" + strings.NewReplacer(" ", "%20", ",", "%2C").Replace(rex)
	env := append(w.env, "TMUX="+tmux+",123,0", "REX_SERVER="+rexURL)

	connect := func(extra ...string) {
		for _, sock := range []string{tmux, rex} {
			args := append(extra, "/usr/bin/nc", "-U", "-w", "1", sock)
			_ = run(t, env, "", script(t), args...)
		}
	}
	connect()
	if tmuxConns.Load() != 0 || rexConns.Load() != 0 {
		t.Errorf("connections inside the guard: tmux %d, rex %d, want 0", tmuxConns.Load(), rexConns.Load())
	}
	connect("--allow-terminal-control")
	if tmuxConns.Load() == 0 || rexConns.Load() == 0 {
		t.Errorf("--allow-terminal-control: tmux %d, rex %d connections, want 1 each", tmuxConns.Load(), rexConns.Load())
	}
}

// refusal checks one line on stderr, with no path or argument in it, and
// that the command never ran.
func refusal(t *testing.T, w *world, env []string, code int, args ...string) {
	t.Helper()
	marker := filepath.Join(w.outside, "started")
	r := run(t, env, "", script(t), append(args, "/usr/bin/touch", marker)...)
	if r.code != code {
		t.Errorf("%q: exit %d, want %d (stderr %q)", args, r.code, code, r.stderr)
	}
	if exists(marker) {
		t.Errorf("%q: the command was started", args)
	}
	if !strings.HasPrefix(r.stderr, prefix) || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("%q: stderr %q, want one guard line", args, r.stderr)
	}
	for _, leak := range []string{"/", "secret-arg", "ho me"} {
		if strings.Contains(r.stderr, leak) {
			t.Errorf("%q: stderr %q contains %q", args, r.stderr, leak)
		}
	}
	if r.stdout != "" {
		t.Errorf("%q: stdout %q", args, r.stdout)
	}
}

func TestGuardRefuses(t *testing.T) {
	requireSandbox(t)
	w := newWorld(t)
	refusal(t, w, w.env, 2, "--secret-arg")
	refusal(t, w, w.env, 2, "--", "-secret-arg")

	// Codex is refused by name, before anything else is checked.
	for _, name := range []string{"codex", "Codex"} {
		r := w.guard(t, filepath.Join(w.outside, name), "--secret-arg")
		if r.code != 2 || !strings.Contains(r.stderr, "docs/guard.md") ||
			strings.Contains(r.stderr, "outside") || strings.Contains(r.stderr, "secret-arg") {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
	}

	r := w.guard(t, "no-such-secret-arg")
	if r.code != 127 || r.stderr != prefix+"command not found; nothing was started\n" {
		t.Errorf("missing command: exit %d, stderr %q", r.code, r.stderr)
	}
	r = w.guard(t)
	if r.code != 2 || !strings.HasPrefix(r.stderr, prefix) {
		t.Errorf("no command: exit %d, stderr %q", r.code, r.stderr)
	}
	r = w.guard(t, "--help")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "usage:") {
		t.Errorf("--help: exit %d, stdout %q", r.code, r.stdout)
	}

	env := func(extra ...string) []string {
		return append(append([]string{}, w.env...), extra...)
	}
	refusal(t, w, env("REX_SERVER=tcp://127.0.0.1:1"), 125)
	refusal(t, w, env("REX_SERVER=unix://relative/secret-arg"), 125)
	refusal(t, w, env("TMUX=relative,1,0"), 125)
	refusal(t, w, env("REX_SERVER=unix:///tmp/a%00b"), 125)
	noHome := env()
	noHome[0] = "HOME=" + filepath.Join(w.outside, "missing home")
	refusal(t, w, noHome, 125)
	noHome[0] = "HOME=relative"
	refusal(t, w, noHome, 125)
}

// mutate writes a copy of the script with one rule weakened.
func mutate(t *testing.T, from, to string) string {
	t.Helper()
	src, err := os.ReadFile(script(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(src, []byte(from)) {
		t.Fatalf("the script no longer contains %q", from)
	}
	p := filepath.Join(t.TempDir(), "guard.sh")
	if err := os.WriteFile(p, bytes.ReplaceAll(src, []byte(from), []byte(to)), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// The proof must stop the command when a rule does not hold.
func TestGuardFailsClosed(t *testing.T) {
	requireSandbox(t)
	for _, tc := range []struct {
		name, from, to string
		whatsapp       bool
	}{
		{"folder rule", "(deny file-read* file-write* (prefix", "(allow file-read* file-write* (prefix", true},
		{"snapshot rule", "(deny file-read* file-write* (regex", "(allow file-read* file-write* (regex", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			if !tc.whatsapp {
				for _, d := range []string{groupDir, containerDir} {
					if err := os.RemoveAll(filepath.Join(w.home, d)); err != nil {
						t.Fatal(err)
					}
				}
			}
			marker := filepath.Join(w.outside, "started")
			r := run(t, w.env, "", "/bin/sh", mutate(t, tc.from, tc.to), "/usr/bin/touch", marker)
			if r.code != 125 || exists(marker) {
				t.Errorf("weakened %s: exit %d, started %v", tc.name, r.code, exists(marker))
			}
			if r.stderr != prefix+"the sandbox did not block the WhatsApp folders; nothing was started\n" || r.stdout != "" {
				t.Errorf("weakened %s: stdout %q, stderr %q", tc.name, r.stdout, r.stderr)
			}
		})
	}
	// A HOME without WhatsApp folders is fine.
	w := newWorld(t)
	if err := os.RemoveAll(filepath.Join(w.home, "Library")); err != nil {
		t.Fatal(err)
	}
	if r := w.guard(t, "/usr/bin/true"); r.code != 0 || r.stderr != "" {
		t.Errorf("no WhatsApp folder: exit %d, stderr %q", r.code, r.stderr)
	}
}

func TestGuardNotMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("checks the refusal on other systems")
	}
	w := newWorld(t)
	refusal(t, w, w.env, 125)
}

// whts inside the guard reports no access to a folder it can read outside.
func TestGuardWhts(t *testing.T) {
	requireSandbox(t)
	if testing.Short() {
		t.Skip("builds whts")
	}
	w := newWorld(t)
	shared := filepath.Join(w.home, groupDir, sharedName)
	if err := os.RemoveAll(shared); err != nil {
		t.Fatal(err)
	}
	f := fixture.BuildIn(t, filepath.Join(w.outside, "fixture"), fixture.Standard())
	if err := os.Rename(f.Dir, shared); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(t.TempDir(), "whts")
	build := exec.Command("go", "build", "-trimpath", "-o", bin, "./cmd/whts")
	build.Dir = ".."
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	if r := run(t, w.env, "", bin, "doctor"); r.code != 0 {
		t.Fatalf("doctor outside the guard: exit %d, stderr %q", r.code, r.stderr)
	}
	for _, args := range [][]string{{"doctor"}, {"chats"}, {"search", "Example"}} {
		r := w.guard(t, append([]string{bin}, args...)...)
		// The error envelope goes to stdout once output has begun and to
		// stderr otherwise.
		if r.code != 3 || !strings.Contains(r.stdout+r.stderr, `"code":"no_access"`) {
			t.Errorf("%s inside the guard: exit %d, stdout %q, stderr %q", args[0], r.code, r.stdout, r.stderr)
		}
		for _, s := range f.Secrets() {
			if strings.Contains(r.stdout+r.stderr, s) {
				t.Errorf("%s inside the guard printed fixture content", args[0])
			}
		}
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func rel(w *world, p string) string {
	if r, err := filepath.Rel(filepath.Dir(w.home), p); err == nil {
		return r
	}
	return filepath.Base(p)
}
