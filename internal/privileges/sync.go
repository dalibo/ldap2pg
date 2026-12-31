package privileges

import (
	"context"
	"slices"

	"github.com/dalibo/ldap2pg/v6/internal/postgres"
	mapset "github.com/deckarep/golang-set/v2"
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

func diff(current, wanted []Grant) <-chan postgres.SyncQuery {
	ch := make(chan postgres.SyncQuery)
	go func() {
		defer close(ch)
		wantedSet := mapset.NewSet(wanted...)
		// Revoke spurious grants.
		for _, grant := range current {
			wantedGrant := grant
			// Always search a full grant in wanted. If we have a
			// partial grant in instance, it will be regranted in
			// grant loop.
			wantedGrant.Partial = false
			// Don't revoke irrelevant ANY ... IN SCHEMA
			if wantedSet.Contains(wantedGrant) || grant.Type.IsZero() {
				continue
			}

			q := grant.FormatQuery(acls[grant.ACL.String()].Revoke)
			q.Description = "Revoke privileges."
			q.Database = grant.Database.String()
			q.LogArgs = []any{"grant", grant}
			ch <- q
		}

		currentSet := mapset.NewSet(current...)
		for _, grant := range wanted {
			if currentSet.Contains(grant) {
				continue
			}

			// Test if a GRANT ON ALL ... IN SCHEMA is irrelevant.
			// To avoid regranting each run.
			wildcardGrant := grant
			wildcardGrant.Grantee = publicRole
			wildcardGrant.Type = 0
			if currentSet.Contains(wildcardGrant) {
				continue
			}

			q := grant.FormatQuery(acls[grant.ACL.String()].Grant)
			q.Description = "Grant privileges."
			q.Database = grant.Database.String()
			q.LogArgs = []any{"grant", grant}
			ch <- q
		}
	}()
	return ch
}
