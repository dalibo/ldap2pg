// Package identifiers interns names as small integers.
//
// ldap2pg handles millions of grants referencing a few thousands of roles,
// schemas, etc. Storing each name as a string costs 16 bytes per reference
// plus the string data. An Identifier costs 2 bytes and is comparable, making
// structs using it compact map keys.
//
// Identifiers are global to the process and never released.
package identifiers

import (
	"fmt"
	"math"
	"strings"
	"sync"
)

// Identifier references an interned string.
//
// Zero value references the empty string.
type Identifier uint16

var (
	mu    sync.RWMutex
	names = []string{""}
	ids   = map[string]Identifier{"": 0}
)

// New returns the identifier of s, interning s if unknown.
//
// Panics if too many identifiers are interned.
func New(s string) Identifier {
	mu.RLock()
	id, ok := ids[s]
	mu.RUnlock()
	if ok {
		return id
	}

	mu.Lock()
	defer mu.Unlock()
	// Another goroutine may have interned s meanwhile.
	id, ok = ids[s]
	if ok {
		return id
	}
	if len(names) > math.MaxUint16 {
		panic(fmt.Sprintf("too many identifiers: can't intern %q", s))
	}
	id = Identifier(len(names))
	names = append(names, s)
	ids[s] = id
	return id
}

// Lookup returns the identifier of s without interning it.
//
// Useful to test membership without growing the table.
func Lookup(s string) (Identifier, bool) {
	mu.RLock()
	defer mu.RUnlock()
	id, ok := ids[s]
	return id, ok
}

// String resolves the identifier to the interned string.
func (i Identifier) String() string {
	mu.RLock()
	defer mu.RUnlock()
	return names[i]
}

// IsZero reports whether identifier references the empty string.
func (i Identifier) IsZero() bool {
	return i == 0
}

// MarshalText renders identifier as string, e.g. in JSON logs.
func (i Identifier) MarshalText() ([]byte, error) {
	return []byte(i.String()), nil
}

// Scan implements sql.Scanner to read identifier from a text column.
//
// NULL scans to empty identifier.
func (i *Identifier) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*i = 0
	case string:
		*i = New(v)
	case []byte:
		*i = New(string(v))
	default:
		return fmt.Errorf("cannot scan %T into identifier", src)
	}
	return nil
}

// Compare identifiers by name, for sorting.
func Compare(a, b Identifier) int {
	return strings.Compare(a.String(), b.String())
}

// Len returns the number of interned identifiers, including the empty one.
func Len() int {
	mu.RLock()
	defer mu.RUnlock()
	return len(names)
}
