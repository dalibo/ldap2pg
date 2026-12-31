package privileges

import (
	"cmp"
	"fmt"
	"iter"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unsafe"

	"github.com/dalibo/ldap2pg/v6/internal/identifiers"
	"github.com/dalibo/ldap2pg/v6/internal/postgres"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/jackc/pgx/v5"
)

// Grant holds privilege informations from Postgres inspection or Grant rule.
//
// Not to confuse with Privilege. A Grant references an object, a role and a
// privilege via the Type field. It's somewhat like aclitem object in
// PostgreSQL.
//
// When Owner is non-zero, the grant represent a default privilege grant. The
// meaning of Object field changes to hold the privilege class : TABLES,
// SEQUENCES, etc. instead of the name of an object.
//
// All fields are identifiers to keep Grant small (16 bytes): ldap2pg may
// handle millions of default privileges.
type Grant struct {
	ACL      identifiers.Identifier // Name of the referenced ACL: DATABASE, TABLES, etc.
	Type     identifiers.Identifier // Privilege type (USAGE, SELECT, etc.)
	Owner    identifiers.Identifier // For default privileges. Empty otherwise.
	Grantee  identifiers.Identifier
	Database identifiers.Identifier // Empty for instance grant.
	Schema   identifiers.Identifier // Empty for database grant.
	Object   identifiers.Identifier // Empty for both schema and database grants.
	Partial  bool                   // Used for ALL TABLES permissions.
}

func (g Grant) IsWildcard() bool {
	return !g.Type.IsZero()
}

// key packs grant fields in two words for fast comparison.
//
// Field order defines sort order: ACL, Database, Schema, Object, Owner, Type,
// Grantee, Partial. Grants on the same object are adjacent. Zero Type sorts
// first in its group, thus a wildcard grant precedes grants it covers. Partial
// sorts last so that a partial grant follows its complete counterpart.
//
// Requires 16-bits identifiers: 7 × 16 + 1 bits fit in 128 bits.
func (g Grant) key() (hi, lo uint64) {
	hi = uint64(g.ACL)<<48 | uint64(g.Database)<<32 | uint64(g.Schema)<<16 | uint64(g.Object)
	lo = uint64(g.Owner)<<48 | uint64(g.Type)<<32 | uint64(g.Grantee)<<16
	if g.Partial {
		lo |= 1
	}
	return
}

// Fails to compile if identifiers are not 16-bits wide. See Grant.key.
var _ [2]byte = [unsafe.Sizeof(identifiers.Identifier(0))]byte{}

// Compare grants by identifiers, for sorting and sequential diff.
//
// Order follows identifier numbers, not names. See key for field order.
func (g Grant) Compare(o Grant) int {
	ahi, alo := g.key()
	bhi, blo := o.key()
	return cmp.Or(cmp.Compare(ahi, bhi), cmp.Compare(alo, blo))
}

var (
	// autoOwner references owner placeholder expanded to schema creators.
	autoOwner = identifiers.New("__auto__")
	// allDatabases references database placeholder expanded to all databases.
	allDatabases = identifiers.New("__all__")
	// allSchemas references schema placeholder expanded to all schemas.
	allSchemas = identifiers.New("__all__")
	// publicRole references the PUBLIC pseudo-role.
	publicRole = identifiers.New("public")
)

var qArgRe = regexp.MustCompile(`<[a-z]+>`)

// FormatQuery replaces placeholders in query
//
// Replace keywords as-is, prepare arguments for postgres.SyncQuery.
//
// A placeholder is an identifier wrapped in angle brackets. We use a custom format
// to manage multi-stage formatting: keywords, then identifiers.
//
// Returns a SyncQuery with query and arguments.
// SyncQuery is zero if a placeholder can't be replaced.
func (g Grant) FormatQuery(s string) (q postgres.SyncQuery) {
	// Protect like patterns.
	s = strings.ReplaceAll(s, "%", "%%")

	// Replace keywords in query.
	s = strings.ReplaceAll(s, "<privilege>", g.Type.String())
	s = strings.ReplaceAll(s, "<acl>", g.ACL.String())
	if strings.Contains(s, "<owner>") {
		// default privileges are by design on keywords like TABLES, not identiers.
		s = strings.ReplaceAll(s, "<object>", g.Object.String())
	}

	var args []any
	for _, m := range qArgRe.FindAllString(s, -1) {
		s = strings.Replace(s, m, "%s", 1)
		switch m {
		case "<database>":
			args = append(args, pgx.Identifier{g.Database.String()})
		case "<grantee>":
			args = append(args, pgx.Identifier{g.Grantee.String()})
		case "<object>":
			args = append(args, pgx.Identifier{g.Object.String()})
		case "<owner>":
			args = append(args, pgx.Identifier{g.Owner.String()})
		case "<schema>":
			args = append(args, pgx.Identifier{g.Schema.String()})
		default:
			return
		}
	}
	q.Query = s
	q.QueryArgs = args
	return
}

