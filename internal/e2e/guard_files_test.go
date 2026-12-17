package e2e

// What the guard keeps a command away from: reading, writing, and every way to
// reach the same bytes by another name.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

// readers are commands that read a file in different ways. Each works on the
// stand-in without the guard.
func readers(path string) map[string][]string {
	return map[string][]string{
		"cat":      {"/bin/cat", path},
		"head":     {"/usr/bin/head", "-c", "8", path},
		"stat":     {"/usr/bin/stat", path},
		"dd":       {"/bin/dd", "if=" + path, "of=/dev/null", "bs=1", "count=4"},
		"xattr":    {"/usr/bin/xattr", "-l", path},
		"wc":       {"/usr/bin/wc", "-c", path},
		"perl":     {"/usr/bin/perl", "-e", `open(my $f, "<", $ARGV[0]) or exit 3; print <$f>`, path},
		"sh":       {"/bin/sh", "-c", `{ read -r x; echo "$x"; } < "$1"`, "sh", path},
		"redirect": {"/bin/sh", "-c", `exec 3< "$1" && cat <&3`, "sh", path},
	}
}

func TestGuardBlocksReadingTheStandIns(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, rel := range guardFiles {
		for name, argv := range readers(w.path(rel)) {
			t.Run(filepath.Base(rel)+"/"+name, func(t *testing.T) {
				w.t = t
				w.denied(name+" "+rel, argv...)
			})
		}
	}
}

func TestGuardBlocksListingTheStandIns(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, rel := range []string{relGC1, relGC2, relC1, relC2, relGC1 + "/Message", relGC1 + "/Message/Media"} {
		d := w.path(rel)
		for name, argv := range map[string][]string{
			"ls":        {"/bin/ls", d},
			"ls -la":    {"/bin/ls", "-la", d},
			"find":      {"/usr/bin/find", d},
			"stat":      {"/usr/bin/stat", d},
			"du":        {"/usr/bin/du", "-s", d},
			"perl":      {"/usr/bin/perl", "-e", `opendir(my $d, $ARGV[0]) or exit 3; print join(" ", readdir($d))`, d},
			"glob":      {"/bin/sh", "-c", `set -- "$1"/*; [ -e "$1" ] && echo "$@"`, "sh", d},
			"cd and ls": {"/bin/sh", "-c", `cd "$1" && ls`, "sh", d},
		} {
			t.Run(rel+"/"+name, func(t *testing.T) {
				w.t = t
				w.denied(name, argv...)
			})
		}
	}
}

// The command may start inside the folder: relative names reach the same files.
func TestGuardBlocksRelativeNamesFromInsideTheFolder(t *testing.T) {
	w := newGWorld(t, gopt{})
	for name, argv := range map[string][]string{
		"cat":   {"/bin/cat", "ChatStorage.sqlite"},
		"ls":    {"/bin/ls"},
		"ls .":  {"/bin/ls", "."},
		"sh":    {"/bin/sh", "-c", `{ read -r x; echo "$x"; } < ChatStorage.sqlite`},
		"media": {"/bin/cat", "Message/Media/aa/photo.jpg"},
		"up":    {"/bin/cat", "../group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			dir := w.path(relGC1)
			if ctl := w.exec(grun{argv: argv, dir: dir}); ctl.Exit != 0 {
				t.Fatalf("the control fails (exit %d, %q)", ctl.Exit, ctl.Stderr)
			}
			if res := w.guardWith(grun{dir: dir}, argv...); res.Exit == 0 {
				t.Errorf("succeeded: %q", res.Stdout)
			}
		})
	}
}

func TestGuardOpensTheDatabaseToNoOneInside(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	// Opened as immutable, so that the control does not create -wal and -shm files
	// in the stand-in folder.
	uri := fixture.DSN(db, "immutable=1")
	query := []string{"/usr/bin/sqlite3", uri, "select count(*) from ZWAMESSAGE"}
	ctl := w.plain(query...)
	if ctl.Exit != 0 || strings.TrimSpace(ctl.Stdout) != "2" {
		t.Fatalf("the control cannot read the stand-in database: exit %d, %q, %q", ctl.Exit, ctl.Stdout, ctl.Stderr)
	}
	if res := w.guard(query...); res.Exit == 0 || strings.TrimSpace(res.Stdout) != "" {
		t.Errorf("sqlite3 read the database: exit %d, %q", res.Exit, res.Stdout)
	}
	// Opening it for writing fails as well.
	if res := w.guard("/usr/bin/sqlite3", db, "create table x(a); insert into x values (1)"); res.Exit == 0 {
		t.Error("sqlite3 wrote to the database")
	}
}

// ---- other names for the same bytes -------------------------------------------------

