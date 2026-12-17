package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/store"
)

type listEnvelope[T any] struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Items         []T    `json:"items"`
	Count         int    `json:"count"`
	Truncated     bool   `json:"truncated"`
	Complete      bool   `json:"complete"`
	Error         *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func decodeList[T any](t *testing.T, out string) listEnvelope[T] {
	t.Helper()
	var env listEnvelope[T]
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("stdout is not the documented envelope: %v\n%s", err, out)
	}
	return env
}

func TestChatsJSON(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "chats", "--db-dir", fx.Dir)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d stderr %q", code, errb)
	}
	env := decodeList[store.Chat](t, out)
	if env.Command != "chats" || !env.Complete || env.Truncated || env.Count != len(env.Items) || env.Count == 0 {
		t.Fatalf("envelope: %+v", env)
	}
	byID := map[string]store.Chat{}
	for i, c := range env.Items {
		byID[c.ID] = c
		// Newest first; chats without a dated message last.
		if i > 0 {
			prev := env.Items[i-1].LastMessageAt
			if c.LastMessageAt != nil && (prev == nil || prev.Before(*c.LastMessageAt)) {
				t.Errorf("order broken at %d", i)
			}
		}
	}
	alice, ok := byID[fixture.JIDAlice]
	if !ok || alice.Kind != "direct" || alice.Name == nil || *alice.Name != "Alice Example" || alice.MessageCount == 0 {
		t.Errorf("alice: %+v", alice)
	}
	if g := byID[fixture.JIDGroup]; g.Kind != "group" {
		t.Errorf("group kind %q", g.Kind)
	}
	if n, ok := byID[fixture.JIDNumber]; !ok || n.Name != nil {
		t.Errorf("phone-only name not null: %+v", n)
	}
}

func TestChatsMaxAndKind(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "chats", "--max", "2", "--db-dir", fx.Dir)
	env := decodeList[store.Chat](t, out)
	if code != 0 || errb != "" || env.Count != 2 || !env.Truncated {
		t.Errorf("json --max: exit %d stderr %q env %+v", code, errb, env)
	}
	// jsonl cannot say truncated: one notice on stderr, still exit 0.
	code, out, errb = runCLI(t, "--format", "jsonl", "chats", "--max", "2", "--db-dir", fx.Dir)
	if code != 0 || strings.Count(out, "\n") != 2 ||
		errb != `{"notice":{"code":"truncated","message":"output stopped at --max; more items exist","details":{"max":2}}}`+"\n" {
		t.Errorf("jsonl --max: exit %d out %q stderr %q", code, out, errb)
	}
	code, out, _ = runCLI(t, "chats", "--kind", "group", "--db-dir", fx.Dir)
	env = decodeList[store.Chat](t, out)
	if code != 0 || env.Count == 0 {
		t.Fatalf("kind: exit %d %+v", code, env)
	}
	for _, c := range env.Items {
		if c.Kind != "group" {
			t.Errorf("kind filter let %q through", c.Kind)
		}
	}
}

func TestChatsText(t *testing.T) {
	fx := fixture.Build(t, fixture.Standard())
	code, out, errb := runCLI(t, "--format", "text", "chats", "--db-dir", fx.Dir)
	if code != 0 || errb != "" || !strings.Contains(out, "Alice Example  "+fixture.JIDAlice+"\n") {
		t.Errorf("exit %d stderr %q\n%s", code, errb, out)
	}
	if strings.ContainsAny(out, "\x1b\x07\r") {
		t.Errorf("raw control character in text output:\n%q", out)
	}
}

func TestChatsMissingFolder(t *testing.T) {
	code, out, errb := runCLI(t, "chats", "--db-dir", t.TempDir()+"/absent")
	if code != 3 || out != "" || !strings.Contains(errb, `"code":"source_missing"`) {
		t.Errorf("exit %d out %q stderr %q", code, out, errb)
	}
}

// messages is held until attachment status lands (claude-dev/05-messages).
func TestMessagesHeld(t *testing.T) {
	code, _, errb := runCLI(t, "messages", fixture.JIDAlice, "--db-dir", t.TempDir())
	if code != 7 || !strings.Contains(errb, `"command":"messages"`) {
		t.Errorf("exit %d stderr %q", code, errb)
	}
}
