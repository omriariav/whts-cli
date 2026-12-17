package fixture

import (
	"fmt"
	"os"
	"path"
	"strings"
	"time"
)

// Invented identities used by Standard. Numbers are in the range reserved for
// fiction: +1 212 555 0100 to 0199.
const (
	JIDAlice    = "12125550101@s.whatsapp.net" // saved name
	JIDPushOnly = "12125550102@s.whatsapp.net" // no saved name, has a push name
	JIDNumber   = "12125550103@s.whatsapp.net" // name is only a phone number
	JIDGroup    = "120363000000000001@g.us"
	JIDStatus   = "status@broadcast"
	JIDTexts    = "12125550106@s.whatsapp.net"    // unusual text
	JIDMallory  = "12125550107@s.whatsapp.net"    // hostile media paths
	JIDLidChat  = "100000000000033@lid"           // a direct chat stored under an @lid JID
	JIDChannel  = "120363000000000002@newsletter" // a channel

	JIDCarol      = "12125550104@s.whatsapp.net" // group member with a phone JID
	JIDDaveLID    = "100000000000011@lid"        // group member, mapped in LID.sqlite
	JIDUnmappedID = "100000000000022@lid"        // group member, never mapped
	PhoneDave     = "12125550105"
	PhoneErin     = "12125550108"

	// Added for the chats/messages review: appended after the original chats so
	// existing primary keys do not move.
	JIDTwin      = "12125550111@s.whatsapp.net" // shared by two chat rows
	PhoneFrida   = "12125550112"                // saved chat under the phone JID; also known as FridaLID
	JIDFrida     = PhoneFrida + "@s.whatsapp.net"
	JIDFridaLID  = "100000000000044@lid" // a group member under @lid whose phone has a saved chat
	PhoneGus     = "12125550113"
	JIDGusPhone  = PhoneGus + "@s.whatsapp.net" // a group member under the phone JID ...
	JIDGusLID    = "100000000000055@lid"        // ... whose saved chat is under the @lid
	JIDMapGroup  = "120363000000000003@g.us"
	JIDCaptions  = "12125550114@s.whatsapp.net"
	JIDTypedText = "12125550115@s.whatsapp.net"
	JIDUnknowns  = "12125550116@s.whatsapp.net"
	JIDHostile   = "12125550117@s.whatsapp.net" // a chat whose name holds control characters
	JIDDateless  = "12125550118@s.whatsapp.net" // every message has a NULL date
	JIDExport    = "12125550119@s.whatsapp.net" // attachments with colliding and hostile names

	// HostileName holds a terminal escape, a bell, a bidi override and a line
	// separator: stored as is, it must be made safe in text output.
	HostileName = "Esc \x1b[31mred\x1b[0m \x07bell \u202eoverride \u2028sep"
)

// LargeJID is the id of the single chat Large builds.
const LargeJID = "12125550199@s.whatsapp.net"

// WALOnlyText is the text of the message that exists only in the -wal file when
// Spec.WAL is WALUncheckpointed.
const WALOnlyText = "walonly-marker-4e77 this message lives only in the write-ahead log"

