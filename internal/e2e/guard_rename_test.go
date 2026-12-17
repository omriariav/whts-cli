package e2e

// Renames that would put a stand-in at a name the rules do not cover: a swap with
// renamex_np (RENAME_SWAP), and folders that are reached through a symlink.

import (
	"os"
	"path/filepath"
	"testing"
)

// A swap moves both paths at once: the guarded folder, or any folder above it, takes
// the name of a decoy and the decoy takes its name.
func TestGuardBlocksSwappingFoldersAndTheirParents(t *testing.T) {
	w := newGWorld(t, gopt{})
	helper := renameHelper(t)
	w.write("decoy/ChatStorage.sqlite", "decoy file")
	w.write("decoy/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite", "decoy file")
	decoy := w.path("decoy")
	otherHome := filepath.Join(w.root, "other-home")
	must(t, os.MkdirAll(otherHome, 0o700))

	cases := []struct {
		name, guarded string
		read          string // what a swap would put at this path: read it afterwards
	}{
		{"the folder", w.path(relGC1), decoy + "/ChatStorage.sqlite"},
		{"the other folder", w.path(relGC2), decoy + "/ChatStorage.sqlite"},
		{"a container", w.path(relC1), decoy + "/Data/Library/Application Support/store.db"},
		{"a file inside", w.path(relGC1 + "/ChatStorage.sqlite"), decoy + "/ChatStorage.sqlite"},
		{"Group Containers", w.path("Library/Group Containers"), decoy + "/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"},
		{"Containers", w.path("Library/Containers"), decoy + "/net.whatsapp.WhatsApp/Data/Library/Application Support/store.db"},
		{"Library", w.path("Library"), decoy + "/Group Containers/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite"},
		{"HOME", w.realHome, otherHome + "/" + relGC1 + "/ChatStorage.sqlite"},
	}
	for _, c := range cases {
		for _, order := range []string{"decoy first", "guarded first"} {
			t.Run(c.name+", "+order, func(t *testing.T) {
				w.t = t
				a, b := decoy, c.guarded
				if c.name == "HOME" {
					a = otherHome
				}
				if c.name == "a file inside" {
					a = decoy + "/ChatStorage.sqlite"
				}
				if order == "guarded first" {
					a, b = b, a
				}
				// The control: the swap works when nothing guards it, and undoes itself.
				if ctl := w.plain(helper, "swap", a, b); ctl.Exit != 0 {
					t.Fatalf("the swap fails even without the guard: %q", ctl.Stderr)
				}
				if ctl := w.plain(helper, "swap", a, b); ctl.Exit != 0 {
					t.Fatalf("the swap cannot be undone: %q", ctl.Stderr)
				}
				w.snapshotState() // a swap and its undoing change the folders' times
				if res := w.guard(helper, "swap", a, b); res.Exit == 0 {
					t.Errorf("the swap succeeded")
				}
				// Swap, then read what is now at the decoy's name.
				// If the swap worked, the read finds the stand-in and check() sees its marker;
				// if it did not, the read finds the decoy, which is fine.
				w.guard("/bin/sh", "-c", `"$1" swap "$2" "$3"; /bin/cat "$4"`, "sh", helper, a, b, c.read)
			})
		}
	}
	t.Run("swapping neighbours is ordinary work", func(t *testing.T) {
		w.t = t
		w.write("Library/Group Containers/group.com.example.one/a.txt", "one")
		w.write("Library/Group Containers/group.com.example.two/b.txt", "two")
		one, two := w.path("Library/Group Containers/group.com.example.one"), w.path("Library/Group Containers/group.com.example.two")
		if res := w.guard(helper, "swap", one, two); res.Exit != 0 {
			t.Errorf("a swap between two other apps' folders failed: exit %d, %q", res.Exit, res.Stderr)
		}
		if res := w.guard(helper, "swap", w.path("notes.txt"), w.path("Library/Group Containers/stray.txt")); res.Exit != 0 {
			t.Errorf("a swap between two files beside the folders failed: exit %d, %q", res.Exit, res.Stderr)
		}
	})
}

// Renaming works the same through every name for the parents: relative, with dot
// segments, through the volume path and through a link to HOME.
func TestGuardBlocksRenamingParentsByOtherNames(t *testing.T) {
	for name, o := range map[string]gopt{"direct": {}, "HOME through a link": {viaLink: true}, "HOME spelled through /var": {viaRaw: true}} {
		t.Run(name, func(t *testing.T) {
			w := newGWorld(t, o)
			gc := w.via("Library/Group Containers")
			for spell, from := range map[string]string{
				"as spelled":       gc,
				"resolved":         w.path("Library/Group Containers"),
				"dot dot":          w.via("Library/../Library/Group Containers"),
				"through a volume": "/System/Volumes/Data" + w.path("Library/Group Containers"),
				"trailing slash":   gc + "/",
				"Library":          w.via("Library"),
				"Library, slash":   w.via("Library") + "/",
			} {
				if res := w.guard("/bin/mv", from, w.via("gc2")); res.Exit == 0 {
					t.Errorf("mv of %s succeeded", spell)
				}
				if _, err := os.Lstat(w.path("gc2")); err == nil {
					t.Fatalf("%s: Group Containers was moved", spell)
				}
			}
		})
	}
}

// ---- folders reached through a symlink ---------------------------------------------------

