package e2e

// Memory of the real binary, measured as the child's peak resident set size. This
// counts everything: the Go heap, SQLite's own page cache, and write buffers. A Go
// heap sample sees only the first.
//
// macOS only (see skipUnlessMeasurable). Measured on macOS arm64 when the limits were set: streaming 200k messages peaks
// at about 27 MB (12 MB for 2k, 25 MB for 20k), so the cost of ten times more data
// is about 2 MB. The limits leave room for the runtime and SQLite moving a little,
// and still fail on any per-row retention or on buffering the output (55 MB).
//
// If the Linux CI numbers differ from these, report them before changing a limit.

import (
	"os/exec"
	"runtime"
	"slices"
	"syscall"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

const (
	mib = 1 << 20

	limitStreamPeak   = 48 * mib // messages, 200k
	limitStreamGrowth = 12 * mib // messages, 200k minus 20k
	limitOtherPeak    = 32 * mib // chats and doctor on the 200k folder

	smallMessages = 20000
	bigMessages   = 200000
)

// peakRSS runs the tool with stdout discarded and returns the peak resident set
// size of the process in bytes. It is the median of three runs.
func (e Env) peakRSS(t testing.TB, args ...string) int64 { return e.peakRSSOf(t, 3, args...) }

// peakRSSOf is peakRSS over the given number of runs (use 1 when a run changes
// what the next one does, like a copy into a folder).
func (e Env) peakRSSOf(t testing.TB, runs int, args ...string) int64 {
	t.Helper()
	var peaks []int64
	for range runs {
		cmd := exec.Command(binary(t), args...)
		cmd.Dir, cmd.Env = e.Work, e.environ() // stdout and stderr go to /dev/null
		if err := cmd.Run(); err != nil {
			t.Fatalf("whts %v: %v", args[len(args)-1:], err)
		}
		ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
		if !ok {
			t.Skip("no resource usage on this platform")
		}
		peaks = append(peaks, ru.Maxrss) // bytes on macOS
	}
	slices.Sort(peaks)
	e.assertNoSnapshots(t)
	return peaks[len(peaks)/2]
}

// skipUnlessMeasurable skips the memory tests anywhere but macOS, and with -short.
//
// whts is a macOS tool, and the numbers are only trustworthy there. On Linux the
// child's ru_maxrss starts from the peak of the process that forked it, so every
// run reported the peak of the test binary (649 MiB after building the 200k folder
// under the race detector) whatever the tool did. The limits are not raised for
// that: the tests are skipped, and macOS CI runs them.
func skipUnlessMeasurable(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("memory is measured on macOS only: on " + runtime.GOOS + " a child's peak RSS includes its parent's")
	}
	if testing.Short() {
		t.Skip("200k-message memory run skipped with -short")
	}
}

// The measurement must see the child, not the test: a small command and a large
// one cannot report the same peak, and the test process must not be the answer.
func TestMemoryMeasuresTheChildNotTheTest(t *testing.T) {
	skipUnlessMeasurable(t)
	big := sharedLarge(t, bigMessages)
	env := newEnv(t)
	doctor := env.peakRSS(t, "--db-dir", big.Dir, "doctor")
	messages := env.peakRSS(t, "--db-dir", big.Dir, "messages", fixture.LargeJID)
	t.Logf("doctor %.1f MiB, messages %.1f MiB", float64(doctor)/mib, float64(messages)/mib)
	if doctor == messages || doctor >= messages {
		t.Errorf("doctor and messages report %d and %d bytes: the number is not the tool's", doctor, messages)
	}
}

func TestMemoryOfStreamingMessages(t *testing.T) {
	skipUnlessMeasurable(t)
	small, big := sharedLarge(t, smallMessages), sharedLarge(t, bigMessages)
	for _, format := range []string{"json", "jsonl", "text"} {
		t.Run(format, func(t *testing.T) {
			env := newEnv(t)
			run := func(f *fixture.Fixture) int64 {
				return env.peakRSS(t, "--format", format, "--db-dir", f.Dir, "messages", fixture.LargeJID)
			}
			p20, p200 := run(small), run(big)
			t.Logf("%s: peak RSS %.1f MiB at 20k messages, %.1f MiB at 200k (+%.1f MiB)",
				format, float64(p20)/mib, float64(p200)/mib, float64(p200-p20)/mib)
			if p200 > limitStreamPeak {
				t.Errorf("200k messages peak at %.1f MiB, limit %d MiB: is the output or the rows being kept in memory?", float64(p200)/mib, limitStreamPeak/mib)
			}
			if p200-p20 > limitStreamGrowth {
				t.Errorf("ten times more messages cost %.1f MiB more, limit %d MiB: memory grows with the chat", float64(p200-p20)/mib, limitStreamGrowth/mib)
			}
		})
	}
}

func TestMemoryOfChatsAndDoctor(t *testing.T) {
	skipUnlessMeasurable(t)
	big := sharedLarge(t, bigMessages)
	env := newEnv(t)
	for _, cmd := range [][]string{{"chats"}, {"doctor"}} {
		peak := env.peakRSS(t, append([]string{"--db-dir", big.Dir}, cmd...)...)
		t.Logf("%s on 200k messages: peak RSS %.1f MiB", cmd[0], float64(peak)/mib)
		if peak > limitOtherPeak {
			t.Errorf("%s peaks at %.1f MiB, limit %d MiB", cmd[0], float64(peak)/mib, limitOtherPeak/mib)
		}
	}
}
