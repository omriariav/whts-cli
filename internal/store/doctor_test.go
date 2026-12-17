package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/snapshot"
)

func tempRoot(t *testing.T) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "temp ?#% space")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", root)
	t.Cleanup(func() {
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Errorf("snapshot leak: %v %v", entries, err)
		}
	})
}

func TestDoctorWAL(t *testing.T) {
	for _, wal := range []fixture.WALMode{fixture.WALClean, fixture.WALUncheckpointed} {
		t.Run([]string{"closed", "open"}[wal], func(t *testing.T) {
			spec := fixture.Spec{WAL: wal, LID: fixture.LIDPresent, StoreUUID: "private-store-marker",
				Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{
					{}, {WALOnly: true, Text: fixture.Ptr(fixture.WALOnlyText)},
				}}}}
			f := fixture.Build(t, spec)
			tempRoot(t)
			before := e2e.Record(t, f.Dir)
			r, err := Doctor(t.Context(), f.Dir)
			e2e.AssertSame(t, f.Dir, before)
			if err != nil {
				t.Fatalf("doctor: %v, %+v", err, r)
			}
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			const want = `{"access":true,"chat_storage":true,"lid":"ok","schema_ok":true,"missing_required":[],"missing_optional":[],"chats":1,"messages":2,"has_store_id":true}`
			if string(b) != want {
				t.Fatalf("unexpected JSON: %s", b)
			}
		})
	}
}

func TestSchema(t *testing.T) {
	for _, tc := range []struct {
		name               string
		spec               fixture.Spec
		required, optional []string
	}{
		{"missing table", fixture.Spec{}.WithoutTable(fixture.TMessage), []string{"ZWAMESSAGE"}, nil},
		{"missing columns", fixture.Spec{}.WithoutColumn(fixture.TChat, "ZCONTACTJID").WithoutColumn(fixture.TMessage, "ZISFROMME"),
			[]string{"ZWACHATSESSION.ZCONTACTJID", "ZWAMESSAGE.ZISFROMME"}, nil},
		{"optional", fixture.Spec{}.WithoutTable(fixture.TMetadata, fixture.TMember).WithoutColumn(fixture.TMessage, "ZSTANZAID").WithoutColumn(fixture.TMedia, "ZTITLE"),
			nil, []string{"ZWAGROUPMEMBER", "ZWAMEDIAITEM.ZTITLE", "ZWAMESSAGE.ZSTANZAID", "Z_METADATA"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture.Build(t, tc.spec)
			tempRoot(t)
			r, err := Doctor(t.Context(), f.Dir)
			var want error
			if len(tc.required) > 0 {
				want = ErrSchema
			}
			if !errors.Is(err, want) || r.SchemaOK != (want == nil) ||
				!slices.Equal(r.MissingRequired, tc.required) || !slices.Equal(r.MissingOptional, tc.optional) {
				t.Fatalf("schema: %+v, %v", r, err)
			}
			if r.Chats == nil || *r.Chats != 0 || (r.Messages == nil) != slices.Contains(tc.required, fixture.TMessage) {
				t.Fatalf("wrong count availability: %+v", r)
			}
			if r.HasStoreID == slices.Contains(tc.optional, fixture.TMetadata) {
				t.Fatalf("wrong identity flag: %+v", r)
			}
		})
	}
}

