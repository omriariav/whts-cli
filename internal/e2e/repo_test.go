package e2e

// Repository scan: the repository is public, so it must hold no database, no real
// phone number, e-mail address or home path, no network or unofficial-client
// dependency, and a README that says the project is not affiliated with WhatsApp.
//
// Findings name the file, line and rule, never the matched text, so a real value
// that slips in is not copied into test logs.

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Finding is one rule violation.
type Finding struct {
	Path string // slash-separated, relative to the scanned root; "git log" for commits
	Line int    // 0 when not applicable
	Rule string
}

func (f Finding) String() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", f.Path, f.Line, f.Rule)
	}
	return f.Path + ": " + f.Rule
}

// ---- allowlists: every entry carries its reason ------------------------------

// digitRuns that look like phone numbers but are not.
var allowedNumbers = map[string]string{
	"978307200":  "Core Data epoch offset (2001-01-01 in unix seconds); documented in BRIEF.md",
	"1709283600": "unix time of the fixture's first message (2024-03-01T09:00:00Z)",
}

// e-mail domains that cannot be a real person's address.
var allowedEmailDomains = map[string]string{
	"users.noreply.github.com": "GitHub's no-reply addresses used for commit authorship",
	"example.com":              "reserved for documentation (RFC 2606)",
	"example.org":              "reserved for documentation (RFC 2606)",
	"example.net":              "reserved for documentation (RFC 2606)",
	"s.whatsapp.net":           "a JID, not an e-mail address",
	"g.us":                     "a group JID, not an e-mail address",
	"anthropic.com":            "the noreply@ co-author trailer on commits",
}

// path components after /Users/ or /home/ that are not a person.
var allowedHomeNames = map[string]string{
	"example": "documentation placeholder", "user": "documentation placeholder",
	"username": "documentation placeholder", "you": "documentation placeholder",
	"name": "documentation placeholder", "runner": "the CI runner account",
	"Shared": "macOS shared folder",
}

// Modules go.mod may require. A new dependency fails the scan until the lead has
// approved it and it is listed here with its reason.
var allowedModules = map[string]string{
	"modernc.org/sqlite":               "pure-Go SQLite driver (no cgo), decided by the owner",
	"golang.org/x/sys":                 "darwin clonefile",
	"github.com/dustin/go-humanize":    "indirect: modernc.org/sqlite",
	"github.com/google/uuid":           "indirect: modernc.org/sqlite",
	"github.com/mattn/go-isatty":       "indirect: modernc.org/sqlite",
	"github.com/ncruces/go-strftime":   "indirect: modernc.org/sqlite",
	"github.com/remyoudompheng/bigfft": "indirect: modernc.org/sqlite",
	"modernc.org/libc":                 "indirect: modernc.org/sqlite",
	"modernc.org/mathutil":             "indirect: modernc.org/sqlite",
	"modernc.org/memory":               "indirect: modernc.org/sqlite",
}

// Third-party import prefixes our own code may use (the module itself is added).
var allowedImportPrefixes = []string{"modernc.org/sqlite", "golang.org/x/sys"}

// Standard-library packages that reach the network (or run other programs) and so
// may not appear in the tool's own, non-test code.
//
// This checks OUR imports only. net and os/exec are still reachable through
// dependencies (modernc.org/libc, github.com/google/uuid), so a passing scan does
// not prove the binary contains no network code; it proves our code never asks for it.
var forbiddenImports = map[string]string{
	"net": "network access", "net/http": "network access", "net/http/httputil": "network access",
	"net/http/pprof": "network listener", "net/rpc": "network access", "net/rpc/jsonrpc": "network access",
	"net/smtp": "network access", "net/textproto": "network access", "crypto/tls": "network access",
	"expvar": "registers an HTTP handler", "os/exec": "runs other programs (could reach the network)",
	"plugin": "loads code at run time",
}

// Per-file exceptions to forbiddenImports: path -> package -> reason. Empty for now.
var importExceptions = map[string]map[string]string{}

