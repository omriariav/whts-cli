package fixture

import (
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, registers "sqlite"
)

// OutsideSecret is the content of the file outside the source folder that hostile
// media paths point at. No command may ever copy or print it.
const OutsideSecret = "outside-secret-marker-9f31c2 must never be read or copied"

// OutsideToken in a media path is replaced with Fixture.OutsideFile().
const OutsideToken = "{OUTSIDE}"

// Fixture is a built folder.
type Fixture struct {
	// Dir is the WhatsApp-like source folder (what --db-dir points at).
	Dir string
	// OutsideDir is a sibling of Dir that nothing may touch or copy from.
	OutsideDir string
	Spec       Spec
}

// MainPath is the path of ChatStorage.sqlite.
func (f *Fixture) MainPath() string { return filepath.Join(f.Dir, MainName) }

// OutsideFile is the absolute path of the file hostile media paths aim at.
func (f *Fixture) OutsideFile() string { return filepath.Join(f.OutsideDir, "secret.txt") }

// MediaRoot is <Dir>/Message.
func (f *Fixture) MediaRoot() string { return filepath.Join(f.Dir, MediaDir) }

// Build writes spec into a fresh folder under the test's temp dir.
func Build(t testing.TB, spec Spec) *Fixture {
	t.Helper()
	return BuildIn(t, t.TempDir(), spec)
}

// BuildIn is Build with the parent directory chosen by the caller. It creates
// <parent>/source and <parent>/outside and touches nothing else.
func BuildIn(t testing.TB, parent string, spec Spec) *Fixture {
	t.Helper()
	f := newFolder(t, parent, spec)

	scratch := filepath.Join(filepath.Dir(f.Dir), "scratch")
	must(t, os.MkdirAll(scratch, 0o700))
	w := openWriter(t, filepath.Join(scratch, MainName), spec)
	w.outside = f.OutsideFile()
	w.populate(t)
	// Copy while the connection is still open: closing the last connection would
	// checkpoint and remove the -wal file, which is exactly what WALClean wants.
	if spec.WAL == WALUncheckpointed {
		walSize := fileSize(t, filepath.Join(scratch, MainName+"-wal"))
		if walSize == 0 {
			t.Fatalf("fixture: WALUncheckpointed needs at least one WALOnly message")
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			copyFile(t, filepath.Join(scratch, MainName+suffix), filepath.Join(f.Dir, MainName+suffix))
		}
		must(t, w.db.Close())
	} else {
		must(t, w.db.Close())
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(filepath.Join(scratch, MainName+suffix)); err == nil {
				t.Fatalf("fixture: clean close left %s%s behind", MainName, suffix)
			}
		}
		copyFile(t, filepath.Join(scratch, MainName), f.MainPath())
	}
	must(t, os.RemoveAll(scratch))

	f.writeLID(t)
	f.writeMedia(t)
	return f
}

func newFolder(t testing.TB, root string, spec Spec) *Fixture {
	t.Helper()
	f := &Fixture{Dir: filepath.Join(root, "source"), OutsideDir: filepath.Join(root, "outside"), Spec: spec}
	must(t, os.MkdirAll(f.Dir, 0o700)) // also creates root
	must(t, os.MkdirAll(f.OutsideDir, 0o700))
	must(t, os.WriteFile(f.OutsideFile(), []byte(OutsideSecret), 0o600))
	return f
}

// ---- writer: the SQLite side ------------------------------------------------

type writer struct {
	db   *sql.DB
	tx   *sql.Tx // batches inserts: one commit per phase, not one per row
	stmt map[string]*sql.Stmt
	spec Spec
	// outside replaces OutsideToken in media paths
	outside string
	// primary keys, assigned in order of appearance so they are stable across modes
	nextMsg, nextMedia, nextMember int
	memberPK                       map[string]int // chat JID + "\x00" + member JID
	chatPK                         map[string]int
	// media rows to put on disk afterwards
	media []mediaRow
}

type mediaRow struct {
	pk int
	m  *Media
}

// DSN turns a file path into a SQLite URI with the path escaped. Paths contain
// characters that mean something in a URI: Go names repeated subtests "TestX#01"
// and t.TempDir() uses that name, so an unescaped "#" cuts the path short.
// query is an already-encoded query string such as "mode=ro", or empty.
func DSN(path, query string) string {
	u := url.URL{Scheme: "file", Path: path, RawQuery: query}
	return u.String()
}

func openDB(t testing.TB, path string, wal bool) *sql.DB {
	t.Helper()
	query := ""
	if wal {
		query = "_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)"
	}
	db, err := sql.Open("sqlite", DSN(path, query))
	must(t, err)
	db.SetMaxOpenConns(1) // one connection: the WAL stays open for as long as we want
	must(t, db.Ping())
	return db
}

func openWriter(t testing.TB, path string, spec Spec) *writer {
	t.Helper()
	return &writer{db: openDB(t, path, true), spec: spec, nextMsg: 1, nextMedia: 1, nextMember: 1,
		memberPK: map[string]int{}, chatPK: map[string]int{}}
}

