package fixture

import (
	"os"
	"time"
)

// WALMode says how the app is simulated to have left the database.
type WALMode int

const (
	// WALClean: the app closed cleanly; there is no -wal (and no -shm) file.
	WALClean WALMode = iota
	// WALUncheckpointed: the app is (or was killed) mid-run; messages flagged
	// WALOnly exist only in the -wal file, which sits next to the main file.
	WALUncheckpointed
)

// LIDMode says what LID.sqlite looks like.
type LIDMode int

const (
	LIDNone      LIDMode = iota // no LID.sqlite at all
	LIDPresent                  // a valid mapping
	LIDMalformed                // a file that is not a database
	LIDNoTable                  // a valid database without ZWAZACCOUNT
	LIDBadSchema                // ZWAZACCOUNT without the expected columns
)

// FileKind is what sits at a media row's path inside the Message root.
type FileKind int

const (
	FileMissing    FileKind = iota // nothing there: a pending download
	FileRegular                    // a regular file with Content
	FileDir                        // a directory
	FileFIFO                       // a named pipe: opening it for read would block
	FileSymlinkOut                 // a symlink to a file outside the source folder
)

// Media is a ZWAMEDIAITEM row plus what is on disk for it.
//
// Path may contain the token {OUTSIDE}, replaced with the absolute path of a file
// in a directory outside the source folder (see Fixture.OutsideFile); the file's
// content is OutsideSecret, which must never be copied or printed.
type Media struct {
	Path    *string // ZMEDIALOCALPATH; nil is NULL
	Title   string
	VCard   string
	Size    int64
	File    FileKind
	Content []byte // for FileRegular; defaults to a few invented bytes
	// Mode sets the permission bits of a FileRegular file; zero means 0600.
	Mode os.FileMode
	// SparseSize, when set, makes the file that long without using disk: the
	// content is zeros and Content is ignored. For copy-interruption and memory tests.
	SparseSize int64
}

// Message is a ZWAMESSAGE row.
type Message struct {
	Text    *string    // nil is NULL
	Date    *time.Time // nil is NULL
	FromMe  bool
	Type    int
	Media   *Media
	Sender  string // ZFROMJID; empty is NULL
	Member  string // JID of a group member row to link; empty for none
	Stanza  string
	WALOnly bool // with WALUncheckpointed, written after the last checkpoint
	// RawDate, when set, is written to ZMESSAGEDATE as is, in Core Data seconds, and
	// Date is ignored. For values no real clock produces: far future, far past, infinity.
	RawDate *float64
	// Blob, when set, is written to ZTEXT as a BLOB and Text is ignored. For text
	// that the store holds as bytes, valid UTF-8 or not.
	Blob []byte
}

// Chat is a ZWACHATSESSION row with its messages.
type Chat struct {
	JID      string
	Name     string // ZPARTNERNAME; empty is NULL
	Type     int
	Members  []Member
	Messages []Message
}

// Member is a ZWAGROUPMEMBER row.
type Member struct {
	JID  string
	Name string // ZCONTACTNAME; empty is NULL
}

// PushName is a ZWAPROFILEPUSHNAME row.
type PushName struct{ JID, Name string }

// LIDRow is a ZWAZACCOUNT row; values are stored as written (formatting included).
type LIDRow struct{ Phone, Identifier string }

// Spec describes a whole folder.
type Spec struct {
	WAL         WALMode
	LID         LIDMode
	LIDRows     []LIDRow
	StoreUUID   string
	Chats       []Chat
	PushNames   []PushName
	OmitTables  []string            // tables left out entirely
	OmitColumns map[string][]string // columns left out, by table
}

// Ptr returns a pointer to v, for the nullable fields.
func Ptr[T any](v T) *T { return &v }

// At returns a pointer to a fixed, invented time (UTC), offset by d from
// 2024-03-01 09:00:00.
func At(d time.Duration) *time.Time {
	t := time.Date(2024, 3, 1, 9, 0, 0, 0, time.UTC).Add(d)
	return &t
}

func (s Spec) omitsTable(name string) bool {
	for _, t := range s.OmitTables {
		if t == name {
			return true
		}
	}
	return false
}

func (s Spec) omitsColumn(table, col string) bool {
	for _, c := range s.OmitColumns[table] {
		if c == col {
			return true
		}
	}
	return false
}

// WithoutTable returns a copy of s that leaves out the named tables.
func (s Spec) WithoutTable(names ...string) Spec {
	s.OmitTables = append(append([]string(nil), s.OmitTables...), names...)
	return s
}

// WithoutColumn returns a copy of s that leaves out one column.
func (s Spec) WithoutColumn(table, col string) Spec {
	m := map[string][]string{}
	for k, v := range s.OmitColumns {
		m[k] = append([]string(nil), v...)
	}
	m[table] = append(m[table], col)
	s.OmitColumns = m
	return s
}