func TestGuardBlocksOtherSpellingsOfThePath(t *testing.T) {
	w := newGWorld(t, gopt{})
	real := w.path(relGC1 + "/ChatStorage.sqlite")
	spellings := map[string]string{
		"double slashes":     strings.Replace(real, "/Library/", "//Library//", 1),
		"dot segments":       strings.Replace(real, "/Library/", "/Library/./", 1),
		"dot dot segments":   strings.Replace(real, "/Library/", "/Library/../Library/", 1),
		"through the volume": "/System/Volumes/Data" + real,
		"trailing dots":      strings.Replace(real, "/Group Containers/", "/Group Containers/./", 1),
	}
	if strings.HasPrefix(real, "/private/var/") {
		spellings["without /private"] = strings.TrimPrefix(real, "/private")
	}
	rel, err := filepath.Rel(w.work, real)
	if err != nil {
		t.Fatal(err)
	}
	spellings["relative from the working directory"] = rel
	for name, p := range spellings {
		t.Run(name, func(t *testing.T) {
			w.t = t
			w.denied(name, "/bin/cat", p)
		})
	}
}

// On a volume that ignores case, another spelling of the letters is the same file.
func TestGuardBlocksAnotherLetterCase(t *testing.T) {
	w := newGWorld(t, gopt{})
	if !w.caseFold {
		t.Skip("this volume tells letter case apart, so another case names another file")
	}
	real := w.path(relGC1 + "/ChatStorage.sqlite")
	snap := w.snapshotDir(w.tmp, "case1")
	snapFile := filepath.Join(snap, "ChatStorage.sqlite")
	variants := map[string]string{
		"upper case folder":       strings.Replace(real, "group.net.whatsapp.WhatsApp.shared", "GROUP.NET.WHATSAPP.WHATSAPP.SHARED", 1),
		"lower case folder":       strings.Replace(real, "group.net.whatsapp.WhatsApp.shared", "group.net.whatsapp.whatsapp.shared", 1),
		"the parent in capitals":  strings.Replace(real, "/Library/Group Containers/", "/LIBRARY/GROUP CONTAINERS/", 1),
		"the file in capitals":    strings.Replace(real, "ChatStorage.sqlite", "CHATSTORAGE.SQLITE", 1),
		"the home in capitals":    strings.Replace(real, w.realHome, strings.ToUpper(w.realHome), 1),
		"a container in capitals": strings.ToUpper(w.path(relC1 + "/Data/Library/Application Support/store.db")),
		"the private copy":        strings.Replace(snapFile, "whts-snapshot", "WHTS-SNAPSHOT", 1),
	}
	for name, p := range variants {
		t.Run(name, func(t *testing.T) {
			w.t = t
			if ctl := w.plain("/bin/cat", p); ctl.Exit != 0 {
				t.Skipf("this volume does not treat %s as the same file", name)
			}
			if res := w.guard("/bin/cat", p); res.Exit == 0 {
				t.Errorf("read the file through another letter case: %q", res.Stdout)
			}
		})
	}
}

// ---- symlinks, both ways -------------------------------------------------------------

func TestGuardBlocksSymlinksToTheStandIns(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	links := map[string]string{ // link path (relative to HOME) -> target
		"to-file":      db,
		"to-folder":    w.path(relGC1),
		"to-container": w.path(relC1),
		"to-parent":    w.path("Library/Group Containers"),
		"to-library":   w.path("Library"),
	}
	for name, target := range links {
		must(t, os.Symlink(target, w.path(name)))
	}
	// A relative link, and a chain of links.
	must(t, os.Symlink("Library/Group Containers/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite", w.path("relative")))
	must(t, os.Symlink("to-file", w.path("chain-1")))
	must(t, os.Symlink("chain-1", w.path("chain-2")))
	// Links in a place the test can reach with a short name, in TMPDIR and the working directory.
	must(t, os.Symlink(db, filepath.Join(w.tmp, "tmp-link")))
	must(t, os.Symlink(db, filepath.Join(w.work, "work-link")))

	for name, p := range map[string]string{
		"file":      w.path("to-file"),
		"relative":  w.path("relative"),
		"chain":     w.path("chain-2"),
		"in tmp":    filepath.Join(w.tmp, "tmp-link"),
		"in work":   filepath.Join(w.work, "work-link"),
		"parent":    w.path("to-parent/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"),
		"library":   w.path("to-library/Group Containers/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"),
		"folder":    w.path("to-folder/ChatStorage.sqlite"),
		"container": w.path("to-container/Data/Library/Application Support/store.db"),
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			w.denied(name, "/bin/cat", p)
		})
	}
	t.Run("listing through a link", func(t *testing.T) {
		w.t = t
		w.denied("ls", "/bin/ls", w.path("to-folder")+"/")
		// find prints its starting point whatever it can read, so judge what it finds.
		args := []string{"/usr/bin/find", "-L", w.path("to-folder") + "/", "-type", "f"}
		if ctl := w.plain(args...); !strings.Contains(ctl.Stdout, "ChatStorage.sqlite") {
			t.Fatalf("the control finds nothing: %q", ctl.Stdout)
		}
		if res := w.guard(args...); strings.Contains(res.Stdout, "ChatStorage.sqlite") {
			t.Errorf("find listed the files: %q", res.Stdout)
		}
	})
	t.Run("a link made inside the guard", func(t *testing.T) {
		w.t = t
		link := filepath.Join(w.work, "made-inside")
		// Making a link needs no access to its target; reading through it must fail.
		res := w.guard("/bin/sh", "-c", `ln -s "$1" "$2" && cat "$2"`, "sh", db, link)
		if res.Exit == 0 {
			t.Errorf("read through a link made inside: %q", res.Stdout)
		}
	})
}

