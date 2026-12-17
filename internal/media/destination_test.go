package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/e2e"
)

func TestDestinationGuard(t *testing.T) {
	base := t.TempDir()
	db := filepath.Join(base, "Source")
	sub := filepath.Join(db, "Message", "nested")
	must(t, os.MkdirAll(sub, 0700))
	linked := filepath.Join(base, "linked")
	must(t, os.Symlink(sub, linked))
	alias := filepath.Join(base, "alias")
	must(t, os.Symlink(db, alias))
	file := filepath.Join(base, "file")
	must(t, os.WriteFile(file, nil, 0600))
	paths := []string{db, alias, sub, linked, filepath.Join(sub, "new"), filepath.Join(linked, "new"), filepath.Join(db, "new"), file, file + "/new", base + "/missing/new", base + "/bad\x00path", ""}
	if _, err := os.Stat(filepath.Join(base, "source")); err == nil {
		paths = append(paths, filepath.Join(base, "source", "new"))
	}
	// Cleaning this string before resolving the link would put it outside.
	paths = append(paths, linked+"/../new")
	before := e2e.Record(t, base)
	for _, out := range paths {
		err := WithDestination(t.Context(), alias, out, nil, func(*Destination) error { t.Fatal("unsafe destination accepted"); return nil })
		if !errors.Is(err, ErrDestination) || strings.Contains(err.Error(), base) {
			t.Fatalf("destination error: %v", err)
		}
	}
	e2e.AssertSame(t, base, before)
}

func TestOutputDirectory(t *testing.T) {
	db := t.TempDir()
	base := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(base, alias))
	sentinel := errors.New("stop")
	for _, out := range []string{base, alias, alias + "/new/", alias + "/new"} {
		err := WithDestination(t.Context(), db, out, nil, func(*Destination) error { return sentinel })
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(base, "new"))
	must(t, err)
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("expected a private directory")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = WithDestination(ctx, db, alias+"/cancelled", nil, func(*Destination) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "cancelled")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a directory after cancellation")
	}
}

func TestUnverifiableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can bypass permissions")
	}
	db := t.TempDir()
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	must(t, os.Mkdir(child, 0700))
	defer func() { must(t, os.Chmod(parent, 0700)) }()
	never := func(*Destination) error { t.Fatal("unverified destination accepted"); return nil }
	must(t, os.Chmod(parent, 0100))
	for _, out := range []string{child, filepath.Join(parent, "new")} {
		err := WithDestination(t.Context(), db, out, nil, never)
		if !errors.Is(err, ErrDestination) {
			t.Fatalf("unreadable ancestor: %v", err)
		}
	}
	must(t, os.Chmod(parent, 0))
	err := WithDestination(t.Context(), db, t.TempDir(), []string{child}, never)
	if !errors.Is(err, ErrDestination) {
		t.Fatalf("unverifiable protected root: %v", err)
	}
}