func (g Grant) String() string {
	b := strings.Builder{}
	if g.Partial {
		b.WriteString("PARTIAL ")
	}

	if !g.Owner.IsZero() {
		if g.Schema.IsZero() {
			b.WriteString("GLOBAL ")
		}
		b.WriteString("DEFAULT FOR ")
		b.WriteString(g.Owner.String())
		if !g.Schema.IsZero() {
			b.WriteString(" IN SCHEMA ")
			b.WriteString(g.Schema.String())
		}
		b.WriteByte(' ')
	}

	if g.Type.IsZero() {
		b.WriteString("ANY")
	} else {
		b.WriteString(g.Type.String())
	}
	b.WriteString(" ON ")
	if !g.Owner.IsZero() {
		b.WriteString(g.Object.String())
	} else {
		b.WriteString(g.ACL.String())
		b.WriteByte(' ')
		o := strings.Builder{}
		if !g.Database.IsZero() && g.Schema.IsZero() && g.Object.IsZero() {
			o.WriteString(g.Database.String())
		} else {
			o.WriteString(g.Schema.String())
			if !g.Object.IsZero() {
				if o.Len() > 0 {
					o.WriteByte('.')
				}
				o.WriteString(g.Object.String())
			}
		}
		b.WriteString(o.String())
	}

	if !g.Grantee.IsZero() {
		b.WriteString(" TO ")
		b.WriteString(g.Grantee.String())
	}

	return b.String()
}

// ExpandDatabase yields grant for each relevant database.
//
// Panics if grant targets all databases and database is not inspected.
func (g Grant) ExpandDatabase(database string) iter.Seq[Grant] {
	return func(yield func(Grant) bool) {
		instanceWide := acls[g.ACL.String()].Scope == "instance"

		if g.Database == allDatabases {
			// Needs to substitute to one or all (instance-wide acl) databases.
			found := false
			for name := range postgres.Databases {
				if name != database && !instanceWide {
					// filter database-wide grant to current database only.
					continue
				}
				found = true
				g := g // copy
				g.Database = identifiers.New(name)
				if !yield(g) {
					return
				}
			}
			if !found {
				panic(fmt.Sprintf("%s not in inspected databases", database))
			}
			return
		}

		if instanceWide || g.Database.String() == database {
			// Accept grant on explicit database if instance-wide or for current database.
			// Since main synchronize instanceWide ACL on default database, we cant have
			// twice an explicit GRANT on default database and on target database. e.g. we
			// wont have GRANT CONNECT on extra0 executed on both postgres and extra0 database.
			yield(g)
		}
	}
}

// ExpandOwners yields a grant for each creator of the schema.
//
// For global default privileges, allCreators is the union of creators of all
// schemas of database. See databaseCreators.
func (g Grant) ExpandOwners(database postgres.Database, allCreators []identifiers.Identifier) iter.Seq[Grant] {
	return func(yield func(Grant) bool) {
		if g.Owner != autoOwner {
			yield(g)
			return
		}

		if database.Name != g.Database.String() {
			return
		}

		// Yield default privilege for database owner.
		var creators []identifiers.Identifier
		if g.Schema.IsZero() {
			creators = allCreators
		} else {
			creators = database.Schemas[g.Schema.String()].Creators
		}

		for _, role := range creators {
			g := g // copy
			g.Owner = role
			if !yield(g) {
				return
			}
		}
	}
}

// databaseCreators returns the sorted union of creators of all schemas.
func databaseCreators(database postgres.Database) []identifiers.Identifier {
	creators := mapset.NewSet[identifiers.Identifier]()
	for _, s := range database.Schemas {
		creators.Append(s.Creators...)
	}
	l := creators.ToSlice()
	slices.SortFunc(l, identifiers.Compare)
	return l
}

// ExpandSchemas yields grant for each schema if grant targets all schemas.
func (g Grant) ExpandSchemas(schemas []identifiers.Identifier) iter.Seq[Grant] {
	return func(yield func(Grant) bool) {
		if g.Schema != allSchemas {
			yield(g)
			return
		}

		for _, name := range schemas {
			g := g // copy
			g.Schema = name
			if !yield(g) {
				return
			}
		}
	}
}

// Expand grants from rules.
//
// e.g.: instantiate a grant on all databases for each database.
// Same for schemas and owners.
//
// Expands in a single pass without intermediate slices. A first pass counts
// grants to allocate the result once, at exact size: ldap2pg may expand
// millions of default privileges.
func Expand(in []Grant, database postgres.Database) []Grant {
	schemas := make([]identifiers.Identifier, 0, len(database.Schemas))
	for name := range database.Schemas {
		schemas = append(schemas, identifiers.New(name))
	}
	allCreators := databaseCreators(database)

	expansions := func(yield func(Grant) bool) {
		for _, rule := range in {
			for g := range rule.ExpandDatabase(database.Name) {
				for g := range g.ExpandSchemas(schemas) {
					for g := range g.ExpandOwners(database, allCreators) {
						if !yield(g) {
							return
						}
					}
				}
			}
		}
	}

	n := 0
	for range expansions {
		n++
	}

	out := make([]Grant, 0, n)
	for g := range expansions {
		out = append(out, g)
		// Log full expansion.
		slog.Debug("Wants grant.", "grant", g, "database", g.Database)
	}

	return out
}
