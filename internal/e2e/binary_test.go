package e2e

// Helpers for tests that run the built `whts` binary. The binary is built once
// per test run. Every run gets a private HOME, TMPDIR and working directory, so a
// test that forgets --db-dir cannot reach the real WhatsApp folder, and anything
// the tool writes outside the places it may write is noticed.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
	// scratch holds fixtures shared by several tests; removed in TestMain.
	scratch string
)

func TestMain(m *testing.M) {
	var err error
	if scratch, err = os.MkdirTemp("", "whts-e2e-"); err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	m.Run() // the test binary exits with its result when TestMain returns
}

// binary builds ./cmd/whts once and returns its path. A missing or broken command
// fails the test: a silent skip would hide missing coverage.
func binary(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() {
		root := repoRootTB(t)
		if _, err := os.Stat(filepath.Join(root, "cmd", "whts")); err != nil {
			buildErr = errors.New("cmd/whts does not exist yet: rebase on the skeleton branch")
			return
		}
		buildPath = filepath.Join(scratch, "whts")
		cmd := exec.Command("go", "build", "-trimpath", "-o", buildPath, "./cmd/whts")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = errors.New("go build ./cmd/whts failed: " + string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return buildPath
}

func repoRootTB(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// Env is the private world one run of the tool lives in.
type Env struct {
	TZ   string // time zone for local dates and text output
	Home string // $HOME: must stay empty
	Tmp  string // $TMPDIR: snapshots go here and must be gone afterwards
	Work string // working directory: must stay empty
}

func newEnv(t testing.TB) Env {
	t.Helper()
	root := t.TempDir()
	e := Env{TZ: "UTC", Home: filepath.Join(root, "home"), Tmp: filepath.Join(root, "tmp"), Work: filepath.Join(root, "work")}
	for _, d := range []string{e.Home, e.Tmp, e.Work} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e Env) environ() []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=" + e.Home, "TMPDIR=" + e.Tmp, "TZ=" + e.TZ, "LANG=en_US.UTF-8"}
}

// Result is what a finished run left behind.
type Result struct {
	Stdout, Stderr string
	Exit           int
}

// run starts the tool and waits for it (60 s at most).
func (e Env) run(t testing.TB, args ...string) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary(t), args...)
	cmd.Dir, cmd.Env = e.Work, e.environ()
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
	default:
		t.Fatalf("running whts: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatalf("whts did not finish in 60s: args %v", args)
	}
	return Result{Stdout: so.String(), Stderr: se.String(), Exit: cmd.ProcessState.ExitCode()}
}

// assertQuiet fails if the run left anything in HOME or the working directory, or
// a private copy in TMPDIR.
func (e Env) assertQuiet(t testing.TB) {
	t.Helper()
	for name, dir := range map[string]string{"HOME": e.Home, "working directory": e.Work} {
		if tr := Record(t, dir); len(tr) != 1 { // only "." itself
			t.Fatalf("the tool wrote into %s: %s", name, tr)
		}
	}
	e.assertNoSnapshots(t)
}

// assertNoSnapshots fails if a private database copy is left in TMPDIR.
func (e Env) assertNoSnapshots(t testing.TB) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(e.Tmp, "whts-snapshot-*"))
	if len(left) > 0 {
		t.Fatalf("%d private database copies left in TMPDIR", len(left))
	}
}