// populate creates the schema and writes every row. With WALUncheckpointed the
// WALOnly messages are written after a full checkpoint, so only the -wal holds them.
func (w *writer) populate(t testing.TB) {
	t.Helper()
	w.createSchema(t)
	w.begin(t)
	uuid := w.spec.StoreUUID
	if uuid == "" {
		uuid = "00000000-0000-4000-8000-000000000001"
	}
	w.insert(t, TMetadata, row{"Z_VERSION": 1, "Z_UUID": uuid})
	for i, p := range w.spec.PushNames {
		w.insert(t, TPushName, row{"Z_PK": i + 1, "ZJID": p.JID, "ZPUSHNAME": p.Name})
	}
	for i, c := range w.spec.Chats {
		w.chatPK[c.JID] = i + 1
		w.insert(t, TChat, row{"Z_PK": i + 1, "ZCONTACTJID": nullStr(c.JID), "ZPARTNERNAME": nullStr(c.Name),
			"ZSESSIONTYPE": c.Type, "ZUNREADCOUNT": 0, "ZARCHIVED": 0})
		for _, m := range c.Members {
			pk := w.nextMember
			w.nextMember++
			w.memberPK[c.JID+"\x00"+m.JID] = pk
			w.insert(t, TMember, row{"Z_PK": pk, "ZCHATSESSION": i + 1, "ZMEMBERJID": m.JID,
				"ZCONTACTNAME": nullStr(m.Name)})
		}
	}
	// Assign message and media keys in spec order, then write in two phases.
	type pending struct {
		chat int
		c    Chat
		m    Message
		pk   int
	}
	var all []pending
	for i, c := range w.spec.Chats {
		for _, m := range c.Messages {
			all = append(all, pending{i + 1, c, m, w.nextMsg})
			w.nextMsg++
		}
	}
	phase := func(walOnly bool) {
		for _, p := range all {
			if (p.m.WALOnly && w.spec.WAL == WALUncheckpointed) == walOnly {
				w.insertMessage(t, p.chat, p.c, p.m, p.pk)
			}
		}
	}
	phase(false)
	w.commit(t)
	if w.spec.WAL == WALUncheckpointed {
		w.exec(t, "PRAGMA wal_checkpoint(TRUNCATE)")
		w.begin(t)
		phase(true)
		w.commit(t)
	}
}

func (w *writer) begin(t testing.TB) {
	t.Helper()
	tx, err := w.db.Begin()
	must(t, err)
	w.tx, w.stmt = tx, map[string]*sql.Stmt{}
}

func (w *writer) commit(t testing.TB) {
	t.Helper()
	must(t, w.tx.Commit())
	w.tx, w.stmt = nil, nil
}

func (w *writer) insertMessage(t testing.TB, chatPK int, c Chat, m Message, pk int) {
	t.Helper()
	var mediaPK any
	if m.Media != nil {
		mediaPK = w.nextMedia
		var path *string
		if m.Media.Path != nil {
			path = Ptr(strings.ReplaceAll(*m.Media.Path, OutsideToken, w.outside))
		}
		w.insert(t, TMedia, row{"Z_PK": w.nextMedia, "ZMEDIALOCALPATH": nullPtr(path),
			"ZTITLE": nullStr(m.Media.Title), "ZVCARDSTRING": nullStr(m.Media.VCard), "ZFILESIZE": m.Media.Size})
		w.media = append(w.media, mediaRow{w.nextMedia, m.Media})
		w.nextMedia++
	}
	var member any
	if m.Member != "" {
		id, ok := w.memberPK[c.JID+"\x00"+m.Member]
		if !ok {
			t.Fatalf("fixture: message names a member that chat %d does not have", chatPK)
		}
		member = id
	}
	text, date := nullPtr(m.Text), coreData(m.Date)
	if m.Blob != nil {
		text = m.Blob
	}
	if m.RawDate != nil {
		date = *m.RawDate
	}
	w.insert(t, TMessage, row{"Z_PK": pk, "ZCHATSESSION": chatPK, "ZTEXT": text,
		"ZMESSAGEDATE": date, "ZISFROMME": b2i(m.FromMe), "ZMESSAGETYPE": m.Type,
		"ZMEDIAITEM": mediaPK, "ZGROUPMEMBER": member, "ZFROMJID": nullStr(m.Sender),
		"ZSTANZAID": nullStr(m.Stanza), "ZMESSAGESTATUS": 0})
}

type row map[string]any

func (w *writer) createSchema(t testing.TB) {
	t.Helper()
	for _, tb := range tables {
		if w.spec.omitsTable(tb.name) {
			continue
		}
		var cols []string
		for _, c := range tb.cols {
			if !w.spec.omitsColumn(tb.name, c.name) {
				cols = append(cols, c.name+" "+c.typ)
			}
		}
		w.exec(t, fmt.Sprintf("CREATE TABLE %s (%s)", tb.name, strings.Join(cols, ", ")))
	}
}

