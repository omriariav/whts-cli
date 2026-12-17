package store

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
)

func liveHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// Keep the generated input out of the measurement. Sample live Go heap at
// the first callback too: a reader that buffered every row before emitting
// would already be over the limit there.
func TestLargeStream(t *testing.T) {
	if testing.Short() {
		t.Skip("large generated chat")
	}
	const total = 200000
	dir := fixture.Build(t, fixture.Large(total)).Dir
	tempRoot(t)
	before := e2e.Record(t, dir)
	err := With(t.Context(), dir, func(s *Store) error {
		for _, max := range []int{0, 150000, 3} {
			want := max
			if want == 0 {
				want = total
			}
			base := liveHeap()
			peak := base
			n := 0
			truncated, err := s.Messages(t.Context(), "pk:1", MessageFilter{Max: max}, func(m Message) error {
				n++
				if m.ID != strconv.Itoa(total-want+n) {
					t.Fatalf("out of order at row %d", n)
				}
				if n == 1 || n%50000 == 0 || n == want {
					if used := liveHeap(); used > peak {
						peak = used
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			if n != want || truncated != (want < total) {
				t.Fatalf("max %d: %d rows, truncated=%v", max, n, truncated)
			}
			t.Logf("max %d: %d rows, sampled live Go heap growth %d bytes", max, n, peak-base)
			if peak-base > 16<<20 {
				t.Fatal("stream retained more than 16 MiB")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e2e.AssertSame(t, dir, before)
}
