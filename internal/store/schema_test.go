package store

import (
	"database/sql"
	"errors"

	"path/filepath"
	"slices"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/snapshot"
)

// These deliberately incompatible schemas exercise SQLite identifier
// matching. An unrelated object must never become a source of report names.
func TestSchemaWhitelist(t *testing.T) {
	dir := t.TempDir()
	tempRoot(t)
	db, err := sql.Open("sqlite", fixture.DSN(filepath.Join(dir, snapshot.ChatStorage), ""))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `
		CREATE TABLE zwachatsession(z_pk, zcontactjid, zpartnername, "ZſESSIONTYPE");
		CREATE TABLE unlisted_data(Z_PK, ZCHATSESSION, ZTEXT, ZMESSAGEDATE, ZISFROMME);
		CREATE VIEW ZWAMESSAGE AS SELECT * FROM unlisted_data;
		CREATE TABLE Z_METADATA(Z_UUID);
		CREATE TABLE ZWAGROUPMEMBER(ZMEMBERJID, ZCONTACTNAME);
		CREATE TABLE ZWAMEDIAITEM(ZMEDIALOCALPATH, ZTITLE, ZVCARDSTRING, ZFILESIZE);
		INSERT INTO Z_METADATA VALUES (?), (?)`, "first", "second")
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("fixture: %v %v", err, closeErr)
	}
	r, err := Doctor(t.Context(), dir)
	want := []string{"ZWACHATSESSION.ZSESSIONTYPE", "ZWAMESSAGE"}
	optional := []string{"ZWAGROUPMEMBER.Z_PK", "ZWAMEDIAITEM.Z_PK", "ZWAPROFILEPUSHNAME"}
	if !errors.Is(err, ErrSchema) || !slices.Equal(r.MissingRequired, want) || !slices.Equal(r.MissingOptional, optional) || r.Messages != nil || r.HasStoreID {
		t.Fatalf("unexpected schema result: %+v %v", r, err)
	}
}

func TestJoinKeys(t *testing.T) {
	for table, col := range map[string]string{"ZWAMEDIAITEM": "ZTITLE", "ZWAGROUPMEMBER": "ZMEMBERJID"} {
		s := schema{table: {col: true}}
		if s.has(table, col) {
			t.Fatal("usable column without join key")
		}
		s[table]["Z_PK"] = true
		if !s.has(table, col) {
			t.Fatal("unusable column with join key")
		}
	}
}

func TestCallbackErrorPassesThrough(t *testing.T) {
	f := fixture.Build(t, fixture.Spec{})
	tempRoot(t)
	sentinel := errors.New("output closed")
	err := withDB(t.Context(), f.Dir, snapshot.ChatStorage, func(*sql.DB) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("callback error changed: %v", err)
	}
}
