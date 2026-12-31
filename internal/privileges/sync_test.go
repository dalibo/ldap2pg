package privileges

import (
	"testing"

	"github.com/dalibo/ldap2pg/v6/internal/identifiers"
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
