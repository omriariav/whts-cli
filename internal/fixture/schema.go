// Package fixture builds small, clearly invented WhatsApp-Desktop-like databases
// for tests. Nothing here reads a real WhatsApp folder; every name, number and
// message is made up. Phone numbers come from the range reserved for fiction
// (+1 212 555 0100 to 0199).
//
// The schema mirrors what has been observed on macOS and may change with app
// updates; only the tables and columns the tool relies on (plus a few ignored
// extras) are modelled.
package fixture

// Core Data stores timestamps as seconds since 2001-01-01 UTC.
const CoreDataEpochOffset = 978307200

// File names inside a WhatsApp folder.
const (
	MainName = "ChatStorage.sqlite"
	LIDName  = "LID.sqlite"
	MediaDir = "Message"
)

// Table names.
const (
	TChat       = "ZWACHATSESSION"
	TMessage    = "ZWAMESSAGE"
	TMedia      = "ZWAMEDIAITEM"
	TMember     = "ZWAGROUPMEMBER"
	TPushName   = "ZWAPROFILEPUSHNAME"
	TMetadata   = "Z_METADATA"
	TLIDAccount = "ZWAZACCOUNT"
)

// Required lists the tables the tool cannot work without.
var Required = []string{TChat, TMessage}

type column struct {
	name string
	typ  string
}

type table struct {
	name string
	cols []column
}

// tables is the modelled schema. Columns beyond those named in the brief (such as
// ZUNREADCOUNT) exist so the tool is shown to ignore what it does not need.
var tables = []table{
	{TMetadata, []column{{"Z_VERSION", "INTEGER PRIMARY KEY"}, {"Z_UUID", "VARCHAR"}}},
	{TChat, []column{
		{"Z_PK", "INTEGER PRIMARY KEY"}, {"ZCONTACTJID", "VARCHAR"}, {"ZPARTNERNAME", "VARCHAR"},
		{"ZSESSIONTYPE", "INTEGER"}, {"ZUNREADCOUNT", "INTEGER"}, {"ZARCHIVED", "INTEGER"}}},
	{TMessage, []column{
		{"Z_PK", "INTEGER PRIMARY KEY"}, {"ZCHATSESSION", "INTEGER"}, {"ZTEXT", "VARCHAR"},
		{"ZMESSAGEDATE", "TIMESTAMP"}, {"ZISFROMME", "INTEGER"}, {"ZMESSAGETYPE", "INTEGER"},
		{"ZMEDIAITEM", "INTEGER"}, {"ZGROUPMEMBER", "INTEGER"}, {"ZFROMJID", "VARCHAR"},
		{"ZSTANZAID", "VARCHAR"}, {"ZMESSAGESTATUS", "INTEGER"}}},
	{TMedia, []column{
		{"Z_PK", "INTEGER PRIMARY KEY"}, {"ZMEDIALOCALPATH", "VARCHAR"}, {"ZTITLE", "VARCHAR"},
		{"ZVCARDSTRING", "VARCHAR"}, {"ZFILESIZE", "INTEGER"}}},
	{TMember, []column{
		{"Z_PK", "INTEGER PRIMARY KEY"}, {"ZCHATSESSION", "INTEGER"}, {"ZMEMBERJID", "VARCHAR"},
		{"ZCONTACTNAME", "VARCHAR"}}},
	{TPushName, []column{
		{"Z_PK", "INTEGER PRIMARY KEY"}, {"ZJID", "VARCHAR"}, {"ZPUSHNAME", "VARCHAR"}}},
}

// Session types as observed. Anything else is "other" to the tool.
const (
	SessionDirect  = 0
	SessionGroup   = 1
	SessionStatus  = 3 // status/broadcast lists: neither direct nor group
	SessionChannel = 5 // channels; the value is assumed, any other number behaves as "other"
)

// Message types as observed. They may change with app updates.
const (
	TypeText     = 0
	TypeImage    = 1
	TypeVideo    = 2
	TypeAudio    = 3
	TypeContact  = 4
	TypeDocument = 8
	TypeSystem   = 10
	TypeDeleted  = 14
	TypeUnknown  = 999 // a type nobody has seen: must not crash anything
)
