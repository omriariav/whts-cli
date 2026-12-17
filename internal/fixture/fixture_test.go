package fixture

import (
	"database/sql"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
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
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE WHERE ZMESSAGEDATE IS NULL"); got != 3 { // one in the first chat, two in the dateless chat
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

// Cases added for the chats/messages review sit after the original chats, so the
// keys other seats' tests may have pinned do not move.
func TestOriginalKeysDoNotMove(t *testing.T) {
	f := Build(t, Standard())
	pk := func(q string, args ...any) int { return query1[int](t, f.MainPath(), q, args...) }
	if got := pk("SELECT Z_PK FROM ZWAMESSAGE WHERE ZTEXT LIKE 'alice-hello-7a21%'"); got != 1 {
		t.Errorf("first message pk = %d", got)
	}
	if got := pk("SELECT Z_PK FROM ZWAMESSAGE WHERE ZTEXT = ?", WALOnlyText); got != 11 {
		t.Errorf("WAL-only message pk = %d", got)
	}
	if got := pk("SELECT Z_PK FROM ZWACHATSESSION WHERE ZCONTACTJID = ?", JIDChannel); got != 10 {
		t.Errorf("channel chat pk = %d", got)
	}
	if got := pk("SELECT Z_PK FROM ZWAMESSAGE WHERE ZTEXT LIKE 'channel-post-5d82%'"); got != 37 {
		t.Errorf("channel message pk = %d", got)
	}
	if got := pk("SELECT min(Z_PK) FROM ZWACHATSESSION WHERE ZCONTACTJID = ?", JIDTwin); got != 11 {
		t.Errorf("first added chat pk = %d", got)
	}
}

func TestReviewCases(t *testing.T) {
	f := Build(t, Standard())
	db := func(q string, args ...any) int { return query1[int](t, f.MainPath(), q, args...) }
	if got := db("SELECT count(*) FROM ZWACHATSESSION WHERE ZCONTACTJID = ?", JIDTwin); got != 2 {
		t.Errorf("chats sharing one jid = %d", got)
	}
	// Caption only in ZTITLE; in both; in ZTEXT only.
	if got := db("SELECT count(*) FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM i ON i.Z_PK = m.ZMEDIAITEM WHERE m.ZTEXT IS NULL AND i.ZTITLE = 'title-only-caption-3a1'"); got != 1 {
		t.Errorf("title-only image = %d", got)
	}
	if got := db("SELECT count(*) FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM i ON i.Z_PK = m.ZMEDIAITEM WHERE m.ZTEXT IS NOT NULL AND i.ZTITLE IS NOT NULL AND m.ZTEXT LIKE 'text-and-title%'"); got != 1 {
		t.Errorf("image with text and title = %d", got)
	}
	if got := db("SELECT count(*) FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM i ON i.Z_PK = m.ZMEDIAITEM WHERE m.ZTEXT LIKE 'text-only-caption%' AND i.ZTITLE IS NULL"); got != 1 {
		t.Errorf("image with text only = %d", got)
	}
	// An @lid group member whose phone has a saved chat, and the reverse.
	if got := db("SELECT count(*) FROM ZWAGROUPMEMBER WHERE ZMEMBERJID = ? AND ZCONTACTNAME IS NULL", JIDFridaLID); got != 1 {
		t.Errorf("lid member = %d", got)
	}
	if got := db("SELECT count(*) FROM ZWACHATSESSION WHERE ZCONTACTJID = ? AND ZPARTNERNAME = 'Frida Example'", JIDFrida); got != 1 {
		t.Errorf("phone chat of the lid member = %d", got)
	}
	if got := db("SELECT count(*) FROM ZWAGROUPMEMBER WHERE ZMEMBERJID = ?", JIDGusPhone); got != 1 {
		t.Errorf("phone member = %d", got)
	}
	if got := db("SELECT count(*) FROM ZWACHATSESSION WHERE ZCONTACTJID = ? AND ZPARTNERNAME = 'Gus Example'", JIDGusLID); got != 1 {
		t.Errorf("lid chat of the phone member = %d", got)
	}
	lid := func(q string, args ...any) int { return query1[int](t, filepath.Join(f.Dir, LIDName), q, args...) }
	if got := lid("SELECT count(*) FROM ZWAZACCOUNT WHERE (ZPHONENUMBER = ? AND ZIDENTIFIER = ?) OR (ZPHONENUMBER = ? AND ZIDENTIFIER = ?)",
		PhoneFrida, JIDFridaLID, PhoneGus, JIDGusLID); got != 2 {
		t.Errorf("lid rows for the two cases = %d", got)
	}
	// Typed text that looks like ids stays plain text.
	for _, text := range []string{"typed-lunch-2f6 lunch@bot", "typed-lid-8a0 meet me@lid tonight"} {
		if got := db("SELECT count(*) FROM ZWAMESSAGE WHERE ZTEXT = ?", text); got != 1 {
			t.Errorf("typed text %q = %d", text, got)
		}
	}
	// A media row on an unknown type, with a MIME-shaped value (kept in ZVCARDSTRING).
	if got := db("SELECT count(*) FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM i ON i.Z_PK = m.ZMEDIAITEM WHERE m.ZMESSAGETYPE = ? AND i.ZVCARDSTRING = 'image/jpeg'", TypeUnknown); got != 1 {
		t.Errorf("unknown type with a MIME type = %d", got)
	}
	// Files for the present ones exist; the pending one does not.
	for rel, want := range map[string]bool{"Media/unknown-5d/clip.bin": true, "Media/unknown-5d/pending.bin": false, "Media/caption-7c/both.jpg": true} {
		if got := exists(filepath.Join(f.MediaRoot(), rel)); got != want {
			t.Errorf("%s exists = %v", rel, got)
		}
	}
}

func TestExportCases(t *testing.T) {
	f := Build(t, Standard())
	for _, c := range ExportCases {
		p := filepath.Join(f.MediaRoot(), filepath.FromSlash(c.Path))
		b, err := os.ReadFile(p)
		if err != nil || string(b) != c.Content {
			t.Errorf("%q: content %q, err %v", c.Path, b, err)
			continue
		}
		st, _ := os.Stat(p)
		want := os.FileMode(0o600)
		if c.Mode != 0 {
			want = c.Mode
		}
		if st.Mode().Perm() != want {
			t.Errorf("%q: mode %v, want %v", c.Path, st.Mode().Perm(), want)
		}
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE m JOIN ZWACHATSESSION c ON c.Z_PK = m.ZCHATSESSION WHERE c.ZCONTACTJID = ?", JIDExport); got != len(ExportCases)+2 {
		t.Errorf("export chat messages = %d", got)
	}
	if got := query1[int](t, f.MainPath(), "SELECT count(*) FROM ZWAMESSAGE m JOIN ZWAMEDIAITEM i ON i.Z_PK = m.ZMEDIAITEM JOIN ZWACHATSESSION c ON c.Z_PK = m.ZCHATSESSION WHERE c.ZCONTACTJID = ? AND i.ZMEDIALOCALPATH IS NULL", JIDExport); got != 1 {
		t.Errorf("rows without a stored path = %d", got)
	}
	// Names that differ only by case or by Unicode normalisation stay distinct in the source.
	for _, p := range []string{"Media/export-1d/caf\u00e9.jpg", "Media/export-1e/cafe\u0301.jpg", "Media/export-1c/PHOTO.JPG", "Media/export-1a/photo.jpg"} {
		if !exists(filepath.Join(f.MediaRoot(), filepath.FromSlash(p))) {
			t.Errorf("%q missing", p)
		}
	}
}

func TestSparseMedia(t *testing.T) {
	spec := Spec{Chats: []Chat{{JID: "12125550190@s.whatsapp.net", Name: "Big File", Messages: []Message{
		{Date: At(0), Type: TypeDocument, Media: &Media{Path: Ptr("Media/big/big.jpg"), Size: 512 << 20, File: FileRegular, SparseSize: 512 << 20}},
	}}}}
	f := Build(t, spec)
	st, err := os.Stat(filepath.Join(f.MediaRoot(), "Media/big/big.jpg"))
	if err != nil || st.Size() != 512<<20 {
		t.Fatalf("size = %v, err %v", st, err)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Blocks*512 > 1<<20 {
		t.Errorf("the file uses %d bytes of disk: it is not sparse", sys.Blocks*512)
	}
}

// What reaches the file is what the spec says: a NUL inside text, bytes that are not
// UTF-8, a BLOB where text is expected, a date no clock produces.
func TestRawValuesAreStoredAsGiven(t *testing.T) {
	jid := "12125550191@s.whatsapp.net"
	spec := Spec{Chats: []Chat{{JID: jid, Name: "Raw Values", Messages: []Message{
		{Text: Ptr("ab\x00cd"), Date: At(0)},
		{Text: Ptr("bad \xff\xfe bytes"), Date: At(time.Minute)},
		{Blob: []byte("blob \x00 text"), Date: At(2 * time.Minute)},
		{Text: Ptr("far"), RawDate: Ptr(3e11)},
		{Text: Ptr("inf"), RawDate: Ptr(math.Inf(1))},
		{Text: Ptr("past"), RawDate: Ptr(-3e11)},
	}}}}
	f := Build(t, spec)
	at := func(i int, expr string) string {
		return query1[string](t, f.MainPath(), "SELECT "+expr+" FROM ZWAMESSAGE WHERE Z_PK = ?", i)
	}
	for _, c := range []struct {
		pk         int
		expr, want string
	}{
		{1, "typeof(ZTEXT)||':'||hex(ZTEXT)", "text:" + hexOf("ab\x00cd")},
		{2, "typeof(ZTEXT)||':'||hex(ZTEXT)", "text:" + hexOf("bad \xff\xfe bytes")},
		{3, "typeof(ZTEXT)||':'||hex(ZTEXT)", "blob:" + hexOf("blob \x00 text")},
		{4, "typeof(ZMESSAGEDATE)||':'||ZMESSAGEDATE", "integer:3" + strings.Repeat("0", 11)},
		{5, "typeof(ZMESSAGEDATE)", "real"},
		{6, "typeof(ZMESSAGEDATE)||':'||ZMESSAGEDATE", "integer:-3" + strings.Repeat("0", 11)},
	} {
		if got := at(c.pk, c.expr); got != c.want {
			t.Errorf("row %d: %s = %q, want %q", c.pk, c.expr, got, c.want)
		}
	}
}

func hexOf(s string) string { return strings.ToUpper(hex.EncodeToString([]byte(s))) }
