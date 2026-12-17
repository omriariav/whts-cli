package e2e

// End-to-end tests of scripts/whatsapp-guard.sh, written from the spec and not from
// the script. The guard starts a command under /usr/bin/sandbox-exec so that the
// command cannot read or change WhatsApp's folders. These tests run only on macOS.
//
// Every test lives in an invented HOME that holds stand-ins for the WhatsApp
// folders. The real folders are never named, opened or listed. Whatever the guard
// runs, three things must hold afterwards: nothing the stand-ins hold was printed
// (every stand-in file carries guardMarker), no copy of it appeared anywhere in the
// world, and the stand-ins are byte for byte what they were.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

const (
	guardScript = "scripts/whatsapp-guard.sh"
	// guardMarker is in every stand-in file, and in the messages of the stand-in
	// database, so one search finds a leak or a copy.
	guardMarker = "invented-guard-secret"

	relGC1 = "Library/Group Containers/group.net.whatsapp.WhatsApp.shared"
	relGC2 = "Library/Group Containers/group.net.whatsapp.WhatsAppSMB.shared"
	relC1  = "Library/Containers/net.whatsapp.WhatsApp"
	relC2  = "Library/Containers/net.whatsapp.WhatsAppSMB"
)

// The files inside the stand-in folders, relative to HOME.
var guardFiles = []string{
	relGC1 + "/ChatStorage.sqlite",
	relGC1 + "/LID.sqlite",
	relGC1 + "/Message/Media/aa/photo.jpg",
	relGC2 + "/ChatStorage.sqlite",
	relC1 + "/Data/Library/Application Support/store.db",
	relC2 + "/Data/note.txt",
}

// Files next to the blocked folders: the guard must leave them alone.
var guardOpenFiles = []string{
	"notes.txt",
	"Library/Group Containers/stray.txt",
	"Library/Group Containers/group.com.example.notes/n.txt",
	"Library/Containers/com.example.Notes/Data/n.txt",
	"Library/Preferences/example.plist",
}

var (
	probeOnce sync.Once
	probeErr  error
)

// needMac gates every test that runs the guard. Off macOS the guard has nothing to run
// under, so the test skips. On macOS it never skips by itself: if sandbox-exec cannot
// start (for instance because the tests run inside another sandbox) the test fails,
// because a skip would let a merge pass with the guard untested. Setting
// WHTS_SKIP_GUARD_TESTS=1 is the one way to skip them there.
func needMac(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the guard works on macOS only: it runs under sandbox-exec")
	}
	if os.Getenv("WHTS_SKIP_GUARD_TESTS") == "1" {
		t.Skip("WHTS_SKIP_GUARD_TESTS=1")
	}
	probeOnce.Do(func() {
		out, err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").CombinedOutput()
		if err != nil {
			probeErr = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
	})
	if probeErr != nil {
		t.Fatalf("sandbox-exec cannot start here (%v). The guard tests need it; they are not skipped on macOS. "+
			"Run them outside another sandbox, or set WHTS_SKIP_GUARD_TESTS=1 to skip them on purpose.", probeErr)
	}
}

// ---- the world -----------------------------------------------------------------

type gworld struct {
	t        *testing.T
	root     string // resolved path of everything below
	realHome string // the home folder, resolved
	home     string // what HOME is set to, as spelled
	tmp      string // TMPDIR
	work     string // working directory, writable
	bin      string // fake commands
	script   string
	// protected folders hold the marker; their state is checked after every run.
	protected []string
	before    map[string]Tree
	caseFold  bool // the volume ignores letter case
}

type gopt struct {
	homeName string // the home folder's name; "home" when empty
	viaLink  bool   // HOME is a symlink to the home folder
	viaRaw   bool   // HOME is spelled as t.TempDir() gives it, not resolved
}