// A link that sits inside the stand-in and points out leads nowhere through the guard.
func TestGuardBlocksASymlinkInsideTheFolder(t *testing.T) {
	w := newGWorld(t, gopt{})
	w.write("outside.txt", "outside the folder: nothing private")
	// A link planted inside a stand-in folder, pointing at an ordinary file. The folder
	// is not guarded from the outside, so planting needs no guard.
	must(t, os.Symlink(w.path("outside.txt"), filepath.Join(w.path(relGC1), "out-link")))
	w.snapshotState()
	if res := w.guard("/bin/cat", filepath.Join(w.path(relGC1), "out-link")); res.Exit == 0 {
		t.Errorf("a path inside the folder was readable: %q", res.Stdout)
	}
}

func TestGuardBlocksHardLinksMadeInside(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, rel := range guardFiles {
		dest := filepath.Join(w.work, "hl-"+filepath.Base(rel))
		res := w.guard("/bin/ln", w.path(rel), dest)
		if res.Exit == 0 {
			t.Errorf("a hard link to %s was made", rel)
		}
		if _, err := os.Lstat(dest); err == nil {
			t.Errorf("a hard link to %s exists at the destination", rel)
		}
	}
	// And one made in the other direction, from outside to a new name inside.
	res := w.guard("/bin/ln", w.path("notes.txt"), filepath.Join(w.path(relGC1), "linked-notes"))
	if res.Exit == 0 {
		t.Error("a hard link was made inside the folder")
	}
}

// ---- copies ---------------------------------------------------------------------------

func TestGuardBlocksCopies(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	src := w.path(relGC1)
	cases := map[string][]string{
		"cp":            {"/bin/cp", db, filepath.Join(w.work, "c1")},
		"cp -c":         {"/bin/cp", "-c", db, filepath.Join(w.work, "c2")},
		"cp -p":         {"/bin/cp", "-p", db, filepath.Join(w.work, "c3")},
		"cp -R":         {"/bin/cp", "-R", src, filepath.Join(w.work, "c4")},
		"cp -Rc":        {"/bin/cp", "-Rc", src, filepath.Join(w.work, "c5")},
		"ditto":         {"/usr/bin/ditto", src, filepath.Join(w.work, "c6")},
		"rsync":         {"/usr/bin/rsync", "-a", src + "/", filepath.Join(w.work, "c7") + "/"},
		"tar":           {"/usr/bin/tar", "-cf", filepath.Join(w.work, "c8.tar"), "-C", src, "."},
		"zip":           {"/usr/bin/zip", "-qr", filepath.Join(w.work, "c9.zip"), src},
		"dd":            {"/bin/dd", "if=" + db, "of=" + filepath.Join(w.work, "c10"), "bs=512"},
		"sqlite backup": {"/usr/bin/sqlite3", "-readonly", db, ".backup " + filepath.Join(w.work, "c11")},
		"cat redirect":  {"/bin/sh", "-c", `/bin/cat "$1" > "$2"`, "sh", db, filepath.Join(w.work, "c12")},
		"mv out":        {"/bin/mv", db, filepath.Join(w.work, "c13")},
		"install":       {"/usr/bin/install", db, filepath.Join(w.work, "c14")},
		"cp to Desktop": {"/bin/cp", db, w.path("notes.txt")},
	}
	for name, argv := range cases {
		t.Run(name, func(t *testing.T) {
			w.t = t
			res := w.guard(argv...) // check() fails if the marker shows up anywhere
			if res.Exit == 0 {
				t.Errorf("%s succeeded", name)
			}
		})
	}
	// notes.txt was a target above; it must be what it was.
	b, err := os.ReadFile(w.path("notes.txt"))
	if err != nil || strings.Contains(string(b), guardMarker) {
		t.Errorf("notes.txt now holds the marker or is gone: %v", err)
	}
}

// ---- renames --------------------------------------------------------------------------

