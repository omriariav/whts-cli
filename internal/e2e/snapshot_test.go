package e2e

// No private database copy may be left behind: after a normal exit, a reader that
// closes stdout early (`whts ... | head`), SIGINT, SIGTERM and SIGHUP. After
// SIGKILL a copy may remain; the next run removes it once it is past the grace
// period, and leaves a fresh one (it may belong to a run in progress) and anything
// that is not ours alone.
//
// The command under test streams a large chat. The test reads the first bytes and
// then stops reading, so the tool fills the pipe and blocks mid-stream with its
// copy in TMPDIR: the state in which an interruption matters.

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

// sharedLarge builds a chat of n messages once per test run and returns it; the
// snapshot and memory tests share these folders.
func sharedLarge(t testing.TB, n int) *fixture.Fixture {
	t.Helper()
	largeMu.Lock()
	defer largeMu.Unlock()
	if f, ok := largeByN[n]; ok {
		return f
	}
	f := fixture.BuildIn(t, filepath.Join(scratch, "large-"+strconv.Itoa(n)), fixture.Large(n))
	largeByN[n] = f
	return f
}

var (
	largeMu  sync.Mutex
	largeByN = map[int]*fixture.Fixture{}
)

const largeMessages = 20000 // about 5 MB of JSON: far more than a pipe holds

// proc is a running tool whose stdout the test controls.
type proc struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	stderr bytes.Buffer
	done   chan struct{}
}

func (e Env) start(t testing.TB, args ...string) *proc {
	t.Helper()
	cmd := exec.Command(binary(t), args...)
	cmd.Dir, cmd.Env = e.Work, e.environ()
	p := &proc{cmd: cmd, done: make(chan struct{})}
	cmd.Stderr = &p.stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.stdout = out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return p
}

// waitExit waits for the process (after the caller has stopped it) and returns
// its exit code. StdoutPipe's Wait closes the pipe, so call it after reading.
func (p *proc) waitExit(t testing.TB, within time.Duration) int {
	t.Helper()
	go func() {
		_ = p.cmd.Wait()
		close(p.done)
	}()
	select {
	case <-p.done:
	case <-time.After(within):
		_ = p.cmd.Process.Kill()
		t.Fatalf("whts did not exit within %s", within)
	}
	return p.cmd.ProcessState.ExitCode()
}

// firstBytes reads until n bytes have arrived: the tool has its copy and is streaming.
func (p *proc) firstBytes(t testing.TB, n int) {
	t.Helper()
	buf := make([]byte, n)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got := make(chan error, 1)
	go func() { _, err := io.ReadFull(p.stdout, buf); got <- err }()
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("no output from the tool (stderr %q): %v", p.stderr.String(), err)
		}
	case <-ctx.Done():
		t.Fatal("no output from the tool within 30s")
	}
}

func snapshots(e Env) []string {
	m, _ := filepath.Glob(filepath.Join(e.Tmp, "whts-snapshot-*"))
	return m
}

// stream starts `whts messages <large chat>` and returns once it is mid-stream.
func stream(t *testing.T) (Env, *fixture.Fixture, *proc, Tree) {
	t.Helper()
	f := sharedLarge(t, largeMessages)
	env := newEnv(t)
	before := Record(t, f.Dir)
	p := env.start(t, "--db-dir", f.Dir, "messages", fixture.LargeJID)
	p.firstBytes(t, 256)
	if n := len(snapshots(env)); n != 1 {
		t.Fatalf("while streaming, %d private copies in TMPDIR, want exactly 1", n)
	}
	return env, f, p, before
}

// finish applies what must hold after every kind of ending.
func finish(t *testing.T, env Env, f *fixture.Fixture, p *proc, before Tree) {
	t.Helper()
	AssertSame(t, f.Dir, before)
	env.assertQuiet(t)
	AssertNoLeak(t, f.Secrets(), "stderr", p.stderr.String())
}

func TestNoSnapshotLeftAfterNormalExit(t *testing.T) {
	env, f, p, before := stream(t)
	n, err := io.Copy(io.Discard, p.stdout)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1<<20 {
		t.Fatalf("only %d more bytes: the chat is too small to block the tool on a full pipe", n)
	}
	if code := p.waitExit(t, 30*time.Second); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, p.stderr.String())
	}
	finish(t, env, f, p, before)
}

// `whts messages <chat> | head`: the reader goes away; the tool stops quietly, exit 0.
func TestNoSnapshotLeftWhenStdoutClosesEarly(t *testing.T) {
	env, f, p, before := stream(t)
	_ = p.stdout.Close()
	if code := p.waitExit(t, 30*time.Second); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, p.stderr.String())
	}
	if p.stderr.Len() != 0 {
		t.Errorf("a closed pipe is not an error, but stderr is %q", p.stderr.String())
	}
	finish(t, env, f, p, before)
}

func TestNoSnapshotLeftAfterSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			env, f, p, before := stream(t)
			if err := p.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			// A consumer keeps reading after the signal; a tool blocked in a write
			// can only notice it once the pipe moves.
			go func() { _, _ = io.Copy(io.Discard, p.stdout) }()
			if code := p.waitExit(t, 30*time.Second); code != 130 {
				t.Fatalf("exit %d, want 130 (interrupted)", code)
			}
			finish(t, env, f, p, before)
		})
	}
}

// After SIGKILL nothing can clean up. The next run must remove the copy once it is
// past the grace period, but not before, and not anything else in TMPDIR.
func TestStaleSnapshotAfterKillIsRemovedByNextRun(t *testing.T) {
	env, f, p, before := stream(t)
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, p.stdout)
	p.waitExit(t, 30*time.Second)
	left := snapshots(env)
	if len(left) != 1 {
		t.Skipf("SIGKILL left %d copies: nothing stale to sweep", len(left))
	}
	stale := left[0]

	// Things the sweep must leave alone.
	other := filepath.Join(env.Tmp, "other-tools-cache")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}

	// 1. A fresh copy may belong to a run in progress: still there after another run.
	if res := env.run(t, "--db-dir", f.Dir, "doctor"); res.Exit != 0 {
		t.Fatalf("doctor exit %d, stderr %q", res.Exit, res.Stderr)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("a fresh private copy was removed inside the grace period: %v", err)
	}

	// 2. Past the grace period (mtime set back) the next run removes it.
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if res := env.run(t, "--db-dir", f.Dir, "doctor"); res.Exit != 0 {
		t.Fatalf("doctor exit %d, stderr %q", res.Exit, res.Stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the stale private copy was not removed by the next run (stat error: %v)", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("the sweep removed an unrelated directory: %v", err)
	}
	AssertSame(t, f.Dir, before)
	AssertNoLeak(t, f.Secrets(), "stderr", p.stderr.String())
}