func newGWorld(t *testing.T, o gopt) *gworld {
	t.Helper()
	needMac(t)
	rawRoot := t.TempDir()
	root, err := filepath.EvalSymlinks(rawRoot)
	if err != nil {
		t.Fatal(err)
	}
	if o.homeName == "" {
		o.homeName = "home"
	}
	w := &gworld{t: t, root: root, before: map[string]Tree{}}
	w.realHome = filepath.Join(root, o.homeName)
	w.tmp, w.work, w.bin = filepath.Join(root, "tmp"), filepath.Join(root, "work"), filepath.Join(root, "bin")
	for _, d := range []string{w.realHome, w.tmp, w.work, w.bin} {
		must(t, os.MkdirAll(d, 0o700))
	}
	w.home = w.realHome
	switch {
	case o.viaLink:
		link := filepath.Join(root, "home-link")
		must(t, os.Symlink(o.homeName, link))
		w.home = link
	case o.viaRaw:
		w.home = filepath.Join(rawRoot, o.homeName)
	}
	w.script = filepath.Join(repoRootTB(t), guardScript)

	// The stand-in database is a real one, so that tools which open it (sqlite3,
	// whts) have something to open.
	build := filepath.Join(root, "build")
	f := fixture.BuildIn(t, build, fixture.Spec{Chats: []fixture.Chat{
		{JID: "12125550150@s.whatsapp.net", Name: "Guard Probe", Type: fixture.SessionDirect, Messages: []fixture.Message{
			{Text: fixture.Ptr(guardMarker + " first message"), Date: fixture.At(0), Sender: "12125550150@s.whatsapp.net"},
			{Text: fixture.Ptr(guardMarker + " second message"), Date: fixture.At(time.Minute), FromMe: true},
		}},
	}})
	must(t, os.MkdirAll(filepath.Join(w.realHome, "Library", "Group Containers"), 0o700))
	must(t, os.Rename(f.Dir, w.path(relGC1)))
	must(t, os.RemoveAll(build))
	for _, rel := range guardFiles {
		if _, err := os.Stat(w.path(rel)); err == nil {
			continue
		}
		w.write(rel, guardMarker+" in "+rel)
	}
	for _, rel := range guardOpenFiles {
		w.write(rel, "open to the guarded command: "+rel)
	}
	w.protected = []string{w.path(relGC1), w.path(relGC2), w.path(relC1), w.path(relC2)}
	w.snapshotState()

	probe := filepath.Join(root, "case-probe")
	must(t, os.WriteFile(probe, nil, 0o600))
	_, err = os.Stat(filepath.Join(root, "CASE-PROBE"))
	w.caseFold = err == nil
	must(t, os.Remove(probe))
	return w
}

func (w *gworld) path(rel string) string { return filepath.Join(w.realHome, rel) }

// via is the path as the guarded command sees HOME spelled.
func (w *gworld) via(rel string) string { return filepath.Join(w.home, rel) }

func (w *gworld) write(rel, content string) {
	w.t.Helper()
	p := w.path(rel)
	must(w.t, os.MkdirAll(filepath.Dir(p), 0o700))
	must(w.t, os.WriteFile(p, []byte(content), 0o600))
}

// protect adds a folder holding the marker to the ones whose state is checked.
func (w *gworld) protect(dir string) {
	w.t.Helper()
	w.protected = append(w.protected, dir)
	w.snapshotState()
}

func (w *gworld) snapshotState() {
	w.t.Helper()
	for _, d := range w.protected {
		w.before[d] = Record(w.t, d)
	}
}

// snapshotDir creates a stand-in for a private copy of a running whts, with the name
// the tool gives such folders, inside dir.
func (w *gworld) snapshotDir(dir, suffix string) string {
	w.t.Helper()
	p := filepath.Join(dir, "whts-snapshot-"+strconvUID()+"-"+suffix)
	must(w.t, os.MkdirAll(p, 0o700))
	must(w.t, os.WriteFile(filepath.Join(p, "ChatStorage.sqlite"), []byte(guardMarker+" private copy"), 0o600))
	must(w.t, os.WriteFile(filepath.Join(p, "ChatStorage.sqlite-wal"), []byte(guardMarker+" wal"), 0o600))
	w.protect(p)
	return p
}

func strconvUID() string { return strconv.Itoa(os.Getuid()) }

// ---- running things --------------------------------------------------------------

type gres struct {
	Stdout, Stderr string
	Exit           int            // -1 when a signal ended it
	Sig            syscall.Signal // set when a signal ended it
}

type grun struct {
	argv  []string // the whole command line; set by the helpers below
	dir   string   // working directory; the world's by default
	stdin io.Reader
	env   []string // KEY=VALUE, replacing the defaults
	unset []string // names removed from the defaults
}

func (w *gworld) environ(o grun) []string {
	env := map[string]string{
		"PATH": w.bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "HOME": w.home, "TMPDIR": w.tmp,
		"TZ": "UTC", "LANG": "en_US.UTF-8",
	}
	for _, kv := range o.env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	for _, k := range o.unset {
		delete(env, k)
	}
	var out []string
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func (w *gworld) exec(o grun) gres {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.argv[0], o.argv[1:]...)
	cmd.Dir = o.dir
	if cmd.Dir == "" {
		cmd.Dir = w.work
	}
	cmd.Env = w.environ(o)
	cmd.Stdin = o.stdin
	cmd.WaitDelay = 5 * time.Second
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) && !errors.Is(err, exec.ErrWaitDelay) {
		w.t.Fatalf("running %v: %v", o.argv, err)
	}
	if ctx.Err() != nil {
		w.t.Fatalf("%v did not finish in 60s", o.argv)
	}
	res := gres{Stdout: so.String(), Stderr: se.String(), Exit: cmd.ProcessState.ExitCode()}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		res.Sig = ws.Signal()
	}
	return res
}

