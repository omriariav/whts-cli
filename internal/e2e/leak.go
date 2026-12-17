package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// variants returns the spellings in which a secret could show up in text: as is,
// Go-quoted, JSON-escaped, and lower-cased (a case-folded copy still identifies
// a person).
func variants(secret string) map[string]string {
	out := map[string]string{"raw": secret, "lower": strings.ToLower(secret)}
	q := strconv.Quote(secret)
	out["go-quoted"] = q[1 : len(q)-1]
	if b, err := json.Marshal(secret); err == nil {
		out["json"] = string(b[1 : len(b)-1])
	}
	return out
}

// FindLeak returns "secret #i as <spelling>" for the first secret that appears in
// text, or "" when none does. Empty secrets are ignored.
func FindLeak(secrets []string, text string) string {
	lowered := strings.ToLower(text)
	for i, s := range secrets {
		if s == "" {
			continue
		}
		for how, v := range variants(s) {
			hay := text
			if how == "lower" {
				hay = lowered
			}
			if v != "" && strings.Contains(hay, v) {
				return fmt.Sprintf("secret #%d (%d bytes) as %s", i, len(s), how)
			}
		}
	}
	return ""
}

// AssertNoLeak fails the test if any secret appears in text. what names the
// stream ("stderr", "error", "log"). The secrets are invented fixture data, so the
// failure message may name the one that leaked.
func AssertNoLeak(t testing.TB, secrets []string, what, text string) {
	t.Helper()
	if hit := FindLeak(secrets, text); hit != "" {
		t.Fatalf("private fixture data leaked into %s: %s\n--- %s ---\n%s", what, hit, what, text)
	}
}

// AssertErrNoLeak checks an error and everything wrapped inside it: each message in
// the chain, and the verbose %+v and %#v renderings. A nil error passes.
func AssertErrNoLeak(t testing.TB, secrets []string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for e, i := err, 0; e != nil && i < 100; e, i = errors.Unwrap(e), i+1 {
		AssertNoLeak(t, secrets, "error message", e.Error())
		AssertNoLeak(t, secrets, "error %+v", fmt.Sprintf("%+v", e))
		AssertNoLeak(t, secrets, "error %#v", fmt.Sprintf("%#v", e))
	}
	// errors.Join and multi-%w errors wrap several; Error() already covers their text.
}
