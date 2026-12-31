package privileges

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/dalibo/ldap2pg/v6/internal/identifiers"
	mapset "github.com/deckarep/golang-set/v2"
	r "github.com/stretchr/testify/require"
)

func TestSortGrants(t *testing.T) {
	alice := Grant{
		ACL:      identifiers.New("SCHEMA"),
		Database: identifiers.New("db"),
		Schema:   identifiers.New("public"),
		Type:     identifiers.New("USAGE"),
		Grantee:  identifiers.New("alice"),
	}
	bob := alice
	bob.Grantee = identifiers.New("bob")
	partial := alice
	partial.Partial = true

	// Duplicates, e.g. from multiple grantors, are not adjacent.
	l := []Grant{partial, bob, alice, bob, alice, partial}
	l = sortGrants(l)
	// Identifier order depends on interning order, shared by all tests.
	want := []Grant{alice, partial, bob}
	if bob.Grantee < alice.Grantee {
		want = []Grant{bob, alice, partial}
	}
	r.Equal(t, want, l)
	r.Equal(t, 6, cap(l), "sortGrants must not reallocate")
}

// allTablesGrant returns a grant on ALL TABLES IN SCHEMA public.
func allTablesGrant(typ, grantee string, partial bool) Grant {
	return Grant{
		ACL:      identifiers.New("ALL TABLES IN SCHEMA"),
		Database: identifiers.New("db"),
		Schema:   identifiers.New("public"),
		Type:     identifiers.New(typ),
		Grantee:  identifiers.New(grantee),
		Partial:  partial,
	}
}

func TestDiffNothingToDo(t *testing.T) {
	g := allTablesGrant("SELECT", "alice", false)
	current := []Grant{g}
	wanted := []Grant{g}
	r.Empty(t, slices.Collect(spurious(current, wanted)))
	r.Empty(t, slices.Collect(missing(current, wanted)))
}

func TestDiffRevokeAndGrant(t *testing.T) {
	alice := allTablesGrant("SELECT", "alice", false)
	bob := allTablesGrant("SELECT", "bob", false)
	carol := allTablesGrant("SELECT", "carol", false)
	current := sortGrants([]Grant{alice, bob})
	wanted := sortGrants([]Grant{bob, carol})
	r.Equal(t, []Grant{alice}, slices.Collect(spurious(current, wanted)))
	r.Equal(t, []Grant{carol}, slices.Collect(missing(current, wanted)))
}

func TestDiffPartial(t *testing.T) {
	full := allTablesGrant("SELECT", "alice", false)
	partial := allTablesGrant("SELECT", "alice", true)

	// Partial grant wanted completely: keep it, but regrant.
	current := []Grant{partial}
	wanted := []Grant{full}
	r.Empty(t, slices.Collect(spurious(current, wanted)))
	r.Equal(t, []Grant{full}, slices.Collect(missing(current, wanted)))

	// Partial grant not wanted: revoke.
	r.Equal(t, []Grant{partial}, slices.Collect(spurious(current, nil)))

	// Partial grant along full grant: nothing to do.
	current = sortGrants([]Grant{partial, full})
	r.Empty(t, slices.Collect(spurious(current, wanted)))
	r.Empty(t, slices.Collect(missing(current, wanted)))
}

func TestDiffWildcard(t *testing.T) {
	wildcard := allTablesGrant("", "public", false)
	alice := allTablesGrant("SELECT", "alice", false)
	bob := allTablesGrant("UPDATE", "bob", false)

	// Wildcard covers wanted grants and is never revoked.
	current := []Grant{wildcard}
	wanted := sortGrants([]Grant{alice, bob})
	r.Empty(t, slices.Collect(spurious(current, wanted)))
	r.Empty(t, slices.Collect(missing(current, wanted)))

	// Wildcard on another schema does not cover.
	other := wildcard
	other.Schema = identifiers.New("other")
	current = []Grant{other}
	r.Equal(t, wanted, slices.Collect(missing(current, wanted)))
}

// Reference implementation of diff using sets.
func setSpurious(current, wanted []Grant) (out []Grant) {
	wantedSet := mapset.NewSet(wanted...)
	for _, grant := range current {
		full := grant
		full.Partial = false
		if wantedSet.Contains(full) || grant.Type.IsZero() {
			continue
		}
		out = append(out, grant)
	}
	return
}

func setMissing(current, wanted []Grant) (out []Grant) {
	currentSet := mapset.NewSet(current...)
	for _, grant := range wanted {
		if currentSet.Contains(grant) {
			continue
		}
		wildcard := grant
		wildcard.Grantee = publicRole
		wildcard.Type = 0
		if currentSet.Contains(wildcard) {
			continue
		}
		out = append(out, grant)
	}
	return
}

// TestDiffMatchesSets compares sequential diff with set-based diff on random
// grants drawn from a small domain to maximize collisions.
func TestDiffMatchesSets(t *testing.T) {
	pick := func(rng *rand.Rand, names ...string) identifiers.Identifier {
		return identifiers.New(names[rng.IntN(len(names))])
	}
	random := func(rng *rand.Rand, partial bool) Grant {
		g := Grant{
			ACL:      pick(rng, "ALL TABLES IN SCHEMA", "SCHEMA DEFAULT"),
			Database: pick(rng, "db0", "db1"),
			Schema:   pick(rng, "s0", "s1"),
			Owner:    pick(rng, "", "o0"),
			Type:     pick(rng, "", "SELECT", "UPDATE"),
			Grantee:  pick(rng, "public", "g0", "g1"),
			Partial:  partial && rng.IntN(2) == 0,
		}
		return g
	}

	for seed := range uint64(500) {
		rng := rand.New(rand.NewPCG(seed, 0))
		var current, wanted []Grant
		for range rng.IntN(40) {
			current = append(current, random(rng, true))
		}
		for range rng.IntN(40) {
			wanted = append(wanted, random(rng, true))
		}
		current = sortGrants(current)
		wanted = sortGrants(wanted)

		msg := fmt.Sprintf("seed %d", seed)
		r.Equal(t, setSpurious(current, wanted), slices.Collect(spurious(current, wanted)), msg)
		r.Equal(t, setMissing(current, wanted), slices.Collect(missing(current, wanted)), msg)
	}
}
