package store

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

// The sort must run on the key subquery alone: the plan sorts inside the
// "hits" co-routine (or materialisation), and the outer query, which reads
// the message bodies, has no sort of its own.
func TestSearchSortsKeysOnly(t *testing.T) {
	readFixture(t, fixture.Standard(), func(s *Store) {
		for _, chat := range []string{"", fixture.JIDAlice} {
			q, args, err := s.searchQuery(t.Context(), "e", SearchFilter{Chat: chat})
			if err != nil {
				t.Fatal(err)
			}
			var plan []string
			err = visit(t.Context(), s.db, "EXPLAIN QUERY PLAN "+q, args, func(rows *sql.Rows) (bool, error) {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					return false, err
				}
				plan = append(plan, detail)
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Join(plan, "\n")
			sub := max(strings.Index(text, "CO-ROUTINE hits"), strings.Index(text, "MATERIALIZE hits"))
			sort := strings.Index(text, "USE TEMP B-TREE FOR ORDER BY")
			outer := strings.Index(text, "SCAN hits")
			if sub < 0 || sort < sub || outer < sort || strings.Count(text, "USE TEMP B-TREE") != 1 {
				t.Fatalf("chat %q: plan does not sort the keys alone:\n%s", chat, text)
			}
			if testing.Verbose() {
				t.Logf("chat %q plan:\n%s", chat, text)
			}
		}
	})
}
