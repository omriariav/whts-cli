package e2e

// End-to-end tests of `whts export-media`: copies only, nothing written inside the
// source folder (also through symlinks), never an overwrite, hostile names stay
// inside --out, an interrupted copy leaves no partial file under a final name.
//
// Every run goes through doExport(): the source folder is byte-identical afterwards,
// stderr holds neither fixture data nor the --out path, nothing is written to HOME
// or the working directory, no private copy is left.

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omriariav/whts-cli/internal/fixture"
)

type exportItem struct {
	MessageID  string  `json:"message_id"`
	ChatID     string  `json:"chat_id"`
	Status     string  `json:"status"`
	OutputPath *string `json:"output_path"`
	SizeBytes  *int64  `json:"size_bytes"`
}

type exportList struct {
	SchemaVersion int          `json:"schema_version"`
	Command       string       `json:"command"`
	Items         []exportItem `json:"items"`
	Count         int          `json:"count"`
	Truncated     bool         `json:"truncated"`
	Complete      bool         `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

// doExport runs `export-media <selector> --out <dest>` with the proofs every command
// must pass. The Result is returned as is; callers check the exit code.
func doExport(t *testing.T, f *fixture.Fixture, selector, dest string, extra ...string) Result {
	t.Helper()
	env := newEnv(t)
	before := Record(t, f.Dir)
	args := append([]string{"--format", "json", "--db-dir", f.Dir, "export-media", selector, "--out", dest}, extra...)
	res := env.run(t, args...)
	AssertSame(t, f.Dir, before)
	env.assertQuiet(t)
	AssertNoLeak(t, append(f.Secrets(), dest), "stderr", res.Stderr)
	return res
}

func mustExport(t *testing.T, f *fixture.Fixture, selector, dest string, extra ...string) exportList {
	t.Helper()
	res := doExport(t, f, selector, dest, extra...)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
	}
	return parseExport(t, res.Stdout)
}

func parseExport(t *testing.T, stdout string) exportList {
	t.Helper()
	var l exportList
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%.300s", err, stdout)
	}
	if l.SchemaVersion != 1 || l.Command != "export-media" || !l.Complete || l.Error != nil || l.Count != len(l.Items) {
		t.Fatalf("envelope = %+v", l)
	}
	return l
}

func statusCount(items []exportItem) map[string]int {
	m := map[string]int{}
	for _, it := range items {
		m[it.Status]++
	}
	return m
}

// composed folds the decomposed spelling used by the fixture into the composed one,
// which is what a normalisation-insensitive volume does.
var composed = strings.NewReplacer("e\u0301", "\u00e9")

// copiable is how many of the export chat's attachments are different files the
// tool may copy; refused is how many it refuses by name.
func exportCounts() (copiable, refused int) {
	for _, c := range fixture.ExportCases {
		if c.Refused {
			refused++
		}
	}
	return len(fixture.ExportCases) - 1 - refused, refused // the identical pair is one file
}

func copiableCount() int { c, _ := exportCounts(); return c }

func refusedCount() int { _, r := exportCounts(); return r }

func newDest(t *testing.T) string { return filepath.Join(t.TempDir(), "out") }

// destFiles returns name -> content of the regular files directly inside dir, and
// fails if there is anything else (directories, links, devices).
func destFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			t.Errorf("%q in the destination is not a regular file (%v)", e.Name(), e.Type())
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

// assertSafeName checks a name the tool chose: it stays one path component and
// carries nothing a terminal or a shell option parser could act on.
func assertSafeName(t *testing.T, name string) {
	t.Helper()
	switch {
	case name == "" || name == "." || name == "..":
		t.Errorf("unusable name %q", name)
	case !utf8.ValidString(name):
		t.Errorf("name %q is not valid UTF-8", name)
	case len(name) > 255:
		t.Errorf("name of %d bytes is too long for a file system", len(name))
	case strings.ContainsAny(name, "/\x00"):
		t.Errorf("name %q holds a separator or NUL", name)
	case strings.HasPrefix(name, "."):
		t.Errorf("name %q is hidden", name)
	case strings.HasPrefix(name, "-"):
		t.Errorf("name %q can be read as an option", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			t.Errorf("name %q holds the character U+%04X", name, r)
			return
		}
	}
}

func TestExportChatCopiesEverythingOnce(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	dest := newDest(t)
	l := mustExport(t, f, fixture.JIDExport, dest)

	// One result per attachment, in message order: 21 distinct files, one identical
	// to an earlier one, one stored path without a file (missing) and one row without
	// a stored path (pending).
	n := len(fixture.ExportCases)
	copiable, refused := exportCounts()
	if len(l.Items) != n+2 {
		t.Fatalf("%d results, want %d", len(l.Items), n+2)
	}
	if got := statusCount(l.Items); got["copied"] != copiable || got["exists"] != 1 || got["refused"] != refused || got["missing"] != 1 || got["pending"] != 1 || len(got) != 5 {
		t.Errorf("statuses = %v", got)
	}
	for i, it := range l.Items {
		if it.ChatID != fixture.JIDExport || it.MessageID == "" {
			t.Errorf("item %d: %+v", i, it)
		}
		if i >= n && it.Status != []string{"missing", "pending"}[i-n] {
			t.Errorf("item %d has status %s", i, it.Status)
		}
		if i >= n && (it.OutputPath != nil || it.SizeBytes != nil) {
			t.Errorf("item %d: a %s attachment has a path or size: %+v", i, it.Status, it)
		}
	}
	// The identical pair is items n-3 (copied) and n-2 (exists); the last case is the locked file.
	if l.Items[n-3].Status != "copied" || l.Items[n-2].Status != "exists" {
		t.Errorf("identical pair: %s then %s, want copied then exists", l.Items[n-3].Status, l.Items[n-2].Status)
	}

	// The destination: created 0700, only regular 0600 files, safe names, no overwrites.
	if st, err := os.Stat(dest); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("destination: %v, %v", st, err)
	}
	files := destFiles(t, dest)
	if len(files) != copiable {
		t.Fatalf("%d files, want %d", len(files), copiable)
	}
	byContent := map[string]string{}
	for name, content := range files {
		assertSafeName(t, name)
		st, _ := os.Stat(filepath.Join(dest, name))
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%q has mode %v, want 0600 (the executable source file must not stay executable)", name, st.Mode().Perm())
		}
		byContent[content] = name
	}
	if len(byContent) != copiable {
		t.Errorf("%d distinct contents in the destination, want %d: a file was overwritten or duplicated", len(byContent), copiable)
	}
	// Every result names a real file of that size; output_path is --out as typed plus the name.
	for _, it := range l.Items {
		if it.Status != "copied" && it.Status != "exists" {
			continue
		}
		if it.OutputPath == nil || it.SizeBytes == nil || path.Dir(*it.OutputPath) != filepath.ToSlash(dest) {
			t.Errorf("result %+v", it)
			continue
		}
		content, ok := files[path.Base(*it.OutputPath)]
		if !ok || int64(len(content)) != *it.SizeBytes {
			t.Errorf("result %q: size_bytes %d, file has %d bytes (present: %v)", path.Base(*it.OutputPath), *it.SizeBytes, len(content), ok)
		}
	}
	// Each source file arrived once, whatever its name was, with its extension kept.
	for _, c := range fixture.ExportCases {
		name, ok := byContent[c.Content]
		if c.Refused {
			if ok {
				t.Errorf("%q is refused but was copied as %q", c.Path, name)
			}
			continue
		}
		if !ok {
			t.Errorf("content %q was not copied", c.Content)
			continue
		}
		if ext := strings.ToLower(path.Ext(strings.TrimSpace(c.Path))); ext == ".jpg" || ext == ".exe" {
			if !strings.HasSuffix(strings.ToLower(name), ext) {
				t.Errorf("the extension %s of %q was lost: %q", ext, c.Path, name)
			}
		}
	}
	// What the volume treats as one name decides what may not coexist. Ask it: on a
	// case-sensitive volume photo.jpg and PHOTO.JPG are two files and the tool is
	// right to keep both names; on one that folds them, a second copy under the
	// same folded name would have replaced the first, and byContent above already
	// proved that no source file was lost.
	foldCase, foldNorm := probeVolume(t, filepath.Dir(dest))
	seen := map[string]string{}
	for name := range files {
		key := name
		if foldNorm {
			key = composed.Replace(key)
		}
		if foldCase {
			key = strings.ToLower(key)
		}
		if other, dup := seen[key]; dup {
			t.Errorf("%q and %q are one name on this volume (case folds: %v, normalisation folds: %v)", name, other, foldCase, foldNorm)
		}
		seen[key] = name
	}
}

// probeVolume reports whether names that differ only in case, and separately only
// in Unicode normalisation (composed or decomposed accent), refer to one file in dir.
func probeVolume(t testing.TB, dir string) (foldCase, foldNorm bool) {
	t.Helper()
	probe := filepath.Join(dir, "probe-"+strconv.Itoa(os.Getpid()))
	must(t, os.Mkdir(probe, 0o700))
	defer func() { _ = os.RemoveAll(probe) }()
	refers := func(create, look string) bool {
		must(t, os.WriteFile(filepath.Join(probe, create), []byte("x"), 0o600))
		_, err := os.Stat(filepath.Join(probe, look))
		return err == nil
	}
	foldCase = refers("probe-a.txt", "PROBE-A.TXT")
	foldNorm = refers("caf\u00e9.txt", "cafe\u0301.txt")
	return foldCase, foldNorm
}

// A second run copies nothing; a changed or foreign file is never replaced.
func TestExportNeverOverwrites(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	dest := newDest(t)
	first := mustExport(t, f, fixture.JIDExport, dest)
	tree := Record(t, dest)

	second := mustExport(t, f, fixture.JIDExport, dest)
	if got := statusCount(second.Items); got["copied"] != 0 || got["exists"] != len(fixture.ExportCases)-refusedCount() || got["missing"] != 1 || got["pending"] != 1 {
		t.Errorf("second run statuses = %v", got)
	}
	if d := Diff(tree, Record(t, dest)); len(d) != 0 {
		t.Errorf("the second run changed the destination: %v", d)
	}
	for i := range first.Items {
		if first.Items[i].OutputPath != nil && (second.Items[i].OutputPath == nil || *second.Items[i].OutputPath != *first.Items[i].OutputPath) {
			t.Errorf("item %d moved between runs: %v -> %v", i, first.Items[i].OutputPath, second.Items[i].OutputPath)
		}
	}

	// Someone changes a copy; the next export must not touch it.
	var victim string
	for name, content := range destFiles(t, dest) {
		if content == fixture.ExportCases[0].Content {
			victim = name
		}
	}
	vp := filepath.Join(dest, victim)
	if err := os.WriteFile(vp, []byte("changed by someone else"), 0o600); err != nil {
		t.Fatal(err)
	}
	tree = Record(t, dest)
	third := mustExport(t, f, fixture.JIDExport, dest)
	after := Record(t, dest)
	if tree[victim] != after[victim] {
		t.Errorf("the changed file was touched: %+v -> %+v", tree[victim], after[victim])
	}
	if len(after) != len(tree)+1 || third.Items[0].Status != "copied" || *third.Items[0].OutputPath == vp {
		t.Errorf("the export of the original did not get a new name: %+v, %d -> %d entries", third.Items[0], len(tree), len(after))
	}
	for name, e := range tree {
		if name != victim && name != "." && after[name] != e {
			t.Errorf("%q changed", name)
		}
	}
}

// Names already taken in the destination, including by symlinks, are left alone.
func TestExportLeavesExistingEntriesAlone(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	dest := newDest(t)
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	// A different file under a name the export wants, and links to files that must stay as they are.
	decoy := filepath.Join(dest, "photo.jpg")
	must(t, os.WriteFile(decoy, []byte("somebody else's photo"), 0o640))
	toOutside := filepath.Join(dest, "CON.jpg")
	must(t, os.Symlink(f.OutsideFile(), toOutside))
	toDatabase := filepath.Join(dest, "caf\u00e9.jpg")
	must(t, os.Symlink(f.MainPath(), toDatabase))
	dangling := filepath.Join(dest, "run.exe")
	must(t, os.Symlink(filepath.Join(dest, "no-such-target"), dangling))
	unrelated := filepath.Join(dest, "notes.txt")
	must(t, os.WriteFile(unrelated, []byte("mine"), 0o600))
	before := Record(t, dest)

	l := mustExport(t, f, fixture.JIDExport, dest)
	after := Record(t, dest)
	for _, name := range []string{"photo.jpg", "CON.jpg", "caf\u00e9.jpg", "run.exe", "notes.txt"} {
		if before[name] != after[name] {
			t.Errorf("%q was changed: %+v -> %+v", name, before[name], after[name])
		}
	}
	if b, _ := os.ReadFile(f.OutsideFile()); string(b) != fixture.OutsideSecret {
		t.Error("the file behind a symlink in the destination was written through")
	}
	if _, err := os.Stat(filepath.Join(dest, "no-such-target")); err == nil {
		t.Error("a dangling symlink in the destination was written through")
	}
	if got := statusCount(l.Items); got["copied"] != copiableCount() || got["exists"] != 1 {
		t.Errorf("statuses = %v: every attachment still arrives, under another name", got)
	}
	// Each source content exists somewhere in the destination as a regular file.
	have := map[string]bool{}
	for _, e := range destFilesFollowNone(t, dest) {
		have[e] = true
	}
	for _, c := range fixture.ExportCases {
		if !c.Refused && !have[c.Content] {
			t.Errorf("content %q is nowhere in the destination", c.Content)
		}
	}
}

// destFilesFollowNone returns the contents of the regular files (not links) in dir.
func destFilesFollowNone(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
		}
	}
	return out
}

func TestExportDestinationRules(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	tmp := t.TempDir()
	linkTo := func(name, target string) string {
		p := filepath.Join(tmp, name)
		must(t, os.Symlink(target, p))
		return p
	}

	// Inside the WhatsApp folder, however it is spelled: refused, nothing created.
	insideDirs := map[string]string{
		"the folder itself":       f.Dir,
		"the media root":          f.MediaRoot(),
		"a subdirectory":          filepath.Join(f.MediaRoot(), "Media"),
		"a new directory in it":   filepath.Join(f.Dir, "new-dir"),
		"a new one deeper in it":  filepath.Join(f.MediaRoot(), "Media", "export-1a", "new"),
		"symlink to the folder":   linkTo("to-source", f.Dir),
		"symlink to the media":    linkTo("to-media", f.MediaRoot()),
		"symlink to a symlink":    linkTo("to-link", filepath.Join(tmp, "to-media")),
		"under a symlinked path":  filepath.Join(tmp, "to-media", "new-below-link"),
		"dot-dot into the folder": f.Dir + "/Message/../new-dotdot",
		"dot-dot via a symlink":   filepath.Join(tmp, "to-media") + "/../new-via-link",
	}
	for name, out := range insideDirs {
		t.Run("refused: "+name, func(t *testing.T) {
			res := doExport(t, f, fixture.JIDExport, out)
			if res.Exit != 2 || errCode(res.Stderr) != "invalid_argument" || res.Stdout != "" {
				t.Fatalf("exit %d, code %q, stdout %q", res.Exit, errCode(res.Stderr), res.Stdout)
			}
		})
	}
	// APFS and HFS+ are case-insensitive: another spelling of the same folder.
	t.Run("refused: case alias of the folder", func(t *testing.T) {
		alias := strings.ToUpper(f.Dir)
		a, errA := os.Stat(f.Dir)
		b, errB := os.Stat(alias)
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Skip("this volume is case-sensitive")
		}
		if res := doExport(t, f, fixture.JIDExport, filepath.Join(alias, "Message")); res.Exit != 2 {
			t.Fatalf("exit %d", res.Exit)
		}
	})

	// Not usable as a destination.
	t.Run("refused: missing parent", func(t *testing.T) {
		out := filepath.Join(tmp, "no-such-parent", "out")
		if res := doExport(t, f, fixture.JIDExport, out); res.Exit != 2 || errCode(res.Stderr) != "invalid_argument" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		if _, err := os.Stat(filepath.Dir(out)); err == nil {
			t.Error("the missing parent was created")
		}
	})
	t.Run("refused: a file", func(t *testing.T) {
		file := filepath.Join(tmp, "a-file")
		must(t, os.WriteFile(file, []byte("x"), 0o600))
		if res := doExport(t, f, fixture.JIDExport, file); res.Exit != 2 {
			t.Fatalf("exit %d", res.Exit)
		}
		if b, _ := os.ReadFile(file); string(b) != "x" {
			t.Error("the file was changed")
		}
	})
	t.Run("refused: empty and missing --out", func(t *testing.T) {
		if res := doExport(t, f, fixture.JIDExport, ""); res.Exit != 2 {
			t.Errorf("--out \"\": exit %d", res.Exit)
		}
		env := newEnv(t)
		res := env.run(t, "--db-dir", f.Dir, "export-media", fixture.JIDExport)
		if res.Exit != 2 || res.Stdout != "" {
			t.Errorf("no --out: exit %d, stdout %q", res.Exit, res.Stdout)
		}
		AssertNoLeak(t, f.Secrets(), "stderr", res.Stderr)
		res = env.run(t, "--db-dir", f.Dir, "export-media", "--out", filepath.Join(tmp, "o"))
		if res.Exit != 2 {
			t.Errorf("no selector: exit %d", res.Exit)
		}
	})
	t.Run("a directory that is not writable: an I/O error, nothing created", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root: permissions do not stop writes")
		}
		out := filepath.Join(tmp, "locked-dir")
		must(t, os.Mkdir(out, 0o500))
		t.Cleanup(func() { _ = os.Chmod(out, 0o700) })
		res := doExport(t, f, fixture.JIDExport, out)
		if res.Exit != 1 || errCode(res.Stderr) != "io" {
			t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%d entries created in a directory that cannot be written", len(entries))
		}
	})

	// Allowed.
	t.Run("a symlink to a directory elsewhere", func(t *testing.T) {
		target := filepath.Join(tmp, "real-target")
		must(t, os.Mkdir(target, 0o700))
		link := linkTo("to-target", target)
		l := mustExport(t, f, fixture.JIDExport, link)
		if len(destFiles(t, target)) != copiableCount() {
			t.Errorf("%d files in the real target", len(destFiles(t, target)))
		}
		for _, it := range l.Items {
			if it.OutputPath != nil && !strings.HasPrefix(*it.OutputPath, link+"/") {
				t.Errorf("output_path %q does not start with --out as typed", *it.OutputPath)
			}
		}
	})
	t.Run("a relative --out and an existing directory with other files", func(t *testing.T) {
		out := filepath.Join(tmp, "existing")
		must(t, os.Mkdir(out, 0o755))
		must(t, os.WriteFile(filepath.Join(out, "mine.txt"), []byte("mine"), 0o600))
		before := Record(t, out)
		mustExport(t, f, fixture.JIDExport, out)
		after := Record(t, out)
		if before["mine.txt"] != after["mine.txt"] {
			t.Error("an unrelated file was touched")
		}
		if st, _ := os.Stat(out); st.Mode().Perm() != 0o755 {
			t.Errorf("an existing directory's mode was changed to %v", st.Mode().Perm())
		}
	})
}

type messageList struct {
	Items []struct {
		ID         string `json:"id"`
		Attachment *struct {
			Status string `json:"status"`
		} `json:"attachment"`
	} `json:"items"`
}

func listMessages(t *testing.T, f *fixture.Fixture, chat string) messageList {
	t.Helper()
	env := newEnv(t)
	res := env.run(t, "--format", "json", "--db-dir", f.Dir, "messages", chat)
	if res.Exit != 0 {
		t.Fatalf("messages: exit %d, stderr %q", res.Exit, res.Stderr)
	}
	var l messageList
	if err := json.Unmarshal([]byte(res.Stdout), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

// export agrees with messages about what an attachment is, and a message id and a
// chat select the same files.
func TestExportSelectors(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	msgs := listMessages(t, f, fixture.JIDExport)

	whole := newDest(t)
	all := mustExport(t, f, fixture.JIDExport, whole)

	oneByOne := newDest(t)
	for i, m := range msgs.Items {
		l := mustExport(t, f, m.ID, oneByOne)
		if len(l.Items) != 1 || l.Items[0].MessageID != m.ID {
			t.Fatalf("message %s: %+v", m.ID, l.Items)
		}
		if m.Attachment != nil && m.Attachment.Status != "available" && l.Items[0].Status != m.Attachment.Status {
			t.Errorf("message %s is %s in `messages` and %s in `export-media`", m.ID, m.Attachment.Status, l.Items[0].Status)
		}
		if i < len(all.Items) && all.Items[i].MessageID != m.ID {
			t.Errorf("result %d is message %s, want %s: results are in message order", i, all.Items[i].MessageID, m.ID)
		}
	}
	a, b := destFiles(t, whole), destFiles(t, oneByOne)
	if len(a) != len(b) {
		t.Fatalf("%d files by chat, %d by message", len(a), len(b))
	}
	for name, content := range a {
		if b[name] != content {
			t.Errorf("%q differs between the two ways of selecting", name)
		}
	}

	// A message without an attachment, and a chat without any: success, zero results.
	alice := listMessages(t, f, fixture.JIDAlice)
	plain := alice.Items[0].ID // a text message
	if l := mustExport(t, f, plain, newDest(t)); len(l.Items) != 0 {
		t.Errorf("a text message gave %d results", len(l.Items))
	}
	if l := mustExport(t, f, fixture.JIDTypedText, newDest(t)); len(l.Items) != 0 {
		t.Errorf("a chat without attachments gave %d results", len(l.Items))
	}
	// Unknown selectors: not found, and the selector is not echoed.
	for _, sel := range []string{"99999999", "12125550199-no-such@g.us", "No Such Chat"} {
		res := doExport(t, f, sel, newDest(t))
		if res.Exit != 6 || res.Stdout != "" {
			t.Errorf("%q: exit %d, stdout %q", sel, res.Exit, res.Stdout)
		}
		AssertNoLeak(t, []string{sel}, "stderr", res.Stderr)
	}
}

// The hostile stored paths: refused, nothing leaves the media root, and the file a
// path points at outside the folder is nowhere in the destination.
func TestExportHostileStoredPaths(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	msgs := listMessages(t, f, fixture.JIDMallory)
	dest := newDest(t)
	start := time.Now()
	l := mustExport(t, f, fixture.JIDMallory, dest)
	if time.Since(start) > 20*time.Second {
		t.Error("the export took long: was a FIFO opened?")
	}
	if len(l.Items) != len(msgs.Items) {
		t.Fatalf("%d results for %d messages", len(l.Items), len(msgs.Items))
	}
	got := statusCount(l.Items)
	// Only dots..ok.jpg is a real file inside the media root; seven stored paths are
	// refused (absolute, two .., NUL, symlink out, directory, FIFO); two rows have no path.
	if got["copied"] != 1 || got["refused"] != 7 || got["pending"] != 2 || len(got) != 3 {
		t.Errorf("statuses = %v", got)
	}
	for _, it := range l.Items {
		if it.Status == "refused" && (it.OutputPath != nil || it.SizeBytes != nil) {
			t.Errorf("a refused attachment has a path or size: %+v", it)
		}
	}
	files := destFiles(t, dest)
	if len(files) != 1 {
		t.Errorf("%d files in the destination: %v", len(files), slices.Collect(mapKeys(files)))
	}
	for name, content := range files {
		if strings.Contains(content, fixture.OutsideSecret) || strings.Contains(name, "secret") {
			t.Errorf("%q is the file outside the folder", name)
		}
	}
	// And in no other spelling: scan every byte under the destination's parent.
	_ = filepath.WalkDir(filepath.Dir(dest), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(fixture.OutsideSecret)) {
				t.Errorf("the outside file's content was found in %s", filepath.Base(p))
			}
		}
		return nil
	})
}

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// A file that cannot be opened for reading is only found out at export: refused,
// the others are still copied, exit 0.
func TestExportUnreadableSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permissions do not stop reads")
	}
	f := fixture.Build(t, fixture.Standard())
	locked := filepath.Join(f.MediaRoot(), "Media/export-3a/locked.jpg")
	env := newEnv(t)
	before := Record(t, f.Dir) // hashes content, so before the chmod
	must(t, os.Chmod(locked, 0))
	dest := newDest(t)
	res := env.run(t, "--format", "json", "--db-dir", f.Dir, "export-media", fixture.JIDExport, "--out", dest)
	must(t, os.Chmod(locked, 0o600))
	AssertSame(t, f.Dir, before)
	env.assertQuiet(t)
	AssertNoLeak(t, append(f.Secrets(), dest), "stderr", res.Stderr)
	if res.Exit != 0 || res.Stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.Exit, res.Stderr)
	}
	l := parseExport(t, res.Stdout)
	got := statusCount(l.Items)
	if got["refused"] != refusedCount()+1 || got["copied"] != copiableCount()-1 || got["exists"] != 1 {
		t.Errorf("statuses = %v", got)
	}
	for _, content := range destFiles(t, dest) {
		if content == "export-content-21" {
			t.Error("the unreadable file was copied")
		}
	}
}

// bigFile is a folder with one attachment of the given sparse size.
func bigFile(t *testing.T, size int64) *fixture.Fixture {
	t.Helper()
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: "12125550190@s.whatsapp.net", Name: "Big File", Messages: []fixture.Message{
		{Date: fixture.At(0), Type: fixture.TypeDocument, Media: &fixture.Media{
			Path: fixture.Ptr("Media/big/big.jpg"), Size: size, File: fixture.FileRegular, SparseSize: size}},
	}}}}
	return fixture.Build(t, spec)
}

func (e Env) startExport(t *testing.T, f *fixture.Fixture, dest string) *proc {
	t.Helper()
	return e.start(t, "--format", "json", "--db-dir", f.Dir, "export-media", "12125550190@s.whatsapp.net", "--out", dest)
}

// waitForCopyToStart waits until something with data is in the destination: the
// temporary file of a copy in progress.
func waitForCopyToStart(t *testing.T, dest string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if entries, err := os.ReadDir(dest); err == nil {
			for _, e := range entries {
				if st, err := os.Stat(filepath.Join(dest, e.Name())); err == nil && st.Size() > 0 {
					return
				}
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the copy did not start within 30 s")
}

func TestExportInterruptedCopyLeavesNoPartialFile(t *testing.T) {
	if testing.Short() {
		t.Skip("copies a 512 MiB file")
	}
	const size = 512 << 20
	f := bigFile(t, size)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			env := newEnv(t)
			dest := newDest(t)
			before := Record(t, f.Dir)
			p := env.startExport(t, f, dest)
			waitForCopyToStart(t, dest)
			must(t, p.cmd.Process.Signal(sig))
			if code := p.waitExit(t, 30*time.Second); code != 130 {
				t.Fatalf("exit %d, want 130", code)
			}
			if entries, _ := os.ReadDir(dest); len(entries) != 0 {
				t.Errorf("%d entries left in the destination after an interrupted copy (a partial file or its temporary)", len(entries))
			}
			AssertSame(t, f.Dir, before)
			env.assertQuiet(t)
			AssertNoLeak(t, append(f.Secrets(), dest), "stderr", p.stderr.String())
		})
	}
	t.Run("SIGKILL: a temporary file may stay, a final name never holds a partial copy", func(t *testing.T) {
		env := newEnv(t)
		dest := newDest(t)
		before := Record(t, f.Dir)
		p := env.startExport(t, f, dest)
		waitForCopyToStart(t, dest)
		must(t, p.cmd.Process.Kill())
		p.waitExit(t, 30*time.Second)
		entries, _ := os.ReadDir(dest)
		for _, e := range entries {
			if e.Name() == "big.jpg" {
				t.Errorf("big.jpg exists after a kill in the middle of the copy")
			}
		}
		// The next run completes the job.
		res := env.run(t, "--format", "json", "--db-dir", f.Dir, "export-media", "12125550190@s.whatsapp.net", "--out", dest)
		if res.Exit != 0 {
			t.Fatalf("rerun: exit %d, stderr %q", res.Exit, res.Stderr)
		}
		l := parseExport(t, res.Stdout)
		if len(l.Items) != 1 || l.Items[0].Status != "copied" || *l.Items[0].SizeBytes != size {
			t.Fatalf("rerun: %+v", l.Items)
		}
		src, dst := Record(t, filepath.Join(f.MediaRoot(), "Media/big")), Record(t, dest)
		if src["big.jpg"].SHA256 != dst["big.jpg"].SHA256 {
			t.Error("the finished copy differs from the source")
		}
		AssertSame(t, f.Dir, before)
	})
}

// The reader goes away: exit 0 and every file in the destination is complete.
func TestExportStdoutClosedEarly(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	env := newEnv(t)
	dest := newDest(t)
	before := Record(t, f.Dir)
	p := env.start(t, "--format", "json", "--db-dir", f.Dir, "export-media", fixture.JIDExport, "--out", dest)
	_ = p.stdout.Close()
	if code := p.waitExit(t, 30*time.Second); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, p.stderr.String())
	}
	contents := map[string]bool{}
	for _, c := range fixture.ExportCases {
		contents[c.Content] = true
	}
	for name, content := range destFiles(t, dest) {
		if !contents[content] {
			t.Errorf("%q holds %q: not a complete copy of any source file", name, content)
		}
	}
	AssertSame(t, f.Dir, before)
	env.assertQuiet(t)
	AssertNoLeak(t, append(f.Secrets(), dest), "stderr", p.stderr.String())
}

func TestExportMemory(t *testing.T) {
	skipUnlessMeasurable(t)
	const size = 256 << 20
	f := bigFile(t, size)
	env := newEnv(t)
	dest := newDest(t)
	peak := env.peakRSSOf(t, 1, "--db-dir", f.Dir, "export-media", "12125550190@s.whatsapp.net", "--out", dest)
	t.Logf("exporting a %d MiB file: peak RSS %.1f MiB", size/mib, float64(peak)/mib)
	if peak > limitOtherPeak {
		t.Errorf("peak %.1f MiB, limit %d MiB: is the file read into memory?", float64(peak)/mib, limitOtherPeak/mib)
	}
	if st, err := os.Stat(filepath.Join(dest, "big.jpg")); err != nil || st.Size() != size {
		t.Errorf("copy: %v, %v", st, err)
	}
}

// WhatsApp's own folders under the user's home are protected whether or not they
// are the --db-dir: --db-dir may point at a copy while --out points into the real
// thing. The home here is the test's private one, never the real home.
func TestExportRefusesOtherWhatsAppFolders(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	for _, rel := range []string{
		"Library/Group Containers/group.net.whatsapp.WhatsApp.shared",
		"Library/Containers/net.whatsapp.WhatsApp",
	} {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			env := newEnv(t)
			protected := filepath.Join(env.Home, filepath.FromSlash(rel))
			must(t, os.MkdirAll(filepath.Join(protected, "Message", "Media"), 0o700))
			must(t, os.WriteFile(filepath.Join(protected, "ChatStorage.sqlite"), []byte("not the tool's to touch"), 0o600))
			link := filepath.Join(t.TempDir(), "to-protected")
			must(t, os.Symlink(protected, link))
			outs := map[string]string{
				"the folder itself":         protected,
				"a subdirectory":            filepath.Join(protected, "Message"),
				"a new directory in it":     filepath.Join(protected, "new-dir"),
				"a new one deeper in it":    filepath.Join(protected, "Message", "Media", "new"),
				"a symlink to it":           link,
				"a new directory by a link": filepath.Join(link, "new-via-link"),
				"dot-dot into it":           filepath.Join(protected, "Message") + "/../new-dotdot",
			}
			homeBefore, dbBefore := Record(t, env.Home), Record(t, f.Dir)
			for name, out := range outs {
				res := env.run(t, "--format", "json", "--db-dir", f.Dir, "export-media", fixture.JIDExport, "--out", out)
				if res.Exit != 2 || errCode(res.Stderr) != "invalid_argument" || res.Stdout != "" {
					t.Errorf("%s: exit %d, code %q, stdout %q", name, res.Exit, errCode(res.Stderr), res.Stdout)
				}
				AssertNoLeak(t, append(f.Secrets(), out), "stderr", res.Stderr)
			}
			AssertSame(t, env.Home, homeBefore)
			AssertSame(t, f.Dir, dbBefore)
			env.assertNoSnapshots(t)
		})
	}
}

// A destination that cannot be proved to lie outside the WhatsApp folders is
// refused, never guessed at: an ancestor that can be entered but not read hides
// what the path resolves to.
func TestExportRefusesUnverifiableAncestor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permissions do not stop reads")
	}
	f := fixture.Build(t, fixture.Standard())
	parent := filepath.Join(t.TempDir(), "locked")
	child := filepath.Join(parent, "existing")
	must(t, os.MkdirAll(child, 0o700))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	must(t, os.Chmod(parent, 0o100)) // may be entered, not listed
	for name, out := range map[string]string{"an existing directory": child, "a new directory": filepath.Join(parent, "new")} {
		t.Run(name, func(t *testing.T) {
			res := doExport(t, f, fixture.JIDExport, out)
			if res.Exit != 2 || errCode(res.Stderr) != "invalid_argument" || res.Stdout != "" {
				t.Fatalf("exit %d, code %q, stdout %q", res.Exit, errCode(res.Stderr), res.Stdout)
			}
		})
	}
	must(t, os.Chmod(parent, 0o700))
	entries, _ := os.ReadDir(parent)
	if len(entries) != 1 || entries[0].Name() != "existing" {
		t.Errorf("the refused runs left %d entries in the parent", len(entries))
	}
	if inner, _ := os.ReadDir(child); len(inner) != 0 {
		t.Errorf("%d files were written into the existing directory", len(inner))
	}
}
