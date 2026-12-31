package privileges

import (
	"slices"
	"testing"

	"github.com/dalibo/ldap2pg/v6/internal/identifiers"
	"github.com/dalibo/ldap2pg/v6/internal/postgres"
	r "github.com/stretchr/testify/require"
)

func TestGrantString(t *testing.T) {
	g := Grant{
		ACL:      identifiers.New("DATABASE"),
		Grantee:  identifiers.New("public"),
		Type:     identifiers.New("CONNECT"),
		Database: identifiers.New("template1"),
	}
	r.Equal(t, `CONNECT ON DATABASE template1 TO public`, g.String())

	g = Grant{
		ACL:      identifiers.New("SCHEMA"),
		Grantee:  identifiers.New("public"),
		Type:     identifiers.New("CREATE"),
		Database: identifiers.New("template1"),
		Schema:   identifiers.New("public"),
	}
	r.Equal(t, `CREATE ON SCHEMA public TO public`, g.String())

	g = Grant{
		ACL:      identifiers.New("TABLE"),
		Grantee:  identifiers.New("public"),
		Type:     identifiers.New("SELECT"),
		Database: identifiers.New("template1"),
		Object:   identifiers.New("table1"),
		Schema:   identifiers.New("public"),
	}
	r.Equal(t, `SELECT ON TABLE public.table1 TO public`, g.String())

	g = Grant{
		ACL:    identifiers.New("GLOBAL DEFAULT"),
		Owner:  identifiers.New("postgres"),
		Type:   identifiers.New("SELECT"),
		Object: identifiers.New("TABLES"),
	}
	r.Equal(t, `GLOBAL DEFAULT FOR postgres SELECT ON TABLES`, g.String())

	g = Grant{
		ACL:    identifiers.New("SCHEMA DEFAULT"),
		Owner:  identifiers.New("postgres"),
		Type:   identifiers.New("SELECT"),
		Object: identifiers.New("TABLES"),
		Schema: identifiers.New("public"),
	}
	r.Equal(t, `DEFAULT FOR postgres IN SCHEMA public SELECT ON TABLES`, g.String())

	g = Grant{
		ACL:      identifiers.New("TABLE"),
		Grantee:  identifiers.New("public"),
		Type:     identifiers.New("SELECT"),
		Database: identifiers.New("template1"),
		Object:   identifiers.New("table1"),
		Schema:   identifiers.New("public"),
		Partial:  true,
	}
	r.Equal(t, `PARTIAL SELECT ON TABLE public.table1 TO public`, g.String())

	g = Grant{
		ACL:     identifiers.New("LANGUAGE"),
		Grantee: identifiers.New("public"),
		Type:    identifiers.New("USAGE"),
		Object:  identifiers.New("plpgsql"),
	}
	r.Equal(t, `USAGE ON LANGUAGE plpgsql TO public`, g.String())

	g = Grant{
		ACL:     identifiers.New("ALL TABLES IN SCHEMA"),
		Grantee: identifiers.New("dave"),
		Schema:  identifiers.New("public"),
		Type:    0,
	}
	r.Equal(t, `ANY ON ALL TABLES IN SCHEMA public TO dave`, g.String())
}

func TestExpandDatabase(t *testing.T) {
	ACL{
		Name:   "DATABASE-WIDE",
		Scope:  "database",
		Grant:  "GRANT <acl> ON <database> TO <grantee>",
		Revoke: "REVOKE <acl> ON <database> FROM <grantee>",
	}.MustRegister()
	defer func() {
		delete(acls, "DATABASE-WIDE")
	}()

	g := Grant{
		ACL:      identifiers.New("DATABASE-WIDE"),
		Database: identifiers.New("db0"),
	}
	grants := slices.Collect(g.ExpandDatabase("db0"))
	r.Len(t, grants, 1)
	r.Equal(t, "db0", grants[0].Database.String())

	grants = slices.Collect(g.ExpandDatabase("other-b1"))
	r.Len(t, grants, 0)

	postgres.Databases["db0"] = postgres.Database{}
	defer func() {
		delete(postgres.Databases, "db0")
	}()

	g.Database = allDatabases
	grants = slices.Collect(g.ExpandDatabase("db0"))
	r.Len(t, grants, 1)
	r.Equal(t, "db0", grants[0].Database.String())
}