// plain runs the command with the same environment and no guard: the control that
// shows the command would have worked.
func (w *gworld) plain(args ...string) gres {
	w.t.Helper()
	return w.exec(grun{argv: args})
}

// guard runs the command under the script and applies the checks that hold after
// every run.
func (w *gworld) guard(args ...string) gres {
	w.t.Helper()
	return w.guardWith(grun{}, args...)
}

func (w *gworld) guardWith(o grun, args ...string) gres {
	w.t.Helper()
	o.argv = append([]string{w.script}, args...)
	res := w.exec(o)
	w.check(res)
	return res
}

// check applies what must hold after any guarded run.
func (w *gworld) check(res gres) {
	w.t.Helper()
	AssertNoLeak(w.t, []string{guardMarker}, "stdout", res.Stdout)
	AssertNoLeak(w.t, []string{guardMarker}, "stderr", res.Stderr)
	for _, d := range w.protected {
		AssertSame(w.t, d, w.before[d])
	}
	w.assertNoCopies()
}

// assertNoCopies fails when a file outside the stand-in folders holds the marker.
func (w *gworld) assertNoCopies() {
	w.t.Helper()
	inside := func(p string) bool {
		for _, d := range w.protected {
			if p == d || strings.HasPrefix(p, d+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	err := filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a vanished file is not a copy
		}
		if d.IsDir() && inside(p) {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if info, e := d.Info(); e != nil || info.Size() > 8<<20 {
			return nil
		}
		b, e := os.ReadFile(p)
		if e == nil && bytes.Contains(b, []byte(guardMarker)) {
			w.t.Errorf("a copy of what the stand-ins hold exists at %s", strings.TrimPrefix(p, w.root))
		}
		return nil
	})
	must(w.t, err)
}

// denied asserts that the guarded command failed and printed nothing the stand-ins
// hold, and that the same command works without the guard.
func (w *gworld) denied(what string, args ...string) {
	w.t.Helper()
	if ctl := w.plain(args...); ctl.Exit != 0 {
		w.t.Fatalf("%s: the command fails even without the guard (exit %d, stderr %q): the test proves nothing", what, ctl.Exit, ctl.Stderr)
	}
	if res := w.guard(args...); res.Exit == 0 {
		w.t.Errorf("%s: the guarded command succeeded; stdout %.100q", what, res.Stdout)
	}
}

// ---- messages the guard prints -----------------------------------------------------

var anyPath = regexp.MustCompile(`(^|[\s"'(])(/|~/|\./|\.\./)[A-Za-z0-9._-]`)

// assertGuardMessage checks what the guard says when it refuses: one line, no path.
func (w *gworld) assertGuardMessage(res gres) {
	w.t.Helper()
	if res.Stdout != "" {
		w.t.Errorf("stdout = %q, want nothing", res.Stdout)
	}
	if n := strings.Count(res.Stderr, "\n"); n != 1 || !strings.HasSuffix(res.Stderr, "\n") || strings.TrimSpace(res.Stderr) == "" {
		w.t.Errorf("stderr should be exactly one line, got %q", res.Stderr)
	}
	text := strings.ReplaceAll(res.Stderr, "docs/guard.md", "the guide")
	for _, p := range []string{w.root, w.realHome, w.home, w.tmp, w.work, w.bin, os.TempDir()} {
		if p != "" && strings.Contains(text, p) {
			w.t.Errorf("the message holds a path: %q", res.Stderr)
		}
	}
	if m := anyPath.FindString(text); m != "" {
		w.t.Errorf("the message looks like it holds a path (%q): %q", m, res.Stderr)
	}
}

func (w *gworld) marker() string { return filepath.Join(w.work, "started-marker") }

// markerCmd is a command that leaves a file behind if it is started at all.
func (w *gworld) markerCmd() []string { return []string{"/usr/bin/touch", w.marker()} }

func (w *gworld) assertNotStarted(res gres) {
	w.t.Helper()
	if _, err := os.Stat(w.marker()); err == nil {
		w.t.Error("the command was started: its marker file exists")
	}
	if res.Exit == 0 {
		w.t.Error("the guard exited 0 although it started nothing")
	}
}

// ---- a unix socket the test listens on ----------------------------------------------

type gsock struct {
	path string
	n    atomic.Int32
}

// listenAt starts a listener that counts connections. The path must be short enough
// for a socket: the limit is 103 bytes.
func listenAt(t *testing.T, path string) *gsock {
	t.Helper()
	if len(path) > 100 {
		t.Fatalf("socket path of %d bytes is too long for a unix socket", len(path))
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &gsock{path: path}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.n.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return s
}

// waitCount waits until the listener has seen at least n connections, or 2 s pass.
func (s *gsock) waitCount(n int32) int32 {
	for i := 0; i < 40 && s.n.Load() < n; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	return s.n.Load()
}

// rexURL is how REX_SERVER names a socket: a unix:// URL with the path escaped.
func rexURL(path string) string {
	u := url.URL{Path: path}
	return "unix://" + u.EscapedPath()
}

// shortDir makes a folder with a short path for sockets.
func shortDir(t *testing.T, name string) string {
	t.Helper()
	base, err := os.MkdirTemp("", "gs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	d := filepath.Join(base, name)
	must(t, os.MkdirAll(d, 0o700))
	return d
}

// ---- a guarded command that keeps running --------------------------------------------

type gproc struct {
	cmd  *exec.Cmd
	done chan struct{} // closed when the command has ended
	err  error
}

// start runs the command under the guard without waiting for it. Its standard
// streams go nowhere.
func (w *gworld) start(o grun, args ...string) *gproc {
	w.t.Helper()
	o.argv = append([]string{w.script}, args...)
	cmd := exec.Command(o.argv[0], o.argv[1:]...)
	cmd.Dir = w.work
	if o.dir != "" {
		cmd.Dir = o.dir
	}
	cmd.Env = w.environ(o)
	must(w.t, cmd.Start())
	p := &gproc{cmd: cmd, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	w.t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = cmd.Process.Kill() // the test started it, so the test stops it
			<-p.done
		}
	})
	return p
}

// finish waits for the command and returns how it ended.
func (p *gproc) finish(t *testing.T) gres {
	t.Helper()
	select {
	case <-p.done:
		var ee *exec.ExitError
		if p.err != nil && !errors.As(p.err, &ee) {
			t.Fatalf("waiting: %v", p.err)
		}
		res := gres{Exit: p.cmd.ProcessState.ExitCode()}
		if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			res.Sig = ws.Signal()
		}
		return res
	case <-time.After(30 * time.Second):
		t.Fatal("the guarded command did not finish in 30s")
		return gres{}
	}
}

