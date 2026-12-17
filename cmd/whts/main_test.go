//go:build unix

package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests build the real binary (with the test-only __stream command)
// and check that it cleans up and exits as documented when its reader goes
// away or a signal arrives. __stream creates a private directory under
// --db-dir and must remove it on the way out, like the database snapshot.

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "whts-bin-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "whts")
	gobin, err := exec.LookPath("go")
	if err != nil {
		panic("go not on PATH: " + err.Error())
	}
	build := exec.Command(gobin, "build", "-tags", "whtstest", "-o", bin, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		panic("building whts: " + err.Error())
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func start(t *testing.T, args ...string) (cmd *exec.Cmd, stdout *os.File, stderr *bytes.Buffer, dbDir string) {
	t.Helper()
	dbDir = t.TempDir()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr = &bytes.Buffer{}
	cmd = exec.Command(bin, append(append([]string{}, args...), "--db-dir", dbDir, "__stream")...)
	cmd.Stdout = w
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = w.Close() // the child holds the only write end now
	return cmd, r, stderr, dbDir
}

func readLines(t *testing.T, r io.Reader, n int) {
	t.Helper()
	br := bufio.NewReader(r)
	for i := 0; i < n; i++ {
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatalf("reading line %d: %v", i, err)
		}
	}
}

func wait(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				t.Fatalf("killed by signal %v: cleanup did not run", ws.Signal())
			}
			return ee.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("whts did not exit")
		return -1
	}
}

func assertCleanedUp(t *testing.T, dbDir string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dbDir, "snapshot-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("private directory left behind: %d entries", len(left))
	}
}

func TestClosedPipeExitsZeroAndCleansUp(t *testing.T) {
	for _, format := range []string{"json", "jsonl", "text"} {
		t.Run(format, func(t *testing.T) {
			cmd, stdout, stderr, dbDir := start(t, "--format", format)
			readLines(t, stdout, 3)
			_ = stdout.Close() // like head(1) exiting
			if code := wait(t, cmd); code != 0 {
				t.Errorf("exit %d, want 0", code)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr not empty: %q", stderr.String())
			}
			assertCleanedUp(t, dbDir)
		})
	}
}

func TestSignalsExit130AndCleanUp(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			cmd, stdout, stderr, dbDir := start(t, "--format", "jsonl")
			readLines(t, stdout, 3)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			// Keep reading so a blocked write can return and see the signal.
			_, _ = io.Copy(io.Discard, stdout)
			if code := wait(t, cmd); code != 130 {
				t.Errorf("exit %d, want 130", code)
			}
			if !strings.Contains(stderr.String(), `"code":"interrupted"`) {
				t.Errorf("stderr %q", stderr.String())
			}
			assertCleanedUp(t, dbDir)
		})
	}
}

func TestStreamCompletes(t *testing.T) {
	dbDir := t.TempDir()
	out, err := exec.Command(bin, "--db-dir", dbDir, "__stream", "--max", "2").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(out, []byte(`],"count":2,"truncated":false,"complete":true}`+"\n")) {
		t.Errorf("unexpected output:\n%s", out)
	}
	assertCleanedUp(t, dbDir)
}