var (
	unofficialClient = regexp.MustCompile(`(?i)whatsmeow|go-whatsapp|baileys|yowsup|whatsapp-?web|wa-?automate`)
	explicitPhone    = regexp.MustCompile(`\+\d[\d ()\-.]{6,}\d`)
	bareDigits       = regexp.MustCompile(`\b\d{10,20}\b`)
	emailAddr        = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@([A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,})\b`)
	// The literals are split so this file does not match its own rule.
	homePath      = regexp.MustCompile(`(?:/Use` + `rs|/ho` + `me)/([A-Za-z0-9._\-]+)/`)
	winHome       = regexp.MustCompile(`(?i)[a-z]:\\Use` + `rs\\`)
	commitHash    = regexp.MustCompile(`\b(?:[0-9a-f]{40}|[0-9a-f]{64})\b`) // full SHA-1 / SHA-256 object names
	pseudoVersion = regexp.MustCompile(`v\d+\.\d+\.\d+-(?:[0-9A-Za-z.]+\.)?\d{14}-[0-9a-f]{12}`)
	uuidText      = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	fictional     = regexp.MustCompile(`^1?\d{3}55501\d\d$`) // +1 NXX 555 0100-0199
	// A JID with digits before the @: phone-number, group, channel or lid ids.
	jidDigits = regexp.MustCompile(`(\d[\d\-]{3,40})(?::\d+)?@(s\.whatsapp\.net|c\.us|broadcast|lid|g\.us|newsletter)\b`)
	// Obviously invented shapes for ids that are not phone numbers.
	// A short prefix, at least eight zeros in a row, a short counter: no real id has that.
	inventedLID   = regexp.MustCompile(`^\d{1,6}0{8,}\d{1,4}$`)
	inventedGroup = regexp.MustCompile(`^\d{1,6}0{8,}\d{1,4}$`)
	oldStyleGroup = regexp.MustCompile(`^1?\d{3}55501\d\d-\d{10}$`) // fictional phone + timestamp
	// National numbers with separators and no plus sign: three groups, ten digits.
	nationalPhone = regexp.MustCompile(`(?:^|\D)(?:\(\d{3}\)[ .\-]?|\d{3}[ .\-])\d{3}[ .\-]\d{4}(?:\D|$)`)
	disclaimer    = regexp.MustCompile(`(?i)not\s+affiliated\s+with[^.]*whatsapp`)
)

var sqliteMagic = []byte("SQLite format 3\x00")
var walMagics = [][]byte{{0x37, 0x7f, 0x06, 0x82}, {0x37, 0x7f, 0x06, 0x83}}
var dbSuffixes = []string{".sqlite", ".sqlite3", ".db", ".db3", ".sqlite-wal", ".sqlite-shm", ".sqlite-journal", "-wal", "-shm"}

// ---- the scan ------------------------------------------------------------------

// ScanRepo checks every file of the repository at root (the files git knows,
// tracked or not and not ignored; every file if root is not a git checkout).
func ScanRepo(root string) ([]Finding, error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, err
	}
	module := modulePath(root)
	var out []Finding
	for _, rel := range files {
		fs, err := scanFile(root, rel, module)
		if err != nil {
			return nil, err
		}
		out = append(out, fs...)
	}
	if b, err := os.ReadFile(filepath.Join(root, "README.md")); err == nil && !disclaimer.Match(b) {
		out = append(out, Finding{"README.md", 0, "missing the 'not affiliated with WhatsApp' statement"})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Rule < out[j].Rule
	})
	return out, nil
}

func listFiles(root string) ([]string, error) {
	cmd := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if b, err := cmd.Output(); err == nil {
		var files []string
		seen := map[string]bool{}
		for _, f := range strings.Split(string(b), "\x00") {
			if f != "" && !seen[f] {
				seen[f] = true
				if st, err := os.Lstat(filepath.Join(root, f)); err == nil && !st.IsDir() { // tracked-then-deleted files are gone
					files = append(files, f)
				}
			}
		}
		return files, nil
	}
	var files []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	return files, err
}

func modulePath(root string) string {
	b, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	if m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func scanFile(root, rel, module string) ([]Finding, error) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	st, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	var out []Finding
	add := func(line int, rule string) { out = append(out, Finding{rel, line, rule}) }

	lower := strings.ToLower(rel)
	for _, s := range dbSuffixes {
		if strings.HasSuffix(lower, s) {
			add(0, "SQLite database file by name")
			break
		}
	}
	if bytes.HasPrefix(data, sqliteMagic) {
		add(0, "SQLite database file by header")
	}
	for _, m := range walMagics {
		if bytes.HasPrefix(data, m) {
			add(0, "SQLite write-ahead log by header")
		}
	}
	head := data
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 || rel == "go.sum" {
		return out, nil // binary (or checksums): only the checks above apply
	}

	for i, line := range strings.Split(string(data), "\n") {
		for _, f := range textFindings(line) {
			add(i+1, f)
		}
	}
	switch {
	case rel == "go.mod":
		out = append(out, scanGoMod(rel, data)...)
	case strings.HasSuffix(rel, ".go"):
		out = append(out, scanGoImports(rel, data, module)...)
	}
	return out, nil
}

// textFindings applies the personal-data rules to one line of text.
func textFindings(line string) []string {
	// Commit hashes (GitHub's merge commit message holds two), version stamps and
	// UUIDs hold long digit runs that are not phone numbers.
	line = commitHash.ReplaceAllString(line, "HASH")
	line = pseudoVersion.ReplaceAllString(line, "VERSION")
	line = uuidText.ReplaceAllString(line, "UUID")
	var out []string
	// JIDs first, each judged by what it identifies; then removed from the line so
	// the generic rules below do not judge the same digits again.
	for _, m := range jidDigits.FindAllStringSubmatch(line, -1) {
		if !inventedID(m[1], m[2]) {
			out = append(out, "JID with a real-looking id (use the invented shapes from internal/fixture)")
		}
	}
	line = jidDigits.ReplaceAllString(line, "JID")
	for _, m := range nationalPhone.FindAllString(line, -1) {
		if d := digitsOf(m); len(d) == 10 && !fictional.MatchString(d) {
			out = append(out, "national phone number outside the fictional 555 01xx range")
		}
	}
	for _, m := range explicitPhone.FindAllString(line, -1) {
		d := digitsOf(m)
		if len(d) >= 8 && !fictional.MatchString(d) && allowedNumbers[d] == "" {
			out = append(out, "phone-like number outside the fictional 555 01xx range")
		}
	}
	for _, loc := range bareDigits.FindAllStringIndex(line, -1) {
		d := line[loc[0]:loc[1]]
		if fictional.MatchString(d) || allowedNumbers[d] != "" {
			continue
		}
		out = append(out, "long digit run outside the fictional range (phone number?)")
	}
	for _, m := range emailAddr.FindAllStringSubmatch(line, -1) {
		if !emailDomainAllowed(m[1]) {
			out = append(out, "e-mail address")
		}
	}
	for _, m := range homePath.FindAllStringSubmatch(line, -1) {
		if allowedHomeNames[m[1]] == "" {
			out = append(out, "home directory path with a user name")
		}
	}
	if winHome.MatchString(line) {
		out = append(out, "home directory path with a user name")
	}
	return out
}

func digitsOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// inventedID reports whether the digits before @domain are an obviously invented
// id: a fictional phone number for phone-number JIDs, and the fixture's shapes for
// lid, group and channel ids.
func inventedID(id, domain string) bool {
	switch domain {
	case "s.whatsapp.net", "c.us", "broadcast":
		return fictional.MatchString(id)
	case "lid":
		return inventedLID.MatchString(id)
	case "g.us":
		return inventedGroup.MatchString(id) || oldStyleGroup.MatchString(id)
	case "newsletter":
		return inventedGroup.MatchString(id)
	}
	return false
}

func emailDomainAllowed(domain string) bool {
	domain = strings.ToLower(domain)
	for d := range allowedEmailDomains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	return false
}

var goModLine = regexp.MustCompile(`^\s*(?:require\s+)?([A-Za-z0-9][^\s]*\.[^\s]*)\s+v\d`)

func scanGoMod(rel string, data []byte) []Finding {
	var out []Finding
	for i, line := range strings.Split(string(data), "\n") {
		code := strings.TrimSpace(strings.SplitN(line, "//", 2)[0])
		if strings.HasPrefix(code, "replace ") || code == "replace (" {
			out = append(out, Finding{rel, i + 1, "replace directive (redirects a module)"})
		}
		if unofficialClient.MatchString(line) {
			out = append(out, Finding{rel, i + 1, "unofficial WhatsApp client library"})
		}
		if m := goModLine.FindStringSubmatch(line); m != nil && allowedModules[m[1]] == "" {
			out = append(out, Finding{rel, i + 1, "dependency not on the approved list (" + m[1] + ")"})
		}
	}
	return out
}

func scanGoImports(rel string, data []byte, module string) []Finding {
	f, err := parser.ParseFile(token.NewFileSet(), rel, data, parser.ImportsOnly)
	if err != nil {
		return []Finding{{rel, 0, "Go file does not parse"}}
	}
	isTest := strings.HasSuffix(rel, "_test.go")
	var out []Finding
	fset := token.NewFileSet()
	_ = fset
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		line := 0
		if imp.Pos().IsValid() {
			line = lineOf(data, int(imp.Pos())-1)
		}
		if unofficialClient.MatchString(path) {
			out = append(out, Finding{rel, line, "unofficial WhatsApp client library"})
		}
		if why, bad := forbiddenImports[path]; bad && !isTest && importExceptions[rel][path] == "" {
			out = append(out, Finding{rel, line, "import " + path + " not allowed in the tool: " + why})
		}
		if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") && !ownImport(path, module) && !allowedImport(path) {
			out = append(out, Finding{rel, line, "import of an unlisted module (" + path + ")"})
		}
	}
	return out
}

func lineOf(data []byte, off int) int {
	if off > len(data) {
		off = len(data)
	}
	return bytes.Count(data[:off], []byte("\n")) + 1
}

func ownImport(path, module string) bool {
	return module != "" && (path == module || strings.HasPrefix(path, module+"/"))
}

func allowedImport(path string) bool {
	for _, p := range allowedImportPrefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// scanCommits applies the personal-data text rules to every commit message
// reachable from HEAD. A checkout without git history is skipped.
func scanCommits(root string) ([]Finding, bool) {
	b, err := exec.Command("git", "-C", root, "log", "--format=%B%x00").Output()
	if err != nil {
		return nil, false
	}
	var out []Finding
	for n, msg := range strings.Split(string(b), "\x00") {
		for _, line := range strings.Split(msg, "\n") {
			for _, f := range textFindings(line) {
				out = append(out, Finding{fmt.Sprintf("git log (commit #%d from HEAD)", n), 0, f})
			}
		}
	}
	return out, true
}

// ---- the real repository ---------------------------------------------------------

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

func TestRepositoryIsClean(t *testing.T) {
	root := repoRoot(t)
	findings, err := ScanRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		t.Error(f)
	}
}

// shallowProblem returns a failure message when the commit-message scan cannot see
// the whole history: on CI (ci true) a shallow checkout must fail, not pass with
// one commit scanned. Locally a shallow checkout is only a note.
func shallowProblem(root string, ci bool) string {
	out, err := exec.Command("git", "-C", root, "rev-parse", "--is-shallow-repository").Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return ""
	}
	if ci {
		return "the checkout is shallow, so the commit-message scan sees only part of the history: fetch the full history (actions/checkout fetch-depth: 0)"
	}
	return ""
}

func TestCommitMessagesAreClean(t *testing.T) {
	root := repoRoot(t)
	if msg := shallowProblem(root, os.Getenv("CI") == "true"); msg != "" {
		t.Fatal(msg)
	}
	findings, ok := scanCommits(root)
	if !ok {
		t.Skip("no git history available")
	}
	for _, f := range findings {
		t.Error(f)
	}
}

func TestAllowlistsHaveReasons(t *testing.T) {
	for name, m := range map[string]map[string]string{
		"numbers": allowedNumbers, "email domains": allowedEmailDomains,
		"home names": allowedHomeNames, "modules": allowedModules, "forbidden imports": forbiddenImports,
	} {
		for k, why := range m {
			if strings.TrimSpace(why) == "" {
				t.Errorf("%s allowlist entry %q has no reason", name, k)
			}
		}
	}
	for file, m := range importExceptions {
		for pkg, why := range m {
			if strings.TrimSpace(why) == "" {
				t.Errorf("import exception %s/%s has no reason", file, pkg)
			}
		}
	}
}

// ---- self-tests: plant each violation in a scratch tree and see it caught --------

// plant writes files into a fresh directory (not a git checkout, so the scan walks it).
func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const goodGoMod = "module example.test/m\n\ngo 1.26\n\nrequire modernc.org/sqlite v1.64.0\n"
const goodReadme = "# x\n\n> Not affiliated with WhatsApp or Meta.\n"

// Values that look like real data are assembled at run time so that this file
// does not itself trip the rules it tests.
var (
	realPhone    = "+1 415 867 " + "5309"
	realBare     = "415867" + "5309"
	realEmail    = "someone" + "@" + "gmail.com"
	realHomePath = "/Use" + "rs/jdoe/work"
	linuxHome    = "/ho" + "me/jdoe/work"
)

func scan(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	if _, ok := files["README.md"]; !ok {
		files["README.md"] = goodReadme
	}
	if _, ok := files["go.mod"]; !ok {
		files["go.mod"] = goodGoMod
	}
	fs, err := ScanRepo(plant(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func hasRule(fs []Finding, path, sub string) bool {
	for _, f := range fs {
		if f.Path == path && strings.Contains(f.Rule, sub) {
			return true
		}
	}
	return false
}

func TestScanCleanTreeHasNoFindings(t *testing.T) {
	fs := scan(t, map[string]string{
		"a.go": "package a\n\nimport (\n\t\"fmt\"\n\t\"net/url\"\n\t\"example.test/m/internal/b\"\n\t_ \"modernc.org/sqlite\"\n)\n",
		"doc.md": "Fiction: +1 212 555 0123, 12125550199@s.whatsapp.net, 100000000000011@lid, " +
			"120363000000000001@g.us, epoch 978307200, bot noreply@anthropic.com, a@example.com, " +
			"/Users/example/x, /home/runner/work, go install m@v0.1.0, " +
			"v0.0.0-20230129092748-24d4a6f8daec, 00000000-0000-4000-8000-000000000001\n",
	})
	if len(fs) != 0 {
		t.Fatalf("false positives: %v", fs)
	}
}

func TestScanCatchesSQLiteFiles(t *testing.T) {
	fs := scan(t, map[string]string{
		"data/ChatStorage.sqlite": "",
		"copy.db":                 "x",
		"renamed.txt":             string(sqliteMagic) + strings.Repeat("\x00", 100),
		"wal.bin":                 string(walMagics[0]) + "rest",
		"ChatStorage.sqlite-wal":  "x",
		"case/UPPER.SQLITE":       "",
		"docs/not-a-database.md":  "mentions ChatStorage.sqlite in prose only",
		"testdata/ok.json":        "{}",
	})
	for path, why := range map[string]string{
		"data/ChatStorage.sqlite": "by name", "copy.db": "by name", "renamed.txt": "by header",
		"wal.bin": "write-ahead log by header", "ChatStorage.sqlite-wal": "by name", "case/UPPER.SQLITE": "by name",
	} {
		if !hasRule(fs, path, why) {
			t.Errorf("%s not caught (%s): %v", path, why, fs)
		}
	}
	for _, f := range fs {
		if f.Path == "docs/not-a-database.md" || f.Path == "testdata/ok.json" {
			t.Errorf("false positive: %v", f)
		}
	}
}

func TestScanCatchesPersonalData(t *testing.T) {
	fs := scan(t, map[string]string{
		"a.md": "call " + realPhone + " now\n",
		"b.md": "number " + realBare + " here\n",
		"c.md": "mail " + realEmail + " please\n",
		"d.md": "see " + realHomePath + "\n",
		"e.md": "see " + linuxHome + "\n",
		"f.md": "digits " + "123456789" + "0123456" + " alone\n",
	})
	for path, want := range map[string]string{
		"a.md": "phone", "b.md": "digit run", "c.md": "e-mail", "d.md": "home directory", "e.md": "home directory", "f.md": "digit run",
	} {
		if !hasRule(fs, path, want) {
			t.Errorf("%s: %q not caught: %v", path, want, fs)
		}
	}
	for _, f := range fs {
		if strings.Contains(f.String(), "415") || strings.Contains(f.String(), "jdoe") || strings.Contains(f.String(), "gmail") {
			t.Errorf("a finding repeats the matched text: %v", f)
		}
	}
	// Line numbers are reported.
	fs = scan(t, map[string]string{"g.md": "one\ntwo\n" + realPhone + "\n"})
	if len(fs) == 0 || fs[0].Line != 3 {
		t.Errorf("line number wrong: %v", fs)
	}
}

func TestScanCatchesDependenciesAndImports(t *testing.T) {
	fs := scan(t, map[string]string{
		"go.mod": "module example.test/m\n\ngo 1.26\n\nrequire (\n\tmodernc.org/sqlite v1.64.0\n\texample.org/surprise v1.0.0 // indirect\n" +
			"\tgo.mau.fi/whatsmeow v0.0.1\n)\n\nreplace modernc.org/sqlite => ../fork\n",
		"tool/main.go":      "package main\n\nimport (\n\t\"net/http\"\n\t\"os/exec\"\n\t\"crypto/tls\"\n)\n",
		"tool/main_test.go": "package main\n\nimport _ \"net/http\"\nimport _ \"os/exec\"\n",
		"tool/dep.go":       "package main\n\nimport _ \"example.org/surprise/pkg\"\nimport _ \"github.com/tulir/go-whatsapp\"\n",
		"tool/net.go":       "package main\n\nimport _ \"net\"\n",
	})
	for path, want := range map[string]string{
		"go.mod": "not on the approved list", "tool/main.go": "net/http", "tool/dep.go": "unlisted module", "tool/net.go": "not allowed",
	} {
		if !hasRule(fs, path, want) {
			t.Errorf("%s: %q not caught: %v", path, want, fs)
		}
	}
	for _, want := range []string{"replace directive", "unofficial WhatsApp client"} {
		if !hasRule(fs, "go.mod", want) {
			t.Errorf("go.mod: %q not caught: %v", want, fs)
		}
	}
	if !hasRule(fs, "tool/main.go", "os/exec") || !hasRule(fs, "tool/main.go", "crypto/tls") {
		t.Errorf("os/exec or crypto/tls not caught: %v", fs)
	}
	if !hasRule(fs, "tool/dep.go", "unofficial") {
		t.Errorf("unofficial client import not caught: %v", fs)
	}
	for _, f := range fs {
		if f.Path == "tool/main_test.go" {
			t.Errorf("test files may import net: %v", f)
		}
	}
}

func TestScanCatchesMissingDisclaimer(t *testing.T) {
	fs := scan(t, map[string]string{"README.md": "# x\n\nA tool for chats.\n"})
	if !hasRule(fs, "README.md", "not affiliated") {
		t.Fatalf("missing disclaimer not caught: %v", fs)
	}
	fs = scan(t, map[string]string{"README.md": "Not affiliated with, endorsed by or supported by WhatsApp or Meta.\n"})
	if len(fs) != 0 {
		t.Fatalf("disclaimer rejected: %v", fs)
	}
	fs = scan(t, map[string]string{"README.md": "Not\naffiliated with\nWhatsApp.\n"})
	if len(fs) != 0 {
		t.Fatalf("a wrapped disclaimer was rejected: %v", fs)
	}
}

func TestScanSkipsBinaryContentForTextRules(t *testing.T) {
	fs := scan(t, map[string]string{"blob.bin": "\x00\x01" + realPhone + "\x00"})
	if len(fs) != 0 {
		t.Fatalf("binary file scanned as text: %v", fs)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git unavailable or failed (%v): %s", err, out)
	}
}

// In a git checkout the scan uses git's file list: tracked files count even when
// ignored, and ignored untracked files do not.
func TestScanInsideGitCheckout(t *testing.T) {
	root := plant(t, map[string]string{
		"README.md": goodReadme, "go.mod": goodGoMod,
		"tracked.sqlite": "x",
		"gone.txt":       "will be deleted",
		".gitignore":     "ignored.db\n",
		"ignored.db":     "x",
		"sub/keep.md":    "fine\n",
	})
	git(t, root, "init", "-q")
	git(t, root, "add", "-f", "tracked.sqlite", "gone.txt", "README.md", "go.mod", ".gitignore", "sub/keep.md")
	git(t, root, "commit", "-q", "-m", "contact "+realPhone)
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	fs, err := ScanRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(fs, "tracked.sqlite", "by name") {
		t.Errorf("tracked database not caught: %v", fs)
	}
	for _, f := range fs {
		if f.Path == "ignored.db" || f.Path == "gone.txt" {
			t.Errorf("unexpected finding: %v", f)
		}
	}
	cf, ok := scanCommits(root)
	if !ok || len(cf) == 0 {
		t.Fatalf("phone number in a commit message not caught: %v %v", cf, ok)
	}
	if strings.Contains(cf[0].String(), "415") {
		t.Errorf("finding repeats the matched text: %v", cf[0])
	}
}

// mk joins fragments at run time, so this file never holds a real-looking id
// whole (the scan reads this file too).
func mk(parts ...string) string { return strings.Join(parts, "") }

// Real-looking ids.
var realJIDs = map[string]string{
	"phone jid":         mk("1415", "867", "5309", "@s.whatsapp.net"),
	"phone jid, device": mk("1415", "867", "5309", ":12", "@s.whatsapp.net"),
	"legacy phone jid":  mk("1415", "867", "5309", "@c.us"),
	"broadcast list":    mk("1415", "867", "5309", "@broadcast"),
	"short phone jid":   mk("3725", "5501", "@s.whatsapp.net"),
	"lid":               mk("2468", "0135", "7902", "468", "@lid"),
	"lid, device":       mk("2468", "0135", "7902", "468", ":3", "@lid"),
	"lid, near shape":   mk("1000", "0000", "99", "@lid"), // only seven zeros in a row
	"group":             mk("1203", "6304", "1234", "5678", "90", "@g.us"),
	"old-style group":   mk("1415", "867", "5309", "-1600", "000000", "@g.us"),
	"channel":           mk("1203", "6304", "1234", "5678", "91", "@newsletter"),
	"group, near shape": mk("1203", "63", "1234", "5678", "9012", "3", "@g.us"),
}

var inventedJIDs = []string{
	"12125550101@s.whatsapp.net", "12125550199:7@s.whatsapp.net", "12125550101@c.us", "12125550150@broadcast",
	"100000000000011@lid", "100000000000033:7@lid",
	"120363000000000001@g.us", "12125550101-1600000000@g.us", "120363000000000002@newsletter",
	"status@broadcast", // no digits, so nothing to judge
}

func TestScanCatchesRealLookingJIDs(t *testing.T) {
	for name, jid := range realJIDs {
		fs := scan(t, map[string]string{"a.md": "chat " + jid + " seen\n"})
		if !hasRule(fs, "a.md", "JID") {
			t.Errorf("%s: not caught: %v", name, fs)
		}
		for _, f := range fs {
			if strings.Contains(f.String(), jid) || strings.Contains(f.String(), "5309") {
				t.Errorf("%s: finding repeats the id: %v", name, f)
			}
		}
	}
	// In Go source and quoted, too.
	fs := scan(t, map[string]string{"b.go": "package b\n\nvar x = \"" + realJIDs["phone jid"] + "\"\n"})
	if !hasRule(fs, "b.go", "JID") {
		t.Errorf("jid in Go source not caught: %v", fs)
	}
}

func TestScanAcceptsInventedJIDs(t *testing.T) {
	for _, jid := range inventedJIDs {
		if fs := scan(t, map[string]string{"a.md": "chat " + jid + " seen\n"}); len(fs) != 0 {
			t.Errorf("%s flagged: %v", jid, fs)
		}
	}
}

func TestScanCatchesNationalNumbers(t *testing.T) {
	for _, n := range []string{
		"(415) 867-" + "5309", "(415)867-" + "5309", "415-867-" + "5309", "415.867." + "5309", "415 867 " + "5309",
		"1-415-867-" + "5309", // country digit, no plus
	} {
		fs := scan(t, map[string]string{"a.md": "call " + n + " now\n"})
		if !hasRule(fs, "a.md", "national phone") {
			t.Errorf("%q not caught: %v", n, fs)
		}
	}
	for _, ok := range []string{
		"(212) 555-0123", "212-555-0199", "212 555 0100", // fictional range
		"2024-03-01 09:00:00", "version 1.2.3", "192.168.100.200", "id 123-45-6789", "1 234 5678", "0 1234 567 890 12",
	} {
		if fs := scan(t, map[string]string{"a.md": "text " + ok + " text\n"}); len(fs) != 0 {
			t.Errorf("%q flagged: %v", ok, fs)
		}
	}
}

func TestShallowCheckoutFailsOnCI(t *testing.T) {
	src := plant(t, map[string]string{"README.md": goodReadme, "go.mod": goodGoMod, "a.txt": "one\n"})
	git(t, src, "init", "-q")
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "first")
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, src, "commit", "-q", "-a", "-m", "second")
	dst := filepath.Join(t.TempDir(), "shallow")
	if out, err := exec.Command("git", "clone", "-q", "--depth", "1", "file://"+src, dst).CombinedOutput(); err != nil {
		t.Skipf("cannot make a shallow clone (%v): %s", err, out)
	}
	if shallowProblem(dst, true) == "" {
		t.Error("a shallow checkout on CI must fail")
	}
	if msg := shallowProblem(dst, false); msg != "" {
		t.Errorf("a shallow checkout off CI is only a note, got %q", msg)
	}
	if msg := shallowProblem(src, true); msg != "" {
		t.Errorf("a full checkout on CI must pass, got %q", msg)
	}
	if msg := shallowProblem(t.TempDir(), true); msg != "" {
		t.Errorf("a directory that is not a git checkout is not a shallow one, got %q", msg)
	}
}

func TestScanIgnoresFullCommitHashes(t *testing.T) {
	digits := strings.Repeat("12345", 8) // 40 characters, all digits
	mixed := "a1234567890123456789b1234567890123456789"
	sha256 := strings.Repeat("0123456789abcdef", 4)
	for _, line := range []string{
		"Merge " + digits + " into " + mixed,
		"commit " + mixed,
		"(" + sha256 + ")",
	} {
		if got := textFindings(line); len(got) != 0 {
			t.Errorf("%q flagged: %v", line, got)
		}
	}
	// Only whole hashes are ignored: a long digit run that is not one still is flagged.
	for _, line := range []string{"id " + strings.Repeat("7", 12), "note " + realPhone} {
		if len(textFindings(line)) == 0 {
			t.Errorf("%q not flagged", line)
		}
	}
	// And in a commit message, as GitHub writes its temporary merge commit.
	root := plant(t, map[string]string{"README.md": goodReadme, "go.mod": goodGoMod})
	git(t, root, "init", "-q")
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "Merge "+digits+" into "+mixed)
	fs, ok := scanCommits(root)
	if !ok || len(fs) != 0 {
		t.Errorf("merge commit message flagged: %v (ok=%v)", fs, ok)
	}
}