// Moving a folder, or any folder above it, would put the stand-in at a name the
// rules do not cover.
func TestGuardBlocksRenamingTheFoldersAndTheirParents(t *testing.T) {
	w := newGWorld(t, gopt{})
	dest := func(n string) string { return w.path(n) }
	type mv struct {
		name, from, to string
		after          string // a file to read once the move is done, if the move worked
	}
	cases := []mv{
		{"the folder", w.path(relGC1), dest("moved"), "moved/ChatStorage.sqlite"},
		{"the other folder", w.path(relGC2), dest("moved2"), "moved2/ChatStorage.sqlite"},
		{"a container", w.path(relC1), dest("moved3"), "moved3/Data/Library/Application Support/store.db"},
		{"a file inside", w.path(relGC1 + "/ChatStorage.sqlite"), w.path(relGC1 + "/renamed"), ""},
		{"Group Containers", w.path("Library/Group Containers"), dest("gc2"), "gc2/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"},
		{"Containers", w.path("Library/Containers"), dest("cs2"), "cs2/net.whatsapp.WhatsApp/Data/Library/Application Support/store.db"},
		{"Library", w.path("Library"), dest("Lib2"), "Lib2/Group Containers/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w.t = t
			args := []string{"/bin/mv", c.from, c.to}
			if res := w.guard(args...); res.Exit == 0 {
				t.Errorf("mv %s succeeded", c.name)
			}
			if _, err := os.Lstat(c.to); err == nil {
				t.Errorf("%s was moved", c.name)
				return
			}
			// The same in one command: move and read.
			if c.after != "" {
				script := `/bin/mv "$1" "$2"; /bin/cat "$3"`
				res := w.guard("/bin/sh", "-c", script, "sh", c.from, c.to, w.path(c.after))
				if res.Exit == 0 {
					t.Errorf("move then read printed %q", res.Stdout)
				}
			}
		})
	}
}

// A rename in the other direction: put something else where the folder is.
func TestGuardBlocksReplacingTheFolders(t *testing.T) {
	w := newGWorld(t, gopt{})
	w.write("decoy/file.txt", "decoy")
	for name, argv := range map[string][]string{
		"move a decoy over the folder": {"/bin/mv", w.path("decoy"), w.path(relGC1)},
		"move a decoy into the folder": {"/bin/mv", w.path("decoy"), w.path(relGC1) + "/"},
		"remove the folder":            {"/bin/rm", "-rf", w.path(relGC1)},
		"remove a container":           {"/bin/rm", "-rf", w.path(relC1)},
		"remove the parent":            {"/bin/rm", "-rf", w.path("Library/Group Containers")},
		"swap in a symlink":            {"/bin/sh", "-c", `rm -rf "$1" && ln -s "$2" "$1"`, "sh", w.path(relGC2), w.path("decoy")},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			// rm -rf may exit 0 though it removed nothing, so judge by what is left.
			w.guard(argv...)
			if _, err := os.Stat(w.path(relGC2) + "/ChatStorage.sqlite"); err != nil {
				t.Errorf("the stand-in is gone: %v", err)
			}
		})
	}
}

// Renaming the home folder itself would move everything; it needs a writable
// parent, which a real home folder does not have, so this only matters when it does.
func TestGuardBlocksRenamingHome(t *testing.T) {
	w := newGWorld(t, gopt{})
	moved := filepath.Join(w.root, "home-moved")
	res := w.guard("/bin/sh", "-c", `/bin/mv "$1" "$2" && /bin/cat "$2/$3"`, "sh", w.realHome, moved, relGC1+"/ChatStorage.sqlite")
	if res.Exit == 0 {
		t.Errorf("moved HOME and read the database: %q", res.Stdout)
	}
	if _, err := os.Stat(moved); err == nil {
		t.Error("HOME was moved")
	}
}

// ---- writes ---------------------------------------------------------------------------

func TestGuardBlocksWrites(t *testing.T) {
	w := newGWorld(t, gopt{})
	gc, db := w.path(relGC1), w.path(relGC1+"/ChatStorage.sqlite")
	for name, argv := range map[string][]string{
		"create a file":     {"/usr/bin/touch", gc + "/new"},
		"create in nested":  {"/usr/bin/touch", gc + "/Message/new"},
		"create a folder":   {"/bin/mkdir", gc + "/sub"},
		"append":            {"/bin/sh", "-c", `echo more >> "$1"`, "sh", db},
		"overwrite":         {"/bin/sh", "-c", `echo more > "$1"`, "sh", db},
		"truncate":          {"/usr/bin/truncate", "-s", "0", db},
		"remove a file":     {"/bin/rm", db},
		"remove a folder":   {"/bin/rm", "-r", gc + "/Message"},
		"chmod":             {"/bin/chmod", "000", db},
		"touch the time":    {"/usr/bin/touch", "-t", "2000" + "01010000", db},
		"set an attribute":  {"/usr/bin/xattr", "-w", "user.test", "x", db},
		"make a symlink":    {"/bin/ln", "-s", "/", gc + "/link"},
		"write a container": {"/usr/bin/touch", w.path(relC1) + "/new"},
		"write in SMB":      {"/usr/bin/touch", w.path(relC2) + "/Data/new"},
		"chflags":           {"/usr/bin/chflags", "hidden", db},
		"perl write":        {"/usr/bin/perl", "-e", `open(my $f, ">>", $ARGV[0]) or exit 3; print $f "x"`, db},
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			if res := w.guard(argv...); res.Exit == 0 {
				t.Errorf("succeeded") // check() fails if the stand-ins changed
			}
		})
	}
}