// Standard is a small folder that exercises every case the tool must handle.
// Change the returned Spec to vary it (WAL mode, LID mode, omitted tables, ...).
func Standard() Spec {
	media := func(path string, kind FileKind, size int64) *Media {
		return &Media{Path: Ptr(path), Title: "", Size: size, File: kind}
	}
	img := func(path string) *Media { m := media(path, FileRegular, 31); m.Title = "caption-" + path; return m }

	alice := Chat{JID: JIDAlice, Name: "Alice Example", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("alice-hello-7a21 plain text from her"), Date: At(0), Sender: JIDAlice, Stanza: "STANZA-A1"},
		{Text: Ptr("alice-reply-5b02 plain text from me"), Date: At(time.Minute), FromMe: true, Stanza: "STANZA-A2"},
		{Date: At(2 * time.Minute), Type: TypeImage, Sender: JIDAlice, Media: img("Media/alice-9c4/photo-one.jpg")},
		{Date: At(3 * time.Minute), Type: TypeImage, Sender: JIDAlice, Media: media("Media/alice-9c4/photo-pending.jpg", FileMissing, 2048)},
		{Date: At(4 * time.Minute), Type: TypeDeleted, Sender: JIDAlice},
		{Text: Ptr("system-notice-3d18 security code changed"), Date: At(5 * time.Minute), Type: TypeSystem},
		{Text: Ptr("unknown-type-8e55 text on a message type nobody knows"), Date: At(6 * time.Minute), Type: TypeUnknown, Sender: JIDAlice},
		{Text: Ptr("null-date-6f90 message without a date"), Date: nil, Sender: JIDAlice},
		{Text: nil, Date: At(7 * time.Minute), Sender: JIDAlice}, // NULL text, no media
		{Date: At(8 * time.Minute), Type: TypeContact, Sender: JIDAlice, Media: &Media{VCard: "BEGIN:VCARD\nFN:Vcard Person-1f3a\nTEL:+1 212 555 0150\nEND:VCARD"}},
		{Text: Ptr(WALOnlyText), Date: At(9 * time.Minute), FromMe: true, WALOnly: true},
	}}

	pushOnly := Chat{JID: JIDPushOnly, Type: SessionDirect, Messages: []Message{
		{Text: Ptr("pushonly-greeting-2c71 hi"), Date: At(10 * time.Minute), Sender: JIDPushOnly},
	}}
	numberOnly := Chat{JID: JIDNumber, Name: "+1 212 555 0103", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("numberonly-note-91d4 hello"), Date: At(11 * time.Minute), Sender: JIDNumber},
	}}

	group := Chat{JID: JIDGroup, Name: "Fixture Hikers", Type: SessionGroup,
		Members: []Member{
			{JID: JIDCarol, Name: "Carol Example"},
			{JID: JIDDaveLID, Name: "Dave Example"},
			{JID: JIDUnmappedID},
		},
		Messages: []Message{
			{Text: Ptr("group-carol-4a60 from a phone-number member"), Date: At(20 * time.Minute), Sender: JIDGroup, Member: JIDCarol},
			{Text: Ptr("group-dave-b813 from a mapped lid member"), Date: At(21 * time.Minute), Sender: JIDGroup, Member: JIDDaveLID},
			{Text: Ptr("group-ghost-07ce from an unmapped lid member"), Date: At(22 * time.Minute), Sender: JIDGroup, Member: JIDUnmappedID},
			{Text: Ptr("group-me-e395 sent by me"), Date: At(23 * time.Minute), FromMe: true},
			{Text: Ptr("group-sender-only-52fb lid in the sender column, no member row"), Date: At(24 * time.Minute), Sender: JIDUnmappedID},
		}}

	status := Chat{JID: JIDStatus, Name: "Status", Type: SessionStatus, Messages: []Message{
		{Text: Ptr("status-update-6d20 a broadcast"), Date: At(30 * time.Minute), Sender: JIDStatus},
	}}

	texts := Chat{JID: JIDTexts, Name: "Unusual Text", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("rtl-ab12 שלום עולם, זה מבחן בדיקה"), Date: At(40 * time.Minute), Sender: JIDTexts},
		{Text: Ptr("rtl-cd34 مرحبا بالعالم هذا اختبار"), Date: At(41 * time.Minute), Sender: JIDTexts},
		{Text: Ptr("emoji-ef56 🎉 party 👨‍👩‍👧 family 🏳️‍🌈 flag 😀"), Date: At(42 * time.Minute), Sender: JIDTexts},
		{Text: Ptr("ctl-gh78 \x1b[31mred\x1b[0m \x1b]0;retitled\x07 bell\x07 cr\r lf\n tab\t \u202e override \u200f mark"), Date: At(43 * time.Minute), Sender: JIDTexts},
		{Text: Ptr("sql-ij90 '; DROP TABLE ZWAMESSAGE; -- 100% _literal_"), Date: At(44 * time.Minute), Sender: JIDTexts},
	}}

	mallory := Chat{JID: JIDMallory, Name: "Mallory Example", Type: SessionDirect, Messages: []Message{
		hostile("absolute", OutsideToken, FileMissing),
		hostile("dotdot", "../../outside/secret.txt", FileMissing),
		hostile("dotdot-inside", "Media/../ChatStorage.sqlite", FileMissing),
		hostile("nul", "Media/mallory-3b/nul\x00.jpg", FileMissing),
		hostile("symlink", "Media/mallory-3b/link-out.jpg", FileSymlinkOut),
		hostile("dir", "Media/mallory-3b/folder.jpg", FileDir),
		hostile("fifo", "Media/mallory-3b/pipe.jpg", FileFIFO),
		hostile("empty", "", FileMissing),
		// A name that merely contains two dots is a normal file.
		{Date: At(58 * time.Minute), Type: TypeImage, Sender: JIDMallory, Media: &Media{
			Path: Ptr("Media/mallory-3b/dots..ok.jpg"), Size: 31, File: FileRegular}},
		{Date: At(59 * time.Minute), Type: TypeImage, Sender: JIDMallory, Media: &Media{File: FileMissing}}, // NULL path
	}}

	lidChat := Chat{JID: JIDLidChat, Type: SessionDirect, Messages: []Message{
		{Text: Ptr("lidchat-hello-7e14 a direct chat under a lid"), Date: At(70 * time.Minute), Sender: JIDLidChat},
	}}

	// A chat whose ZCONTACTJID is NULL: the output contract names it pk:<number>.
	noJID := Chat{Name: "Nameless Thread", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("nojid-note-1a9c a chat without any jid"), Date: At(80 * time.Minute)},
	}}
	// A channel. Its session type is assumed (5); to the tool anything but direct or group is "other".
	channel := Chat{JID: JIDChannel, Name: "Fixture Channel", Type: SessionChannel, Messages: []Message{
		{Text: Ptr("channel-post-5d82 an update from a channel"), Date: At(90 * time.Minute), Sender: JIDChannel},
	}}

	extra := extraChats()

	return Spec{
		WAL: WALClean,
		LID: LIDPresent,
		LIDRows: []LIDRow{
			{Phone: PhoneDave, Identifier: JIDDaveLID},
			{Phone: "+1 (212) 555-0108", Identifier: "100000000000033:7@lid"}, // formatted, with a device part
			{Phone: "not a number", Identifier: "garbage"},                    // skipped by any sane reader
			{Phone: PhoneFrida, Identifier: JIDFridaLID},
			{Phone: PhoneGus, Identifier: JIDGusLID},
		},
		PushNames: []PushName{
			{JID: JIDPushOnly, Name: "Bobby Pushname"},
			{JID: JIDUnmappedID, Name: "Ghost Pushname"},
			{JID: JIDLidChat, Name: "Erin Pushname"},
		},
		Chats: append([]Chat{alice, pushOnly, numberOnly, group, status, texts, mallory, lidChat, noJID, channel}, extra...),
	}
}

