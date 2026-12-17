// Package plugin holds tests for the Claude Code plugin at the repository
// root: .claude-plugin/plugin.json and skills/whts/SKILL.md.
package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func root(t *testing.T) string {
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
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type manifest struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	License     string `json:"license"`
	Repository  string `json:"repository"`
	Author      struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"author"`
}

// version parses "MAJOR.MINOR.PATCH".
func version(t *testing.T, s string) [3]int {
	t.Helper()
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		t.Fatalf("version %q is not MAJOR.MINOR.PATCH", s)
	}
	var v [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			t.Fatalf("version %q is not MAJOR.MINOR.PATCH", s)
		}
		v[i] = n
	}
	return v
}

func TestManifest(t *testing.T) {
	var m manifest
	dec := json.NewDecoder(strings.NewReader(read(t, ".claude-plugin/plugin.json")))
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("plugin.json does not parse: %v", err)
	}
	if m.Name != "whts" || m.License != "MIT" || !strings.HasPrefix(m.Repository, "https://github.com/") {
		t.Errorf("name %q, license %q, repository %q", m.Name, m.License, m.Repository)
	}
	if m.Author.Name == "" || m.Author.Email != "" {
		t.Error("the author has a name and no email address")
	}
	d := strings.ToLower(m.Description)
	if !strings.Contains(d, "unofficial") || !strings.Contains(d, "not affiliated with whatsapp or meta") {
		t.Errorf("description %q does not say it is unofficial and not affiliated", m.Description)
	}

	// The plugin is never behind the newest release in the CHANGELOG.
	rel := regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`).FindStringSubmatch(read(t, "CHANGELOG.md"))
	if rel == nil {
		t.Fatal("CHANGELOG.md has no release")
	}
	if p, r := version(t, m.Version), version(t, rel[1]); slices.Compare(p[:], r[:]) < 0 {
		t.Errorf("plugin version %s is behind the latest release %s", m.Version, rel[1])
	}
}

// frontmatter returns the SKILL.md header fields and the body after it.
func frontmatter(t *testing.T, doc string) (map[string]string, string) {
	t.Helper()
	rest, ok := strings.CutPrefix(doc, "---\n")
	head, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		t.Fatal("SKILL.md has no frontmatter")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			t.Fatalf("frontmatter line %q is not a plain key: value", line)
		}
		if _, dup := fields[k]; dup {
			t.Fatalf("frontmatter key %q appears twice", k)
		}
		fields[k] = strings.TrimSpace(v)
	}
	return fields, body
}

func TestSkill(t *testing.T) {
	fields, body := frontmatter(t, read(t, "skills/whts/SKILL.md"))

	// Started by the user only, never by the model on its own.
	if fields["disable-model-invocation"] != "true" {
		t.Errorf("disable-model-invocation is %q, want true", fields["disable-model-invocation"])
	}
	if fields["name"] != "whts" || fields["description"] == "" || fields["argument-hint"] == "" {
		t.Errorf("name %q, description %q, argument-hint %q", fields["name"], fields["description"], fields["argument-hint"])
	}

	// Exactly the four read commands are pre-approved. export-media writes
	// files and keeps its prompt; anything else asks as usual.
	rule := regexp.MustCompile(`Bash\([^()]*\)`)
	tools := fields["allowed-tools"]
	got := rule.FindAllString(tools, -1)
	if rest := strings.TrimSpace(rule.ReplaceAllString(tools, "")); rest != "" {
		t.Errorf("allowed-tools has more than Bash rules: %q", rest)
	}
	want := []string{"Bash(whts doctor *)", "Bash(whts chats *)", "Bash(whts messages *)", "Bash(whts search *)"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("allowed-tools %q, want exactly %q", got, want)
	}

	// Every file the skill points at ships with the plugin.
	for _, m := range regexp.MustCompile(`\$\{CLAUDE_PLUGIN_ROOT\}/([\w./-]+)`).FindAllStringSubmatch(body, -1) {
		if _, err := os.Stat(filepath.Join(root(t), m[1])); err != nil {
			t.Errorf("SKILL.md points at %s, which does not exist", m[1])
		}
	}
	for _, need := range []string{"whts doctor", "no_access", "go install github.com/omriariav/whts-cli/cmd/whts@latest", "export-media"} {
		if !strings.Contains(body, need) {
			t.Errorf("SKILL.md does not mention %q", need)
		}
	}

	// Outside Claude Code the placeholders may stay as written, so the skill says
	// where docs/ is and what the request is, without any placeholder Claude Code
	// would fill in.
	para := ""
	for _, p := range strings.Split(body, "\n\n") {
		if strings.HasPrefix(p, "Outside Claude Code") {
			para = p
		}
	}
	if !strings.Contains(para, "two folders above this file") || !strings.Contains(para, "the user's request is their message") {
		t.Errorf("SKILL.md lacks the fallback for unfilled placeholders: %q", para)
	}
	if strings.Contains(para, "$") {
		t.Errorf("the fallback paragraph has a placeholder Claude Code would fill in: %q", para)
	}
}

// Codex does not read disable-model-invocation: agents/openai.yaml keeps the
// skill user-started there.
func TestCodexPolicy(t *testing.T) {
	var section string
	policy := map[string]string{}
	for _, line := range strings.Split(read(t, "skills/whts/agents/openai.yaml"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			t.Fatalf("openai.yaml line %q is not key: value", line)
		}
		if !strings.HasPrefix(line, " ") {
			section = k
			continue
		}
		if section == "policy" {
			policy[k] = strings.TrimSpace(v)
		}
	}
	if policy["allow_implicit_invocation"] != "false" {
		t.Errorf("policy.allow_implicit_invocation is %q, want false", policy["allow_implicit_invocation"])
	}
}
