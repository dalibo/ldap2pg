package identifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"

	r "github.com/stretchr/testify/require"
)

// reset empties the table. For tests only.
func reset() {
	mu.Lock()
	defer mu.Unlock()
	names = []string{""}
	ids = map[string]Identifier{"": 0}
}

func TestZero(t *testing.T) {
	reset()
	var i Identifier
	r.Equal(t, "", i.String())
	r.Equal(t, Identifier(0), New(""))
	r.True(t, i.IsZero())
	r.False(t, New("alice").IsZero())
}

func TestNew(t *testing.T) {
	reset()
	a := New("alice")
	b := New("bob")
	r.NotEqual(t, a, b)
	r.Equal(t, a, New("alice"))
	r.Equal(t, "alice", a.String())
	r.Equal(t, "bob", b.String())
	r.Equal(t, "bob", fmt.Sprint(b))
	r.Equal(t, 3, Len())
}

func TestLookup(t *testing.T) {
	reset()
	_, ok := Lookup("alice")
	r.False(t, ok)
	r.Equal(t, 1, Len())

	a := New("alice")
	i, ok := Lookup("alice")
	r.True(t, ok)
	r.Equal(t, a, i)
}

func TestMarshalText(t *testing.T) {
	reset()
	b, err := json.Marshal(map[string]Identifier{"role": New("alice")})
	r.NoError(t, err)
	r.Equal(t, `{"role":"alice"}`, string(b))
}

func TestScan(t *testing.T) {
	reset()
	var i Identifier
	r.NoError(t, i.Scan("alice"))
	r.Equal(t, "alice", i.String())
	r.NoError(t, i.Scan([]byte("bob")))
	r.Equal(t, "bob", i.String())
	r.NoError(t, i.Scan(nil))
	r.Equal(t, Identifier(0), i)
	r.Error(t, i.Scan(42))
}

func TestCompare(t *testing.T) {
	reset()
	b := New("bob")
	a := New("alice")
	l := []Identifier{b, a}
	slices.SortFunc(l, Compare)
	r.Equal(t, []Identifier{a, b}, l)
}

func TestOverflow(t *testing.T) {
	reset()
	defer reset()
	for i := 1; i <= math.MaxUint16; i++ {
		New(fmt.Sprintf("r%d", i))
	}
	r.Equal(t, math.MaxUint16, int(New(fmt.Sprintf("r%d", math.MaxUint16))))
	r.Panics(t, func() { New("one too many") })
}

func TestConcurrent(t *testing.T) {
	reset()
	var wg sync.WaitGroup
	results := make([][]Identifier, 8)
	for w := range results {
		wg.Go(func() {
			for i := range 1000 {
				results[w] = append(results[w], New(fmt.Sprintf("r%d", i)))
			}
		})
	}
	wg.Wait()
	for _, res := range results {
		r.Equal(t, results[0], res)
	}
	r.Equal(t, 1001, Len())
}