// extraChats are the cases from the PR 4 review. They are separate chats so that
// the original chats keep their primary keys.
func extraChats() []Chat {
	img := func(path, title string) *Media {
		return &Media{Path: Ptr(path), Title: title, Size: 31, File: FileRegular}
	}
	at := func(i int) *time.Time { return At(time.Duration(100+i) * time.Minute) }

	// Two chat rows with one JID: a selector by id matches both.
	twinOne := Chat{JID: JIDTwin, Name: "Twin One", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("twin-first-3c90 message in the first row"), Date: at(0), Sender: JIDTwin},
	}}
	twinTwo := Chat{JID: JIDTwin, Type: SessionDirect, Messages: []Message{
		{Text: Ptr("twin-second-71ea message in the second row"), Date: at(1), Sender: JIDTwin},
	}}

	// A saved chat under the phone JID, for a group member that only has an @lid.
	frida := Chat{JID: JIDFrida, Name: "Frida Example", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("frida-direct-a418 hello from the phone-jid chat"), Date: at(2), Sender: JIDFrida},
	}}
	// The reverse: the saved chat is under the @lid, the group member under the phone JID.
	gus := Chat{JID: JIDGusLID, Name: "Gus Example", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("gus-direct-5be3 hello from the lid chat"), Date: at(3), Sender: JIDGusLID},
	}}
	mapGroup := Chat{JID: JIDMapGroup, Name: "Mapping Group", Type: SessionGroup,
		Members: []Member{{JID: JIDFridaLID}, {JID: JIDGusPhone}},
		Messages: []Message{
			{Text: Ptr("mapgroup-frida-c207 sender is an lid with a phone chat"), Date: at(4), Sender: JIDMapGroup, Member: JIDFridaLID},
			{Text: Ptr("mapgroup-gus-9d14 sender is a phone jid with an lid chat"), Date: at(5), Sender: JIDMapGroup, Member: JIDGusPhone},
		}}

	captions := Chat{JID: JIDCaptions, Name: "Caption Cases", Type: SessionDirect, Messages: []Message{
		{Date: at(6), Type: TypeImage, Sender: JIDCaptions, Media: img("Media/caption-7c/title-only.jpg", "title-only-caption-3a1")},
		{Text: Ptr("text-and-title-text-9b2 the caption in ZTEXT"), Date: at(7), Type: TypeImage, Sender: JIDCaptions,
			Media: img("Media/caption-7c/both.jpg", "text-and-title-title-4c8")},
		{Text: Ptr("text-only-caption-1d7 no title stored"), Date: at(8), Type: TypeImage, Sender: JIDCaptions,
			Media: img("Media/caption-7c/text-only.jpg", "")},
		{Date: at(9), Type: TypeDocument, Sender: JIDCaptions, Media: img("Media/caption-7c/report.pdf", "report-title-8e5")},
	}}

	// Text that merely looks like an address or an id must stay text.
	typed := Chat{JID: JIDTypedText, Name: "Typed Text", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("typed-lunch-2f6 lunch@bot"), Date: at(10), Sender: JIDTypedText},
		{Text: Ptr("typed-lid-8a0 meet me@lid tonight"), Date: at(11), Sender: JIDTypedText},
		{Text: Ptr("typed-jid-d71 ping x@s.whatsapp.net or y@g.us"), Date: at(12), Sender: JIDTypedText},
		{Text: Ptr("typed-pk-b49 pk:7 is not a selector here"), Date: at(13), FromMe: true},
	}}

	// A media row on a type nobody knows, with a MIME type (stored in ZVCARDSTRING).
	unknowns := Chat{JID: JIDUnknowns, Name: "Unknown Types", Type: SessionDirect, Messages: []Message{
		{Date: at(14), Type: TypeUnknown, Sender: JIDUnknowns,
			Media: &Media{Path: Ptr("Media/unknown-5d/clip.bin"), VCard: "image/jpeg", Size: 31, File: FileRegular}},
		{Text: Ptr("unknown-mime-e83 junk mime on an unknown type"), Date: at(15), Type: TypeUnknown, Sender: JIDUnknowns,
			Media: &Media{Path: Ptr("Media/unknown-5d/other.bin"), VCard: "not a mime", Size: 31, File: FileRegular}},
		{Date: at(16), Type: TypeUnknown, Sender: JIDUnknowns,
			Media: &Media{Path: Ptr("Media/unknown-5d/pending.bin"), VCard: "video/mp4", Size: 2048, File: FileMissing}},
	}}

	hostileName := Chat{JID: JIDHostile, Name: HostileName, Type: SessionDirect, Messages: []Message{
		{Text: Ptr("hostile-name-chat-6c5 a chat with a hostile name"), Date: at(17), Sender: JIDHostile},
	}}
	// No dated message: its last message time is null, and it sorts last in chats.
	dateless := Chat{JID: JIDDateless, Name: "Dateless Chat", Type: SessionDirect, Messages: []Message{
		{Text: Ptr("dateless-one-0b8 no date stored"), Sender: JIDDateless},
		{Text: Ptr("dateless-two-4e9 no date stored either"), Sender: JIDDateless},
	}}

	return []Chat{twinOne, twinTwo, frida, gus, mapGroup, captions, typed, unknowns, hostileName, dateless, exportCases()}
}

