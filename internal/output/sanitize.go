package output

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Sanitize makes a stored value safe to print on one terminal line. It keeps
// printable text, right-to-left scripts, emoji and ordinary direction marks,
// and replaces with a visible escape everything a terminal could act on:
// C0 controls (tab and newline included, as \t and \n), DEL, C1 controls,
// the bidi overrides U+202D and U+202E, the separators U+2028 and U+2029, and
// bytes that are not valid UTF-8. Nothing is silently dropped.
func Sanitize(s string) string { return sanitize(s, false) }

// SanitizeMultiline is Sanitize but keeps newlines and tabs, for message text.
func SanitizeMultiline(s string) string { return sanitize(s, true) }

func sanitize(s string, multiline bool) string {
	if isClean(s, multiline) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n' && !multiline:
			b.WriteString(`\n`)
		case r == '\t' && !multiline:
			b.WriteString(`\t`)
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case escapedRune(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// escapedRune reports non-ASCII runes that are always escaped.
func escapedRune(r rune) bool {
	return (r >= 0x80 && r <= 0x9f) || r == 0x202d || r == 0x202e || r == 0x2028 || r == 0x2029
}

func isClean(s string, multiline bool) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c == '\n' || c == '\t' {
				if !multiline {
					return false
				}
			} else if c < 0x20 || c == 0x7f {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size <= 1) || escapedRune(r) {
			return false
		}
		i += size
	}
	return true
}