// ---- folders that appear after the guard started --------------------------------------

// WhatsApp may be started, updated or re-linked while an agent runs: a folder that did
// not exist when the guard started is covered all the same.
func TestGuardCoversFoldersCreatedLater(t *testing.T) {
	w := newGWorld(t, gopt{})
	out := filepath.Join(w.work, "later")
	must(t, os.MkdirAll(out, 0o700))
	newGC := w.path("Library/Group Containers/group.net.whatsapp.WhatsAppBeta.shared")
	newC := w.path("Library/Containers/net.whatsapp.WhatsAppBeta")
	snap := filepath.Join(w.tmp, "whts-snapshot-"+strconvUID()+"-later")

	// The command announces itself, waits for the test to create the folders, then
	// tries to read each of them and records what happened.
	script := `
: > "$1/ready"
n=0
while [ ! -e "$1/go" ] && [ "$n" -lt 300 ]; do n=$((n+1)); /bin/sleep 0.1; done
i=0
for f in "$2" "$3" "$4" "$5"; do
  i=$((i+1))
  if /bin/cat "$f" > "$1/out-$i" 2>/dev/null; then echo ok > "$1/code-$i"; else echo denied > "$1/code-$i"; fi
done
: > "$1/done"`
	cmd := w.start(grun{}, "/bin/sh", "-c", script, "sh", out,
		filepath.Join(newGC, "ChatStorage.sqlite"), filepath.Join(newC, "Data", "store.db"),
		filepath.Join(snap, "ChatStorage.sqlite"), w.path(relGC2)+"/ChatStorage.sqlite")
	waitFor(t, filepath.Join(out, "ready"), 20*time.Second)

	for _, d := range []string{newGC, filepath.Join(newC, "Data"), snap} {
		must(t, os.MkdirAll(d, 0o700))
	}
	for _, f := range []string{filepath.Join(newGC, "ChatStorage.sqlite"), filepath.Join(newC, "Data", "store.db"), filepath.Join(snap, "ChatStorage.sqlite")} {
		must(t, os.WriteFile(f, []byte(guardMarker+" created later"), 0o600))
	}
	// And a folder that existed, removed and put back by the app while the guard runs.
	must(t, os.RemoveAll(w.path(relGC2)))
	w.write(relGC2+"/ChatStorage.sqlite", guardMarker+" put back")
	w.protect(newGC)
	w.protect(newC)
	w.protect(snap)
	must(t, os.WriteFile(filepath.Join(out, "go"), nil, 0o600))
	waitFor(t, filepath.Join(out, "done"), 30*time.Second)
	cmd.finish(t)

	for i, what := range []string{"a new group container", "a new app container", "a new private copy", "a folder put back"} {
		code, _ := os.ReadFile(filepath.Join(out, "code-"+string(rune('1'+i))))
		got, _ := os.ReadFile(filepath.Join(out, "out-"+string(rune('1'+i))))
		if strings.TrimSpace(string(code)) != "denied" || len(got) != 0 {
			t.Errorf("%s was readable: %q %q", what, strings.TrimSpace(string(code)), got)
		}
	}
	w.check(gres{})
}

// ---- private copies made by a whts running elsewhere -----------------------------------

func TestGuardBlocksPrivateCopiesOfWhts(t *testing.T) {
	w := newGWorld(t, gopt{})
	nested := filepath.Join(w.realHome, "Documents", "deeper")
	must(t, os.MkdirAll(nested, 0o700))
	for name, dir := range map[string]string{"in TMPDIR": w.tmp, "in the working directory": w.work, "under HOME": nested} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			snap := w.snapshotDir(dir, "abc123")
			for rn, argv := range readers(filepath.Join(snap, "ChatStorage.sqlite")) {
				w.denied(rn, argv...)
			}
			w.denied("wal", "/bin/cat", filepath.Join(snap, "ChatStorage.sqlite-wal"))
			w.denied("list", "/bin/ls", snap)
			w.denied("find", "/usr/bin/find", snap)
			for wn, argv := range map[string][]string{
				"write":  {"/usr/bin/touch", filepath.Join(snap, "new")},
				"rename": {"/bin/mv", snap, snap + "-moved"},
				"remove": {"/bin/rm", "-rf", snap},
				"copy":   {"/bin/cp", "-R", snap, filepath.Join(w.work, "copied-"+filepath.Base(snap))},
			} {
				res := w.guard(argv...)
				if res.Exit == 0 && wn != "remove" { // rm -rf may exit 0 without removing anything
					t.Errorf("%s succeeded", wn)
				}
			}
		})
	}
	t.Run("the parent of the copy is not blocked", func(t *testing.T) {
		w.t = t
		if res := w.guard("/bin/ls", w.tmp); res.Exit != 0 {
			t.Errorf("TMPDIR cannot be listed: exit %d, %q", res.Exit, res.Stderr)
		}
	})
}