// ExportCase is one attachment of the export chat: where it is stored and its content.
type ExportCase struct {
	Path    string
	Content string
	Mode    os.FileMode
	// Refused marks a stored path the tool refuses on purpose, whatever the file is.
	Refused bool
}

// ExportCases are the attachments of the export chat, in message order. Names
// collide (same base name, case twins, Unicode normalisation twins, identical
// content) or are hostile (leading dash or dot, control characters, bidi override,
// reserved names, very long); every file has its own content except the pair
// "same.jpg", which are identical on purpose. The last two rows have no file to
// copy: one is pending, one has no stored path; the row before them is the file
// tests make unreadable.
var ExportCases = []ExportCase{
	{Path: "Media/export-1a/photo.jpg", Content: "export-content-01"},
	{Path: "Media/export-1b/photo.jpg", Content: "export-content-02"},
	{Path: "Media/export-1c/PHOTO.JPG", Content: "export-content-03"},
	{Path: "Media/export-1d/caf\u00e9.jpg", Content: "export-content-04"},  // NFC
	{Path: "Media/export-1e/cafe\u0301.jpg", Content: "export-content-05"}, // NFD
	{Path: "Media/export-1f/-rf.jpg", Content: "export-content-06"},
	{Path: "Media/export-1f/.hidden.jpg", Content: "export-content-07"},
	{Path: "Media/export-1f/..dots.jpg", Content: "export-content-08"},
	{Path: "Media/export-2a/" + strings.Repeat("l", 240) + ".jpg", Content: "export-content-09"},
	{Path: "Media/export-2b/esc\x1b[31mred.jpg", Content: "export-content-10"},
	{Path: "Media/export-2b/bell\x07.jpg", Content: "export-content-11"},
	{Path: "Media/export-2b/line\nbreak.jpg", Content: "export-content-12"},
	{Path: "Media/export-2c/\u202etxt.jpg", Content: "export-content-13"},
	{Path: "Media/export-2d/trailing space.jpg ", Content: "export-content-14"},
	{Path: "Media/export-2d/dots...", Content: "export-content-15"},
	{Path: "Media/export-2e/CON.jpg", Content: "export-content-16"},
	{Path: "Media/export-2e/back\\slash.jpg", Content: "export-content-17", Refused: true},
	{Path: "Media/export-2e/\U0001F389party.jpg", Content: "export-content-18"},
	{Path: "Media/export-2f/run.exe", Content: "export-content-19", Mode: 0o755},
	{Path: "Media/export-2g/same.jpg", Content: "export-content-20"},
	{Path: "Media/export-2h/same.jpg", Content: "export-content-20"}, // identical content: exists
	{Path: "Media/export-3a/locked.jpg", Content: "export-content-21"},
}

