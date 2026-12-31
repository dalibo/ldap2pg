package privileges

import (
	"context"
	"iter"
	"slices"

	"github.com/dalibo/ldap2pg/v6/internal/postgres"
)

func Sync(ctx context.Context, really bool, dbname string, current, wanted []Grant) (int, error) {
	// Expand returns a new slice, sorting it leaves rules untouched.
	wanted = sortGrants(Expand(wanted, postgres.Databases[dbname]))
	current = sortGrants(current)
	queries := diff(current, wanted)
	return postgres.Apply(ctx, queries, really)
}

// sortGrants sorts grants in place and removes duplicates.
//
// aclexplode yields a duplicate for each grantor of a privilege.
// Returns l shrinked, without reallocation.
func sortGrants(l []Grant) []Grant {
	slices.SortFunc(l, Grant.Compare)
	return slices.Compact(l)
}

// diff yields queries to revoke spurious grants, then to grant missing ones.
//
// current and wanted must be sorted and deduplicated. See sortGrants.
func diff(current, wanted []Grant) <-chan postgres.SyncQuery {
	ch := make(chan postgres.SyncQuery)
	go func() {
		defer close(ch)
		for grant := range spurious(current, wanted) {
			q := grant.FormatQuery(acls[grant.ACL.String()].Revoke)
			q.Description = "Revoke privileges."
			q.Database = grant.Database.String()
			q.LogArgs = []any{"grant", grant}
			ch <- q
		}

		for grant := range missing(current, wanted) {
			q := grant.FormatQuery(acls[grant.ACL.String()].Grant)
			q.Description = "Grant privileges."
			q.Database = grant.Database.String()
			q.LogArgs = []any{"grant", grant}
			ch <- q
		}
	}()
	return ch
}

// spurious yields current grants not wanted.
//
// Walks both sorted lists in parallel. Targets searched in wanted are
// non-decreasing, thus a single cursor suffices.
func spurious(current, wanted []Grant) iter.Seq[Grant] {
	return func(yield func(Grant) bool) {
		w := 0
		for _, grant := range current {
			// Don't revoke irrelevant ANY ... IN SCHEMA
			if grant.Type.IsZero() {
				continue
			}

			// Always search a full grant in wanted. If we have a
			// partial grant in instance, it will be regranted by
			// missing. Full grant sorts right before partial grant,
			// thus target stays non-decreasing.
			full := grant
			full.Partial = false
			var found bool
			w, found = seek(wanted, w, full)
			if found {
				continue
			}

			if !yield(grant) {
				return
			}
		}
	}
}

// missing yields wanted grants not in current.
//
// Walks both sorted lists in parallel. One cursor searches the grant itself,
// another one searches the wildcard grant covering it.
func missing(current, wanted []Grant) iter.Seq[Grant] {
	return func(yield func(Grant) bool) {
		c, w := 0, 0
		for _, grant := range wanted {
			var found bool
			c, found = seek(current, c, grant)
			if found {
				continue
			}

			// Test if a GRANT ON ALL ... IN SCHEMA is irrelevant.
			// To avoid regranting each run.
			//
			// Wildcard of a grant differs only by Type, Grantee and
			// Partial, the last fields of the key. Searching the full
			// wildcard keeps the cursor non-decreasing. Partial
			// wildcard sorts right after.
			wildcard := grant
			wildcard.Type = 0
			wildcard.Grantee = publicRole
			wildcard.Partial = false
			w, found = seek(current, w, wildcard)
			if grant.Partial {
				wildcard.Partial = true
				_, found = seek(current, w, wildcard)
			}
			if found {
				continue
			}

			if !yield(grant) {
				return
			}
		}
	}
}

// seek advances i in sorted l to the first grant not less than g.
//
// Reports whether l[i] is g.
func seek(l []Grant, i int, g Grant) (int, bool) {
	for i < len(l) && l[i].Compare(g) < 0 {
		i++
	}
	return i, i < len(l) && l[i] == g
}