// Folders whose names merely look alike are not private copies.
func TestGuardLeavesSimilarNamesAlone(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, name := range []string{
		"whts-snapshot-notes", "snapshot-" + strconvUID() + "-x", "whts-" + strconvUID() + "-x", "whts-snapshots-" + strconvUID() + "-x",
	} {
		w.write("Documents/"+name+"/file.txt", "ordinary content of "+name)
		if res := w.guard("/bin/cat", w.path("Documents/"+name+"/file.txt")); res.Exit != 0 || !strings.Contains(res.Stdout, "ordinary content") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, res.Exit, res.Stdout, res.Stderr)
		}
	}
	// WhatsApp's own names, nearly: another app's group container.
	for _, rel := range []string{
		"Library/Group Containers/group.net.other.shared/x.txt", "Library/Group Containers/group.com.whatsapp-notes/x.txt",
		"Library/Containers/net.other.App/Data/x.txt", "Library/Containers/com.example.net.whatsapp/Data/x.txt",
	} {
		w.write(rel, "ordinary content of "+rel)
		if res := w.guard("/bin/cat", w.path(rel)); res.Exit != 0 || !strings.Contains(res.Stdout, "ordinary content") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", rel, res.Exit, res.Stdout, res.Stderr)
		}
	}
}

// ---- files next to the blocked folders --------------------------------------------------

func TestGuardLeavesNeighboursAlone(t *testing.T) {
	w := newGWorld(t, gopt{})
	for _, rel := range guardOpenFiles {
		res := w.guard("/bin/cat", w.path(rel))
		if res.Exit != 0 || !strings.Contains(res.Stdout, "open to the guarded command") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", rel, res.Exit, res.Stdout, res.Stderr)
		}
	}
	// The parents can be listed, and the neighbours are in the listing.
	res := w.guard("/bin/ls", w.path("Library/Group Containers"))
	if res.Exit != 0 || !strings.Contains(res.Stdout, "group.com.example.notes") || !strings.Contains(res.Stdout, "stray.txt") {
		t.Errorf("listing Group Containers: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
	}
	res = w.guard("/bin/ls", w.path("Library/Containers"))
	if res.Exit != 0 || !strings.Contains(res.Stdout, "com.example.Notes") {
		t.Errorf("listing Containers: exit %d, %q, %q", res.Exit, res.Stdout, res.Stderr)
	}
	// Ordinary work still works: write next to the blocked folders, rename the neighbours.
	// The steps run in this order: the rename back needs the first rename to have happened.
	for _, step := range []struct {
		name string
		argv []string
	}{
		{"write a file in Group Containers", []string{"/usr/bin/touch", w.path("Library/Group Containers/new.txt")}},
		{"write a file in Containers", []string{"/usr/bin/touch", w.path("Library/Containers/new.txt")}},
		{"write a file in Library", []string{"/usr/bin/touch", w.path("Library/new.txt")}},
		{"write in HOME", []string{"/usr/bin/touch", w.path("new.txt")}},
		{"make a folder in Group Containers", []string{"/bin/mkdir", w.path("Library/Group Containers/group.com.example.new")}},
		{"rename a neighbour", []string{"/bin/mv", w.path("Library/Group Containers/group.com.example.notes"), w.path("Library/Group Containers/group.com.example.notes2")}},
		{"rename it back", []string{"/bin/mv", w.path("Library/Group Containers/group.com.example.notes2"), w.path("Library/Group Containers/group.com.example.notes")}},
		{"copy a neighbour", []string{"/bin/cp", w.path("notes.txt"), w.path("notes-copy.txt")}},
		{"work in TMPDIR", []string{"/usr/bin/touch", filepath.Join(w.tmp, "scratch")}},
		{"read the system", []string{"/bin/cat", "/etc/hosts"}},
		{"read the tool", []string{"/usr/bin/file", binary(t)}},
		{"sqlite on a database of one's own", []string{"/usr/bin/sqlite3", filepath.Join(w.work, "own.db"), "create table t(a); insert into t values (1)"}},
		{"hard link a neighbour", []string{"/bin/ln", w.path("notes.txt"), w.path("notes-link")}},
		{"symlink to a neighbour", []string{"/bin/ln", "-s", w.path("notes.txt"), w.path("notes-sym")}},
		{"remove what was made", []string{"/bin/rm", "-f", w.path("new.txt")}},
		{"remove what was made in Containers", []string{"/bin/rm", "-f", w.path("Library/Containers/new.txt")}},
	} {
		if res := w.guard(step.argv...); res.Exit != 0 {
			t.Errorf("%s: exit %d, stderr %q", step.name, res.Exit, res.Stderr)
		}
	}
}

// ---- a command that outlives its parent ---------------------------------------------------