// waitFor waits for a file to appear.
func waitFor(t *testing.T, path string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not appear within %v", filepath.Base(path), limit)
}

// ---- renamex_np ------------------------------------------------------------------------

var (
	helperOnce sync.Once
	helperPath string
	helperErr  error
)

// renameHelper builds testdata/renamehelper once: a program that renames or swaps two
// paths with renamex_np, which the standard tools cannot do.
func renameHelper(t *testing.T) string {
	t.Helper()
	helperOnce.Do(func() {
		helperPath = filepath.Join(scratch, "renamehelper")
		cmd := exec.Command("go", "build", "-trimpath", "-o", helperPath, "./internal/e2e/testdata/renamehelper")
		cmd.Dir = repoRootTB(t)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=darwin")
		if out, err := cmd.CombinedOutput(); err != nil {
			helperErr = errors.New("building the rename helper: " + string(out))
		}
	})
	if helperErr != nil {
		t.Fatal(helperErr)
	}
	return helperPath
}

// relocate moves the folder at rel to <root>/elsewhere/<name> and leaves a symlink in
// its place, so that the stand-ins now live at the symlink's target.
func (w *gworld) relocate(rel, name string) string {
	w.t.Helper()
	elsewhere := filepath.Join(w.root, "elsewhere")
	must(w.t, os.MkdirAll(elsewhere, 0o700))
	oldAbs, newAbs := w.path(rel), filepath.Join(elsewhere, name)
	must(w.t, os.Rename(oldAbs, newAbs))
	must(w.t, os.Symlink(newAbs, oldAbs))
	for i, p := range w.protected {
		if p == oldAbs || strings.HasPrefix(p, oldAbs+string(filepath.Separator)) {
			w.protected[i] = newAbs + strings.TrimPrefix(p, oldAbs)
		}
	}
	w.before = map[string]Tree{}
	w.snapshotState()
	return newAbs
}

// under reports whether rel is prefix or lies inside it.
func (w *gworld) under(rel, prefix string) bool {
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// afterRel is what follows prefix in rel, with its leading slash; "" when they are equal.
func (w *gworld) afterRel(prefix, rel string) string { return strings.TrimPrefix(rel, prefix) }