func TestExpandDatabaseInstanceWide(t *testing.T) {
	ACL{
		Name:   "INSTANCE-WIDE",
		Scope:  "instance",
		Grant:  "GRANT <acl> ON <database> TO <grantee>",
		Revoke: "REVOKE <acl> ON <database> FROM <grantee>",
	}.MustRegister()
	defer func() {
		delete(acls, "INSTANCE-WIDE")
	}()

	g := Grant{
		ACL:      identifiers.New("INSTANCE-WIDE"),
		Database: identifiers.New("db0"),
	}
	grants := slices.Collect(g.ExpandDatabase("db0"))
	r.Len(t, grants, 1)
	r.Equal(t, "db0", grants[0].Database.String())

	grants = slices.Collect(g.ExpandDatabase("other-db1"))
	r.Len(t, grants, 1)
	r.Equal(t, "db0", grants[0].Database.String())

	postgres.Databases["db0"] = postgres.Database{}
	defer func() {
		delete(postgres.Databases, "db0")
	}()

	g.Database = allDatabases
	grants = slices.Collect(g.ExpandDatabase("db0"))
	r.Len(t, grants, 1)
	r.Equal(t, "db0", grants[0].Database.String())
	acls = nil
}

func TestExpandOwners(t *testing.T) {
	g := Grant{
		Database: identifiers.New("db0"),
		Schema:   identifiers.New("nsp0"),
		Owner:    autoOwner,
		Grantee:  identifiers.New("toto"),
	}
	db := postgres.Database{
		Name:  "db0",
		Owner: "o0",
		Schemas: map[string]postgres.Schema{
			"nsp0": {
				Owner:    "o1",
				Creators: ids("o0", "o1", "o2"),
			},
		},
	}
	grants := slices.Collect(g.ExpandOwners(db, nil))
	r.Len(t, grants, 3)
	r.Equal(t, "o0", grants[0].Owner.String())
	r.Equal(t, "toto", grants[0].Grantee.String())
	r.Equal(t, "o1", grants[1].Owner.String())
	r.Equal(t, "o2", grants[2].Owner.String())

	// Global default privileges use database-wide creators.
	g.Schema = 0
	// a3 is interned after o*: creators are sorted by name, not by identifier.
	db.Schemas["nsp1"] = postgres.Schema{Creators: ids("a3", "o0")}
	grants = slices.Collect(g.ExpandOwners(db, databaseCreators(db)))
	r.Len(t, grants, 4)
	r.Equal(t, "a3", grants[0].Owner.String())
	r.Equal(t, "o0", grants[1].Owner.String())
	r.Equal(t, "o1", grants[2].Owner.String())
	r.Equal(t, "o2", grants[3].Owner.String())
}

func ids(names ...string) (out []identifiers.Identifier) {
	for _, n := range names {
		out = append(out, identifiers.New(n))
	}
	return
}

func TestExpandSchema(t *testing.T) {
	g := Grant{
		Schema: identifiers.New("nsp0"),
	}
	grants := slices.Collect(g.ExpandSchemas(ids("nsp0", "nsp1")))
	r.Len(t, grants, 1)
	r.Equal(t, "nsp0", grants[0].Schema.String())

	g = Grant{
		Schema: identifiers.New("__all__"),
	}
	grants = slices.Collect(g.ExpandSchemas(ids("nsp0", "nsp1")))
	r.Len(t, grants, 2)
	r.Equal(t, "nsp0", grants[0].Schema.String())
	r.Equal(t, "nsp1", grants[1].Schema.String())
}

func TestFormatQuery(t *testing.T) {
	g := Grant{
		ACL:      identifiers.New("DATABASE"),
		Type:     identifiers.New("CONNECT"),
		Grantee:  identifiers.New("public"),
		Database: identifiers.New("template1"),
		Object:   identifiers.New("object"),
		Schema:   identifiers.New("nsp"),
	}

	q := g.FormatQuery(`GRANT <privilege> ON <acl> <database> TO <grantee>;`)
	r.Equal(t, `GRANT CONNECT ON DATABASE %s TO %s;`, q.Query)
	r.Len(t, q.QueryArgs, 2)

	q = g.FormatQuery(`REVOKE <privilege> ON <acl> <schema>.<object> TO <grantee>;`)
	r.Equal(t, `REVOKE CONNECT ON DATABASE %s.%s TO %s;`, q.Query)
	r.Len(t, q.QueryArgs, 3)
}