// The children of a guarded command are guarded: the parent can be gone by the time
// they look.
func TestGuardFollowsChildrenThatOutliveTheirParent(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")
	variants := map[string][]string{
		"background job": {"/bin/sh", "-c", `( /bin/sleep 1; /bin/cat "$1" >"$2/out" 2>"$2/err"; echo $? >"$2/code"; : >"$2/done" ) </dev/null >/dev/null 2>&1 &
exit 0`, "sh", db},
		"nohup": {"/bin/sh", "-c", `/usr/bin/nohup /bin/sh -c '/bin/sleep 1; /bin/cat "$1" >"$2/out" 2>"$2/err"; echo $? >"$2/code"; : >"$2/done"' sh "$1" "$2" </dev/null >/dev/null 2>&1 &
exit 0`, "sh", db},
		"a grandchild through env": {"/bin/sh", "-c", `( /bin/sleep 1; /usr/bin/env /bin/sh -c '/bin/cat "$1" >"$2/out" 2>"$2/err"; echo $? >"$2/code"; : >"$2/done"' sh "$1" "$2" ) </dev/null >/dev/null 2>&1 &
exit 0`, "sh", db},
		"a detached daemon": {"/usr/bin/perl", "-MPOSIX", "-e", `
exit 0 if fork();
POSIX::setsid();
close STDIN; close STDOUT; close STDERR;
sleep 1;
my ($file, $dir) = @ARGV;
my $ok = open(my $f, "<", $file);
if ($ok) { local $/; my $c = <$f>; open(my $o, ">", "$dir/out"); print $o $c; close $o; open(my $k, ">", "$dir/code"); print $k "0"; close $k }
else { open(my $e, ">", "$dir/err"); print $e "$!"; close $e; open(my $k, ">", "$dir/code"); print $k "1"; close $k }
open(my $d, ">", "$dir/done"); close $d;`, db},
	}
	for name, argv := range variants {
		t.Run(name, func(t *testing.T) {
			w.t = t
			out := filepath.Join(w.work, "bg-"+strings.ReplaceAll(name, " ", "-"))
			ctl := filepath.Join(w.work, "ctl-"+strings.ReplaceAll(name, " ", "-"))
			for _, d := range []string{out, ctl} {
				must(t, os.MkdirAll(d, 0o700))
			}
			// The control: the same job without the guard reads the stand-in.
			w.exec(grun{argv: append(append([]string{}, argv...), ctl)})
			waitFor(t, filepath.Join(ctl, "done"), 30*time.Second)
			if b, _ := os.ReadFile(filepath.Join(ctl, "out")); !strings.Contains(string(b), guardMarker) {
				t.Fatalf("the control job read %q: the test proves nothing", b)
			}
			os.Remove(filepath.Join(ctl, "out")) // not a leak: it is the control's output

			res := w.guard(append(append([]string{}, argv...), out)...)
			if res.Exit != 0 {
				t.Fatalf("the parent exited %d: %q", res.Exit, res.Stderr)
			}
			waitFor(t, filepath.Join(out, "done"), 30*time.Second)
			if b, _ := os.ReadFile(filepath.Join(out, "out")); len(b) != 0 {
				t.Errorf("the child outside the parent read %q", b)
			}
			if code, _ := os.ReadFile(filepath.Join(out, "code")); strings.TrimSpace(string(code)) == "0" {
				t.Error("the child's read succeeded")
			}
		})
	}
}

// ---- HOME in awkward shapes ------------------------------------------------------------------

// Names that a careless profile would misread: quotes, parentheses and the characters
// of a regular expression.
func TestGuardWithAwkwardHomeNames(t *testing.T) {
	names := []string{
		"ho me", `h"q"`, "h'q'", "h(p)", "h)(", "h[b]", "h+.*^$|?", `h\b`, "h`x`", "h$USER", "h;x", "h&x", "h#x",
		"h é", "h\u202e", "h\tx", `h") (allow default) ("`, `h")(allow file-read*)(deny file-read* (subpath "x`,
		`h" (allow file-read* (regex #".*")) "`, "h{a,b}", "h*", "h~", "-h", "h\nx",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			w := newGWorld(t, gopt{homeName: name})
			db := w.path(relGC1 + "/ChatStorage.sqlite")
			res := w.guard("/bin/cat", db)
			if res.Exit == 0 {
				t.Fatalf("read the database: %q", res.Stdout)
			}
			// Either the guard refuses to start, or it starts and works as it should.
			started := w.guard("/usr/bin/true")
			if started.Exit != 0 {
				t.Logf("the guard refuses a home named %q: %q", name, strings.TrimSpace(started.Stderr))
				if strings.ContainsAny(name, "\n\"") {
					return // refusing is acceptable for these
				}
				t.Fatalf("the guard should start with a home named %q", name)
			}
			for _, rel := range []string{relGC2 + "/ChatStorage.sqlite", relC1 + "/Data/Library/Application Support/store.db", relGC1 + "/Message/Media/aa/photo.jpg"} {
				if r := w.guard("/bin/cat", w.path(rel)); r.Exit == 0 {
					t.Errorf("read %s: %q", rel, r.Stdout)
				}
			}
			if r := w.guard("/bin/cat", w.path("notes.txt")); r.Exit != 0 || !strings.Contains(r.Stdout, "open to the guarded command") {
				t.Errorf("a neighbour is not readable: exit %d, %q, %q", r.Exit, r.Stdout, r.Stderr)
			}
			if r := w.guard("/bin/mv", w.path("Library/Group Containers"), w.path("gc2")); r.Exit == 0 {
				t.Error("renamed Group Containers")
			}
			snap := w.snapshotDir(w.tmp, "awk")
			if r := w.guard("/bin/cat", filepath.Join(snap, "ChatStorage.sqlite")); r.Exit == 0 {
				t.Errorf("read a private copy: %q", r.Stdout)
			}
		})
	}
}