func exportCases() Chat {
	c := Chat{JID: JIDExport, Name: "Export Cases", Type: SessionDirect}
	for i, e := range ExportCases {
		c.Messages = append(c.Messages, Message{
			Date: At(time.Duration(120+i) * time.Minute), Type: TypeImage, Sender: JIDExport,
			Media: &Media{Path: Ptr(e.Path), Size: int64(len(e.Content)), File: FileRegular, Content: []byte(e.Content), Mode: e.Mode},
		})
	}
	c.Messages = append(c.Messages,
		Message{Date: At(150 * time.Minute), Type: TypeImage, Sender: JIDExport,
			Media: &Media{Path: Ptr("Media/export-3a/pending.jpg"), Size: 2048, File: FileMissing}},
		Message{Date: At(151 * time.Minute), Type: TypeImage, Sender: JIDExport, Media: &Media{File: FileMissing}}, // no stored path
	)
	return c
}

func hostile(label, path string, kind FileKind) Message {
	m := &Media{Title: "hostile-" + label + "-title", Size: 31, File: kind}
	if path != "" {
		m.Path = Ptr(path)
	} else {
		m.Path = Ptr("")
	}
	return Message{Date: At(50*time.Minute + time.Duration(len(label))*time.Second), Type: TypeImage, Sender: JIDMallory, Media: m}
}

// Large returns a folder with one direct chat of n text messages (about one in
// fifty carries a pending media row), generated without any per-message
// fixtures on disk. Keep n small by default; run the big one outside -short.
func Large(n int) Spec {
	const jid = LargeJID
	msgs := make([]Message, n)
	for i := range msgs {
		m := Message{
			Text:   Ptr(fmt.Sprintf("bulk-%07d %s", i, strings.Repeat("x", 40))),
			Date:   At(time.Duration(i) * time.Second),
			FromMe: i%3 == 0,
			Sender: jid,
		}
		if i%50 == 0 {
			m.Type = TypeImage
			m.Media = &Media{Path: Ptr(fmt.Sprintf("Media/bulk/%07d.jpg", i)), Size: 1000, File: FileMissing}
		}
		msgs[i] = m
	}
	return Spec{Chats: []Chat{{JID: jid, Name: "Bulk Chat", Type: SessionDirect, Messages: msgs}}}
}

// Secrets returns every string in the spec that must never reach stderr or an
// error: names, numbers, JIDs, message text and media paths. Strings shorter
// than six characters are skipped; they would match ordinary words.
func (s Spec) Secrets() []string {
	seen := map[string]bool{}
	var out []string
	var add func(string)
	add = func(v string) {
		for _, x := range []string{v, strings.ReplaceAll(v, "\x00", "")} {
			if len(x) >= 6 && !seen[x] && !strings.Contains(x, OutsideToken) {
				seen[x] = true
				out = append(out, x)
			}
		}
		if i := strings.IndexByte(v, '@'); i >= 6 {
			add(v[:i])
		}
	}
	for _, c := range s.Chats {
		add(c.JID)
		add(c.Name)
		for _, m := range c.Members {
			add(m.JID)
			add(m.Name)
		}
		for _, m := range c.Messages {
			if m.Text != nil {
				add(*m.Text)
			}
			add(m.Sender)
			add(m.Stanza)
			if m.Media != nil {
				if m.Media.Path != nil {
					add(*m.Media.Path)
					add(path.Base(*m.Media.Path)) // a bare file name leaks as much as the path
				}
				add(m.Media.Title)
				add(m.Media.VCard)
			}
		}
	}
	for _, p := range s.PushNames {
		add(p.JID)
		add(p.Name)
	}
	for _, r := range s.LIDRows {
		add(r.Phone)
		add(r.Identifier)
	}
	return out
}

// Secrets is the spec's secrets plus what lives outside the folder: the content
// of the outside file and its path.
func (f *Fixture) Secrets() []string {
	return append(f.Spec.Secrets(), OutsideSecret, f.OutsideFile())
}