func TestFormatDefaultQuery(t *testing.T) {
	g := Grant{
		Owner:    identifiers.New("alice"),
		ACL:      identifiers.New("TABLES"),
		Type:     identifiers.New("SELECT"),
		Grantee:  identifiers.New("public"),
		Database: identifiers.New("template1"),
		Schema:   identifiers.New("nsp"),
	}

	q := g.FormatQuery(`ADP FOR <owner> IN SCHEMA <schema> GRANT <privilege> ON <acl> TO <grantee>;`)
	r.Equal(t, `ADP FOR %s IN SCHEMA %s GRANT SELECT ON TABLES TO %s;`, q.Query)
	r.Len(t, q.QueryArgs, 3)
}

func TestGrantCompare(t *testing.T) {
	g := Grant{
		ACL:      identifiers.New("TABLES"),
		Database: identifiers.New("db"),
		Schema:   identifiers.New("public"),
		Object:   identifiers.New("TABLES"),
		Owner:    identifiers.New("alice"),
		Type:     identifiers.New("SELECT"),
		Grantee:  identifiers.New("bob"),
	}
	r.Equal(t, 0, g.Compare(g))

	// Partial sorts after complete grant.
	p := g
	p.Partial = true
	r.Equal(t, -1, g.Compare(p))
	r.Equal(t, 1, p.Compare(g))

	// Wildcard sorts before grants it covers, even partial.
	w := g
	w.Type = 0
	w.Grantee = publicRole
	r.Equal(t, -1, w.Compare(g))
	r.Equal(t, -1, w.Compare(p))

	// Each field is significant, higher fields first.
	fields := []func(*Grant, identifiers.Identifier){
		func(g *Grant, i identifiers.Identifier) { g.ACL = i },
		func(g *Grant, i identifiers.Identifier) { g.Database = i },
		func(g *Grant, i identifiers.Identifier) { g.Schema = i },
		func(g *Grant, i identifiers.Identifier) { g.Object = i },
		func(g *Grant, i identifiers.Identifier) { g.Owner = i },
		func(g *Grant, i identifiers.Identifier) { g.Type = i },
		func(g *Grant, i identifiers.Identifier) { g.Grantee = i },
	}
	for i, set := range fields {
		a, b := Grant{}, Grant{}
		set(&a, 1)
		set(&b, 2)
		r.Equal(t, -1, a.Compare(b), "field %d", i)
		r.Equal(t, 1, b.Compare(a), "field %d", i)
		// Higher field wins over all lower fields.
		for _, lower := range fields[i+1:] {
			lower(&a, 0xFFFF)
		}
		a.Partial = true
		r.Equal(t, -1, a.Compare(b), "field %d", i)
	}
}

func TestExpand(t *testing.T) {
	db := postgres.Database{
		Name: "db0",
		Schemas: map[string]postgres.Schema{
			"nsp0": {Creators: ids("o0", "o1")},
			"nsp1": {Creators: ids("o2")},
		},
	}
	rules := []Grant{
		{
			// Expands to each creator of each schema.
			ACL:      identifiers.New("SCHEMA DEFAULT"),
			Database: identifiers.New("db0"),
			Schema:   allSchemas,
			Owner:    autoOwner,
			Grantee:  identifiers.New("toto"),
		},
		{
			// Expands to database-wide creators.
			ACL:      identifiers.New("GLOBAL DEFAULT"),
			Database: identifiers.New("db0"),
			Owner:    autoOwner,
			Grantee:  identifiers.New("toto"),
		},
		{
			// Other database: skipped.
			ACL:      identifiers.New("SCHEMA"),
			Database: identifiers.New("db1"),
			Schema:   identifiers.New("nsp0"),
			Grantee:  identifiers.New("toto"),
		},
	}

	grants := Expand(rules, db)
	r.Len(t, grants, 6)
	r.Equal(t, len(grants), cap(grants), "Expand must allocate exact size")

	var got []string
	for _, g := range grants {
		got = append(got, g.Schema.String()+"/"+g.Owner.String())
	}
	r.ElementsMatch(t, []string{
		"nsp0/o0", "nsp0/o1", "nsp1/o2",
		"/o0", "/o1", "/o2",
	}, got)
}