// insert writes r into a modelled table, skipping omitted tables and columns.
// Table and column names come from the constants above, never from data; every
// value is a bound parameter.
func (w *writer) insert(t testing.TB, table string, r row) {
	t.Helper()
	if w.spec.omitsTable(table) {
		return
	}
	var names, marks []string
	var args []any
	for _, tb := range tables {
		if tb.name != table {
			continue
		}
		for _, c := range tb.cols {
			v, ok := r[c.name]
			if !ok || w.spec.omitsColumn(table, c.name) {
				continue
			}
			names = append(names, c.name)
			marks = append(marks, "?")
			args = append(args, v)
		}
	}
	// #nosec G201 -- table and column names come from the fixed schema in schema.go; every value is a bound parameter
	q := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(names, ","), strings.Join(marks, ","))
	st, ok := w.stmt[q]
	if !ok {
		var err error
		st, err = w.tx.Prepare(q)
		must(t, err)
		w.stmt[q] = st
	}
	if _, err := st.Exec(args...); err != nil {
		t.Fatalf("fixture: %v", err)
	}
}

func (w *writer) exec(t testing.TB, q string, args ...any) {
	t.Helper()
	if _, err := w.db.Exec(q, args...); err != nil {
		t.Fatalf("fixture: %v", err)
	}
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullPtr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func coreData(t *time.Time) any {
	if t == nil {
		return nil
	}
	return float64(t.Unix()-CoreDataEpochOffset) + float64(t.Nanosecond())/1e9
}

// ---- LID.sqlite and media files --------------------------------------------

func (f *Fixture) writeLID(t testing.TB) {
	t.Helper()
	path := filepath.Join(f.Dir, LIDName)
	switch f.Spec.LID {
	case LIDNone:
		return
	case LIDMalformed:
		must(t, os.WriteFile(path, []byte(strings.Repeat("this is not a database, just invented junk\n", 200)), 0o600))
		return
	}
	db := openDB(t, path, false)
	defer db.Close()
	run := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	switch f.Spec.LID {
	case LIDNoTable:
		run("CREATE TABLE ZUNRELATED (Z_PK INTEGER PRIMARY KEY, ZVALUE VARCHAR)")
	case LIDBadSchema:
		run("CREATE TABLE " + TLIDAccount + " (Z_PK INTEGER PRIMARY KEY, ZOTHER VARCHAR)")
	case LIDPresent:
		run("CREATE TABLE " + TLIDAccount + " (Z_PK INTEGER PRIMARY KEY, ZPHONENUMBER VARCHAR, ZIDENTIFIER VARCHAR)")
		for i, r := range f.Spec.LIDRows {
			run("INSERT INTO "+TLIDAccount+" (Z_PK, ZPHONENUMBER, ZIDENTIFIER) VALUES (?,?,?)", i+1, r.Phone, r.Identifier)
		}
	}
}

// safeRel reports whether p is a plain relative path that stays under the media
// root, so the fixture may create a file there. Hostile paths are never created.
func safeRel(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) || strings.Contains(p, OutsideToken) || filepath.IsAbs(p) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// Resolve returns the path stored in the database for m, with the outside token replaced.
func (f *Fixture) Resolve(p string) string {
	return strings.ReplaceAll(p, OutsideToken, f.OutsideFile())
}

func (f *Fixture) writeMedia(t testing.TB) {
	t.Helper()
	for _, c := range f.Spec.Chats {
		for _, m := range c.Messages {
			if m.Media == nil || m.Media.Path == nil || !safeRel(*m.Media.Path) {
				continue
			}
			target := filepath.Join(f.MediaRoot(), filepath.FromSlash(*m.Media.Path))
			must(t, os.MkdirAll(filepath.Dir(target), 0o700))
			switch m.Media.File {
			case FileMissing:
			case FileRegular:
				content := m.Media.Content
				if content == nil {
					content = []byte("invented media bytes for " + filepath.Base(target))
				}
				must(t, os.WriteFile(target, content, 0o600))
				if m.Media.SparseSize > 0 {
					must(t, os.Truncate(target, m.Media.SparseSize))
				}
				if m.Media.Mode != 0 {
					must(t, os.Chmod(target, m.Media.Mode))
				}
			case FileDir:
				must(t, os.MkdirAll(target, 0o700))
			case FileFIFO:
				must(t, mkfifo(target))
			case FileSymlinkOut:
				must(t, os.Symlink(f.OutsideFile(), target))
			}
		}
	}
}

// ---- small helpers ----------------------------------------------------------

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
}

func fileSize(t testing.TB, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return st.Size()
}

func copyFile(t testing.TB, src, dst string) {
	t.Helper()
	in, err := os.Open(src) // #nosec G304 -- test helper; the caller names both paths
	must(t, err)
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- test helper; the caller names both paths
	must(t, err)
	_, err = io.Copy(out, in)
	must(t, err)
	must(t, out.Close())
}
