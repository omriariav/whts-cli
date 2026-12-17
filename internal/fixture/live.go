package fixture

import (
	"encoding/binary"
	"fmt"
	"os"
	"testing"
)

// Live is a folder whose database stays open, the way the app leaves it while
// running: the -wal and -shm files are in use and keep changing. It exists to
// build snapshot races: a copy that starts before RestartWAL and ends after it
// sees a -wal with different salts.
type Live struct {
	*Fixture
	w *writer
}

// WALState describes the -wal file at one moment.
type WALState struct {
	Size  int64
	Salt1 uint32
	Salt2 uint32
}

// OpenLive builds spec (forced to WALUncheckpointed) directly in a new folder and
// keeps the connection open until the test ends. Closing it at cleanup rewrites
// the files, so do not assert on the source folder after the test body.
func OpenLive(t testing.TB, spec Spec) *Live {
	t.Helper()
	return OpenLiveIn(t, t.TempDir(), spec)
}

// OpenLiveIn is OpenLive with the parent directory chosen by the caller.
func OpenLiveIn(t testing.TB, parent string, spec Spec) *Live {
	t.Helper()
	spec.WAL = WALUncheckpointed
	f := newFolder(t, parent, spec)
	w := openWriter(t, f.MainPath(), spec)
	w.outside = f.OutsideFile()
	w.populate(t)
	t.Cleanup(func() { _ = w.db.Close() })
	f.writeLID(t)
	f.writeMedia(t)
	l := &Live{Fixture: f, w: w}
	if l.WAL().Size == 0 {
		t.Fatal("fixture: live folder has an empty -wal; the spec needs a WALOnly message")
	}
	return l
}

// WAL reads the -wal file's size and header salts.
func (l *Live) WAL() WALState {
	b, err := os.ReadFile(l.MainPath() + "-wal")
	if err != nil || len(b) < 32 {
		size := int64(0)
		if err == nil {
			size = int64(len(b))
		}
		return WALState{Size: size}
	}
	return WALState{Size: int64(len(b)), Salt1: binary.BigEndian.Uint32(b[16:]), Salt2: binary.BigEndian.Uint32(b[20:])}
}

// Append writes n more messages to the first chat; the -wal grows.
func (l *Live) Append(t testing.TB, n int) {
	t.Helper()
	l.w.begin(t)
	l.appendRows(t, n)
	l.w.commit(t)
}

func (l *Live) appendRows(t testing.TB, n int) {
	chat := l.Spec.Chats[0]
	for i := 0; i < n; i++ {
		m := Message{Text: Ptr(fmt.Sprintf("live-append-%06d-%s", l.w.nextMsg, "padding padding padding padding")),
			Date: At(0), Sender: chat.JID}
		l.w.insertMessage(t, 1, chat, m, l.w.nextMsg)
		l.w.nextMsg++
	}
}

// RestartWAL checkpoints and truncates the -wal, then writes until it is at
// least as large as it was: the same file name and an equal or larger size, but
// new salts. A reader that only compares sizes cannot tell it from before. It
// returns the state before and after.
func (l *Live) RestartWAL(t testing.TB) (before, after WALState) {
	t.Helper()
	before = l.WAL()
	l.w.exec(t, "PRAGMA wal_checkpoint(TRUNCATE)")
	for i := 0; ; i++ {
		l.Append(t, 1)
		if after = l.WAL(); after.Size >= before.Size {
			break
		}
		if i > 10000 {
			t.Fatal("fixture: could not regrow the -wal")
		}
	}
	if after.Salt1 == before.Salt1 && after.Salt2 == before.Salt2 {
		t.Fatal("fixture: the -wal was restarted but its salts did not change")
	}
	return before, after
}