func TestLID(t *testing.T) {
	for mode, want := range map[fixture.LIDMode]string{
		fixture.LIDNone: "absent", fixture.LIDPresent: "ok",
		fixture.LIDMalformed: "unrecognised", fixture.LIDBadSchema: "unrecognised", fixture.LIDNoTable: "unrecognised",
	} {
		t.Run([]string{"absent", "valid", "malformed", "no table", "missing columns"}[mode], func(t *testing.T) {
			f := fixture.Build(t, fixture.Spec{LID: mode, StoreUUID: "   "})
			tempRoot(t)
			r, err := Doctor(t.Context(), f.Dir)
			if err != nil || !r.SchemaOK || r.LID != want || r.HasStoreID {
				t.Fatalf("mode %d: %+v, %v", mode, r, err)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		f := fixture.Build(t, fixture.Spec{})
		if err := os.Mkdir(filepath.Join(f.Dir, snapshot.LID), 0700); err != nil {
			t.Fatal(err)
		}
		tempRoot(t)
		r, err := Doctor(t.Context(), f.Dir)
		if err != nil || r.LID != "unreadable" {
			t.Fatalf("%+v %v", r, err)
		}
	})
}

func TestFailures(t *testing.T) {
	dir := t.TempDir()
	tempRoot(t)
	for _, path := range []string{filepath.Join(dir, "missing"), dir} {
		r, err := Doctor(t.Context(), path)
		if !errors.Is(err, snapshot.ErrMissing) || r.Access != (path == dir) || r.ChatStorage || r.SchemaOK ||
			r.Chats != nil || r.Messages != nil || r.MissingRequired == nil || r.MissingOptional == nil {
			t.Fatalf("missing: %+v %v", r, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, snapshot.ChatStorage), []byte(strings.Repeat("private-content-", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Doctor(t.Context(), dir)
	if !errors.Is(err, ErrSchema) || !r.ChatStorage || r.SchemaOK || r.Messages != nil {
		t.Fatalf("malformed: %+v %v", r, err)
	}
}

func TestReadOnlyAndCancellation(t *testing.T) {
	f := fixture.Build(t, fixture.Spec{})
	tempRoot(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := withDB(ctx, f.Dir, snapshot.ChatStorage, func(db *sql.DB) error {
		if _, err := db.ExecContext(ctx, "DELETE FROM ZWAMESSAGE"); err == nil {
			t.Fatal("writable snapshot connection")
		}
		rows, err := db.QueryContext(ctx, "WITH RECURSIVE n(x) AS (VALUES (?) UNION ALL SELECT x+? FROM n) SELECT x FROM n", 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			t.Fatal("no first row")
		}
		cancel()
		for rows.Next() {
		}
		return dbError(ctx, rows.Err())
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Build a stale but structurally valid WAL index from the same generation,
// then append committed rows. Only the detached fixture gets a bad index.
func TestUntrustedSHM(t *testing.T) {
	live := fixture.OpenLive(t, fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Messages: []fixture.Message{{WALOnly: true}}},
	}})
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	stale := read(live.MainPath() + "-shm")
	live.Append(t, 3)
	for _, kind := range []string{"stale", "corrupt", "absent"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			main := filepath.Join(dir, snapshot.ChatStorage)
			write := func(suffix string, data []byte) {
				t.Helper()
				if err := os.WriteFile(main+suffix, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, suffix := range []string{"", "-wal"} {
				write(suffix, read(live.MainPath()+suffix))
			}
			switch kind {
			case "stale":
				write("-shm", stale)
			case "corrupt":
				write("-shm", []byte("broken index"))
			}
			tempRoot(t)
			before := e2e.Record(t, dir)
			r, err := Doctor(t.Context(), dir)
			e2e.AssertSame(t, dir, before)
			if err != nil || r.Messages == nil || *r.Messages != 4 {
				b, _ := json.Marshal(r)
				t.Fatalf("WAL visibility: %s, %v", b, err)
			}
		})
	}
}

func TestReadOnlySource(t *testing.T) {
	spec := fixture.Standard()
	spec.WAL = fixture.WALUncheckpointed
	f := fixture.Build(t, spec)
	e2e.ReadOnlyTree(t, f.Dir)
	tempRoot(t)
	e2e.AssertUnchanged(t, f.Dir, func() {
		r, err := Doctor(t.Context(), f.Dir)
		if err != nil || !r.SchemaOK || r.LID != "ok" {
			t.Fatalf("read-only source: %+v %v", r, err)
		}
	})
}

func TestDeniedFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can bypass directory permissions")
	}
	f := fixture.Build(t, fixture.Spec{})
	if err := os.Chmod(f.Dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(f.Dir, 0700); err != nil {
			t.Error(err)
		}
	})
	tempRoot(t)
	r, err := Doctor(t.Context(), f.Dir)
	if !errors.Is(err, snapshot.ErrAccess) || r.Access || r.ChatStorage || r.Chats != nil || r.Messages != nil ||
		strings.Contains(err.Error(), f.Dir) || !strings.Contains(err.Error(), "Full Disk Access") {
		t.Fatalf("denied: %+v %v", r, err)
	}
}
