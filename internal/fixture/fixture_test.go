package fixture

import (
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func query1[T any](t *testing.T, path, q string, args ...any) T {
	t.Helper()
	db, err := sql.Open("sqlite", DSN(path, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v T
	if err := db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestStandardBuilds(t *testing.T) {
	f := Build(t, Standard())
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWACHATSESSION"); got != len(f.Spec.Chats) {
		t.Fatalf("chats = %d", got)
	}
	want := 0
	for _, c := range f.Spec.Chats {
		want += len(c.Messages)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE"); got != want {
		t.Fatalf("messages = %d, want %d", got, want)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE WHERE ZMESSAGEDATE IS NULL"); got != 1 {
		t.Fatalf("NULL dates = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT IS NULL"); got < 2 {
		t.Fatalf("NULL texts = %d", got)
	}
	// 2024-03-01T09:00:00Z in Core Data seconds.
	if got := query1[float64](t, f.MainPath(), "SELECT ZMESSAGEDATE FROM ZWAMESSAGE WHERE Z_PK = 1"); got != 1709283600-CoreDataEpochOffset {
		t.Fatalf("date = %v", got)
	}
}

func TestCleanCloseHasNoWAL(t *testing.T) {
	f := Build(t, Standard())
	for _, s := range []string{"-wal", "-shm"} {
		if exists(f.MainPath() + s) {
			t.Fatalf("%s present after a clean close", s)
		}
	}
	// WALOnly is ignored: the row is in the main file.
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT = ?", WALOnlyText); got != 1 {
		t.Fatalf("wal-only text rows = %d", got)
	}
}

func TestUncheckpointedWAL(t *testing.T) {
	s := Standard()
	s.WAL = WALUncheckpointed
	f := Build(t, s)
	if fileSize(t, f.MainPath()+"-wal") == 0 || !exists(f.MainPath()+"-shm") {
		t.Fatal("expected a non-empty -wal and a -shm")
	}
	// Reading only the main file (as a copy that forgot the WAL would) misses the row;
	// copying the trio finds it.
	only := filepath.Join(t.TempDir(), MainName)
	copyFile(t, f.MainPath(), only)
	if got := query1[int](t, only, "SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT = ?", WALOnlyText); got != 0 {
		t.Fatalf("main file alone already has the WAL-only row (%d): the checkpoint did not hold", got)
	}
	trio := t.TempDir()
	for _, suf := range []string{"", "-wal", "-shm"} {
		copyFile(t, f.MainPath()+suf, filepath.Join(trio, MainName+suf))
	}
	if got := query1[int](t, filepath.Join(trio, MainName), "SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT = ?", WALOnlyText); got != 1 {
		t.Fatalf("trio copy misses the WAL-only row (%d)", got)
	}
}

func TestWALModeNeedsWALOnlyRows(t *testing.T) {
	// Guarded by t.Fatalf inside Build; check the precondition on the catalog instead.
	n := 0
	for _, c := range Standard().Chats {
		for _, m := range c.Messages {
			if m.WALOnly {
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("Standard has no WALOnly message")
	}
}

func TestOmittedTablesAndColumns(t *testing.T) {
	s := Standard().WithoutTable(TMedia, TMember, TPushName, TMetadata).
		WithoutColumn(TMessage, "ZMESSAGETYPE").WithoutColumn(TMessage, "ZSTANZAID")
	f := Build(t, s)
	for _, tb := range []string{TMedia, TMember, TPushName, TMetadata} {
		if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM sqlite_master WHERE name = ?", tb); got != 0 {
			t.Fatalf("%s should be absent", tb)
		}
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM pragma_table_info('ZWAMESSAGE') WHERE name IN ('ZMESSAGETYPE','ZSTANZAID')"); got != 0 {
		t.Fatal("omitted columns present")
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM pragma_table_info('ZWAMESSAGE') WHERE name = 'ZTEXT'"); got != 1 {
		t.Fatal("other columns missing")
	}
}

func TestMissingRequiredTable(t *testing.T) {
	f := Build(t, Standard().WithoutTable(TMessage))
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM sqlite_master WHERE name = 'ZWAMESSAGE'"); got != 0 {
		t.Fatal("required table should be absent")
	}
}

func TestLIDModes(t *testing.T) {
	cases := map[LIDMode]bool{LIDNone: false, LIDPresent: true, LIDMalformed: true, LIDNoTable: true, LIDBadSchema: true}
	for mode, wantFile := range cases {
		s := Standard()
		s.LID = mode
		f := Build(t, s)
		if got := exists(filepath.Join(f.Dir, LIDName)); got != wantFile {
			t.Fatalf("mode %d: file present = %v", mode, got)
		}
	}
	s := Standard()
	f := Build(t, s)
	if got := query1[int](t, filepath.Join(f.Dir, LIDName), "SELECT count(*) FROM ZWAZACCOUNT"); got != len(s.LIDRows) {
		t.Fatalf("lid rows = %d", got)
	}
	s.LID = LIDMalformed
	f = Build(t, s)
	b, _ := os.ReadFile(filepath.Join(f.Dir, LIDName))
	if strings.HasPrefix(string(b), "SQLite format 3") {
		t.Fatal("malformed LID.sqlite has a valid header")
	}
}

func TestMediaOnDisk(t *testing.T) {
	f := Build(t, Standard())
	root := f.MediaRoot()
	// kind returns the file type bits of a path (0 for a regular file) and whether it exists.
	kind := func(rel string) (os.FileMode, bool) {
		st, err := os.Lstat(filepath.Join(root, rel))
		if err != nil {
			return 0, false
		}
		return st.Mode().Type(), true
	}
	if m, ok := kind("Media/alice-9c4/photo-one.jpg"); !ok || m != 0 {
		t.Fatal("present media is not a regular file")
	}
	if _, ok := kind("Media/alice-9c4/photo-pending.jpg"); ok {
		t.Fatal("pending media exists on disk")
	}
	if m, ok := kind("Media/mallory-3b/link-out.jpg"); !ok || m&os.ModeSymlink == 0 {
		t.Fatal("symlink missing")
	}
	if target, _ := os.Readlink(filepath.Join(root, "Media/mallory-3b/link-out.jpg")); target != f.OutsideFile() {
		t.Fatal("symlink does not leave the folder")
	}
	if m, ok := kind("Media/mallory-3b/folder.jpg"); !ok || !m.IsDir() {
		t.Fatal("directory missing")
	}
	if m, ok := kind("Media/mallory-3b/pipe.jpg"); !ok || m&os.ModeNamedPipe == 0 {
		t.Fatal("fifo missing")
	}
	if m, ok := kind("Media/mallory-3b/dots..ok.jpg"); !ok || m != 0 {
		t.Fatal("dotted name is not a regular file")
	}
	// Hostile paths are stored as written, but nothing is created for them.
	db, err := sql.Open("sqlite", DSN(f.MainPath(), "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT ZMEDIALOCALPATH FROM ZWAMEDIAITEM WHERE ZMEDIALOCALPATH IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		got[p] = true
	}
	for _, want := range []string{f.OutsideFile(), "../../outside/secret.txt", "Media/../ChatStorage.sqlite", "Media/mallory-3b/nul\x00.jpg", ""} {
		if !got[want] {
			t.Errorf("hostile path %q not stored", want)
		}
	}
	if got[OutsideToken] {
		t.Error("outside token was not substituted")
	}
	if b, _ := os.ReadFile(f.OutsideFile()); string(b) != OutsideSecret {
		t.Fatal("outside file changed")
	}
	if exists(filepath.Join(f.Dir, "..", "secret.txt")) {
		t.Fatal("something was written next to the source folder")
	}
}

var fictionalPhone = regexp.MustCompile(`^1212555(01[0-9]{2})$`)

func TestPhoneNumbersAreFictional(t *testing.T) {
	re := regexp.MustCompile(`[0-9]{10,11}@s\.whatsapp\.net`)
	var jids []string
	add := func(s string) { jids = append(jids, re.FindAllString(s, -1)...) }
	s := Standard()
	for _, v := range s.Secrets() {
		add(v)
	}
	if len(jids) == 0 {
		t.Fatal("no phone JIDs found")
	}
	for _, j := range jids {
		if !fictionalPhone.MatchString(strings.TrimSuffix(j, "@s.whatsapp.net")) {
			t.Fatalf("%q is outside the fictional range", j)
		}
	}
	for _, r := range s.LIDRows[:1] {
		if !fictionalPhone.MatchString(r.Phone) {
			t.Fatalf("%q is outside the fictional range", r.Phone)
		}
	}
}

func TestSecretsCoverHostileAndText(t *testing.T) {
	f := Build(t, Standard())
	sec := strings.Join(f.Secrets(), "\n")
	for _, want := range []string{"Alice Example", JIDAlice, "12125550101", "alice-hello-7a21", "photo-one.jpg", "Bobby Pushname", OutsideSecret, f.OutsideFile(), "nul.jpg"} {
		if !strings.Contains(sec, want) {
			t.Errorf("secret %q missing", want)
		}
	}
}

func TestLarge(t *testing.T) {
	n := 5000
	f := Build(t, Large(n))
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE"); got != n {
		t.Fatalf("messages = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMEDIAITEM"); got != n/50 {
		t.Fatalf("media rows = %d", got)
	}
}

func TestLiveRestartWAL(t *testing.T) {
	l := OpenLive(t, Standard())
	start := l.WAL()
	if start.Size == 0 {
		t.Fatal("empty -wal")
	}
	l.Append(t, 3)
	if l.WAL().Size <= start.Size {
		t.Fatal("Append did not grow the -wal")
	}
	before, after := l.RestartWAL(t)
	if after.Size < before.Size {
		t.Fatalf("size shrank: %d -> %d", before.Size, after.Size)
	}
	if before.Salt1 == after.Salt1 && before.Salt2 == after.Salt2 {
		t.Fatal("salts unchanged")
	}
	if got := query1[int](t, l.MainPath(), "SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT LIKE 'live-append-%'"); got < 4 {
		t.Fatalf("appended rows visible = %d", got)
	}
}

// Directory names with characters that mean something in a URI must not move or
// split the database, and Build must leave nothing outside the folder it was given.
func TestOddDirectoryNames(t *testing.T) {
	names := []string{"hash#01", "q?x=1", "100%25 done", "sp ace", "ünï-שלום", "a&b;c", "x#y?z%w"}
	for _, kind := range []string{"static", "wal", "live"} {
		for _, name := range names {
			t.Run(kind+"/"+name, func(t *testing.T) {
				parent := t.TempDir()
				root := filepath.Join(parent, name)
				s := Standard()
				var f *Fixture
				switch kind {
				case "static":
					f = BuildIn(t, root, s)
				case "wal":
					s.WAL = WALUncheckpointed
					f = BuildIn(t, root, s)
				case "live":
					f = OpenLiveIn(t, root, s).Fixture
				}
				if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWACHATSESSION"); got != len(s.Chats) {
					t.Fatalf("chats = %d", got)
				}
				entries, err := os.ReadDir(parent)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 || entries[0].Name() != name {
					t.Fatalf("parent holds %d entries, want only %q: %v", len(entries), name, entries)
				}
				var inside []string
				entries, _ = os.ReadDir(root)
				for _, e := range entries {
					inside = append(inside, e.Name())
				}
				if strings.Join(inside, ",") != "outside,source" {
					t.Fatalf("folder holds %v, want outside and source only", inside)
				}
				entries, _ = os.ReadDir(f.Dir)
				for _, e := range entries {
					switch e.Name() {
					case MainName, MainName + "-wal", MainName + "-shm", LIDName, MediaDir:
					default:
						t.Fatalf("stray file in the source folder: %s", e.Name())
					}
				}
			})
		}
	}
}

// Go names a repeated subtest "TestX#01"; t.TempDir() then contains a "#".
func TestRepeatedSubtestNamesWork(t *testing.T) {
	for i := 0; i < 3; i++ {
		t.Run("same", func(t *testing.T) {
			if !strings.Contains(t.Name(), "#") && i > 0 {
				t.Fatalf("expected a # in %q", t.Name())
			}
			f := Build(t, Standard())
			if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWACHATSESSION"); got == 0 {
				t.Fatal("no chats")
			}
		})
	}
}

// The full-size run for streaming and memory tests; CI runs it, the quick loop
// (go test -short) skips it.
func TestLargeFull(t *testing.T) {
	if testing.Short() {
		t.Skip("200k-row fixture skipped with -short")
	}
	n := 200_000
	start := time.Now()
	f := Build(t, Large(n))
	t.Logf("built %d messages in %s", n, time.Since(start).Round(time.Millisecond))
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE"); got != n {
		t.Fatalf("messages = %d", got)
	}
}

func TestNullJIDAndChannelChats(t *testing.T) {
	f := Build(t, Standard())
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWACHATSESSION WHERE ZCONTACTJID IS NULL"); got != 1 {
		t.Fatalf("chats without a jid = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE m JOIN ZWACHATSESSION c ON c.Z_PK = m.ZCHATSESSION WHERE c.ZCONTACTJID IS NULL"); got != 1 {
		t.Fatalf("messages in the jid-less chat = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWACHATSESSION WHERE ZCONTACTJID LIKE '%@newsletter'"); got != 1 {
		t.Fatalf("channel chats = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT ZSESSIONTYPE FROM ZWACHATSESSION WHERE ZCONTACTJID = ?", JIDChannel); got != SessionChannel {
		t.Fatalf("channel session type = %d", got)
	}
}