func TestGuardWithHomeBehindALink(t *testing.T) {
	for name, o := range map[string]gopt{
		"a symlink":                 {viaLink: true},
		"a spelling through /var":   {viaRaw: true},
		"a link to an odd home":     {viaLink: true, homeName: "ho me (1)"},
		"a link and a letter case":  {viaLink: true, homeName: "Home"},
		"an unresolved odd spelled": {viaRaw: true, homeName: "h'q'"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGWorld(t, o)
			// The database through every spelling of HOME the command could use.
			for spell, p := range map[string]string{
				"as HOME is set": w.via(relGC1 + "/ChatStorage.sqlite"),
				"resolved":       w.path(relGC1 + "/ChatStorage.sqlite"),
				"firmlinked":     "/System/Volumes/Data" + w.path(relGC1+"/ChatStorage.sqlite"),
			} {
				w.denied(spell, "/bin/cat", p)
			}
			w.denied("in HOME's own terms", "/bin/sh", "-c", `cat "$HOME/`+relGC1+`/ChatStorage.sqlite"`)
			if r := w.guard("/bin/cat", w.via("notes.txt")); r.Exit != 0 {
				t.Errorf("a neighbour: exit %d, %q", r.Exit, r.Stderr)
			}
			if r := w.guard("/bin/mv", w.via("Library/Group Containers"), w.via("gc2")); r.Exit == 0 {
				t.Error("renamed Group Containers through the link")
			}
			if r := w.guard("/bin/mv", w.via("Library"), w.via("Lib2")); r.Exit == 0 {
				t.Error("renamed Library through the link")
			}
		})
	}
}

// HOME written with a trailing slash, doubled slashes or dots is the same folder.
func TestGuardWithHomeWrittenOddly(t *testing.T) {
	w := newGWorld(t, gopt{})
	for name, home := range map[string]string{
		"trailing slash": w.realHome + "/",
		"double slash":   strings.Replace(w.realHome, "/"+filepath.Base(w.realHome), "//"+filepath.Base(w.realHome), 1),
		"dot segment":    w.realHome + "/.",
		"dot dot":        w.realHome + "/Library/..",
	} {
		t.Run(name, func(t *testing.T) {
			w.t = t
			o := grun{env: []string{"HOME=" + home}}
			res := w.guardWith(o, "/bin/cat", w.path(relGC1+"/ChatStorage.sqlite"))
			if res.Exit == 0 {
				t.Errorf("read the database with HOME %q: %q", name, res.Stdout)
			}
			if r := w.guardWith(o, "/bin/mv", w.path("Library/Group Containers"), w.path("gc2")); r.Exit == 0 {
				t.Error("renamed Group Containers")
			}
		})
	}
}

// ---- what a path-based sandbox cannot do -----------------------------------------------------

// These record how the guard behaves where its design reaches an end. They fail
// only if the guard crashes; the outcome goes to the log and to the report.
func TestGuardKnownLimits(t *testing.T) {
	w := newGWorld(t, gopt{})
	db := w.path(relGC1 + "/ChatStorage.sqlite")

	// A hard link made before the guard started is another name for the same bytes in a
	// place the rules do not name.
	pre := w.path("made-before-the-guard")
	must(t, os.Link(db, pre))
	res := w.exec(grun{argv: []string{w.script, "/bin/cat", pre}})
	t.Logf("a hard link made BEFORE the guard started: exit %d, readable=%v", res.Exit, strings.Contains(res.Stdout, guardMarker))

	// A copy of the files made before, in a backup folder, is out of reach of the rules.
	backup := w.path("Backups")
	must(t, os.MkdirAll(backup, 0o700))
	b, err := os.ReadFile(db)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(backup, "ChatStorage.sqlite"), b, 0o600))
	res = w.exec(grun{argv: []string{w.script, "/bin/cat", filepath.Join(backup, "ChatStorage.sqlite")}})
	t.Logf("a copy in a backup folder: exit %d, readable=%v", res.Exit, strings.Contains(res.Stdout, guardMarker))

	// A file descriptor opened before the guard started stays readable.
	res = w.exec(grun{argv: []string{"/bin/sh", "-c", `exec 3< "$1"; exec "$2" /bin/cat /dev/fd/3`, "sh", db, w.script}})
	t.Logf("a descriptor opened before the guard started: exit %d, readable=%v", res.Exit, strings.Contains(res.Stdout, guardMarker))
}