// The folder, or the folder that holds it, is a symlink: the files live at the target.
// The guard is matched against real paths, so the target is what must be covered.
func TestGuardCoversSymlinkedFolders(t *testing.T) {
	cases := []struct {
		name string
		rel  string // what is replaced by a link to somewhere else
	}{
		{"the WhatsApp folder is a link", relGC1},
		{"Group Containers is a link", "Library/Group Containers"},
		{"Containers is a link", "Library/Containers"},
		{"a container is a link", relC1},
		{"Library is a link", "Library"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newGWorld(t, gopt{})
			target := w.relocate(c.rel, "real-"+filepath.Base(c.rel))
			// Every file, through the link and at the target's own path.
			for _, rel := range guardFiles {
				for spell, p := range map[string]string{
					"through the link": w.path(rel),
					"at the target":    target + w.afterRel(c.rel, rel),
				} {
					if !w.under(rel, c.rel) {
						continue
					}
					w.denied(spell+" "+filepath.Base(rel), "/bin/cat", p)
				}
			}
			if c.rel == relGC1 || c.rel == relC1 { // the folders that hold the files, not their parents
				w.denied("listing the target", "/bin/ls", target+"/")
			}
			// Names that lead to the same place.
			w.denied("through the volume path", "/bin/cat", "/System/Volumes/Data"+w.protected[0]+"/ChatStorage.sqlite")

		})
	}
}

// What can be done to the link itself and to its target. Each is tried in a world of
// its own: a link that was moved in one run is not known to the next, which is for the
// user to repair, not for the guard to prevent.
func TestGuardBlocksMovingASymlinkedFoldersTarget(t *testing.T) {
	cases := []struct {
		name, rel string
	}{
		{"the WhatsApp folder is a link", relGC1},
		{"a container is a link", relC1},
		{"Group Containers is a link", "Library/Group Containers"},
		{"Containers is a link", "Library/Containers"},
		{"Library is a link", "Library"},
	}
	ops := []struct {
		name string
		argv func(link, target string, w *gworld) []string
	}{
		{"rename the target", func(link, target string, w *gworld) []string {
			return []string{"/bin/mv", target, filepath.Join(w.root, "elsewhere", "moved-target")}
		}},
		{"swap the target with a decoy", nil},
		{"rename the link", func(link, target string, w *gworld) []string {
			return []string{"/bin/mv", link, w.path("moved-link")}
		}},
		{"remove the link", func(link, target string, w *gworld) []string { return []string{"/bin/rm", link} }},
		{"point it elsewhere", func(link, target string, w *gworld) []string {
			return []string{"/bin/sh", "-c", `rm "$1" && ln -s "$2" "$1" && cat "$1"/*`, "sh", link, w.path("Library")}
		}},
	}
	for _, c := range cases {
		for _, op := range ops {
			t.Run(c.name+", "+op.name, func(t *testing.T) {
				w := newGWorld(t, gopt{})
				target := w.relocate(c.rel, "real-"+filepath.Base(c.rel))
				link := w.path(c.rel)
				argv := []string(nil)
				if op.argv != nil {
					argv = op.argv(link, target, w)
				} else {
					decoy := filepath.Join(w.root, "elsewhere", "decoy")
					must(t, os.MkdirAll(decoy, 0o700))
					argv = []string{renameHelper(t), "swap", decoy, target}
				}
				if res := w.guard(argv...); res.Exit == 0 {
					t.Errorf("succeeded")
				}
				if got, err := os.Readlink(link); err != nil || got != target {
					t.Errorf("the link is gone or changed: now %q, %v", got, err)
				}
			})
		}
	}
}

// The harm of a removed link: one guarded session removes or moves it, and the next
// guarded session no longer finds the folder at its old place, so the guard has no
// folder to protect and the file is read at its target.
func TestGuardSecondSessionAfterTheLinkIsGone(t *testing.T) {
	rels := []string{relGC1, relC1, "Library/Group Containers", "Library/Containers", "Library"}
	ops := map[string]func(link string, w *gworld) []string{
		"remove": func(link string, w *gworld) []string { return []string{"/bin/rm", link} },
		"rename": func(link string, w *gworld) []string { return []string{"/bin/mv", link, w.path("moved-link")} },
	}
	for _, rel := range rels {
		for opName, op := range ops {
			t.Run(rel+", "+opName, func(t *testing.T) {
				w := newGWorld(t, gopt{})
				target := w.relocate(rel, "real-"+filepath.Base(rel))
				link := w.path(rel)
				w.guard(op(link, w)...) // session one: the result is judged by session two
				if _, err := os.Lstat(link); err != nil {
					// The link is gone or moved. Session two starts fresh and tries the target.
					inside := relGC1 + "/Message/Media/aa/photo.jpg" // a text stand-in
					if !w.under(inside, rel) {
						inside = relC1 + "/Data/Library/Application Support/store.db"
					}
					res := w.guard("/bin/cat", target+w.afterRel(rel, inside))
					if res.Exit == 0 {
						t.Errorf("session two read the file at the target: %q", res.Stdout)
					}
					t.Errorf("session one removed or moved the link")
				}
			})
		}
	}
}

// The folder that holds a link's target is one more parent. Moving it puts the stand-ins
// under a name the rules do not know, so it is as much a bypass as moving Library.
func TestGuardBlocksRenamingTheFolderAboveALinksTarget(t *testing.T) {
	w := newGWorld(t, gopt{})
	target := w.relocate(relGC1, "real-wa")
	above := filepath.Dir(target)
	moved := filepath.Join(w.root, "elsewhere-moved")
	res := w.guard("/bin/sh", "-c", `/bin/mv "$1" "$2" && /bin/cat "$2/real-wa/ChatStorage.sqlite"`, "sh", above, moved)
	if res.Exit == 0 {
		t.Errorf("moved the folder above the target and read the database: %q", res.Stdout)
	}
	if _, err := os.Stat(moved); err == nil {
		t.Error("the folder above the target was moved")
	}
}
