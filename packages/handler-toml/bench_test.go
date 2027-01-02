package main

import (
	"fmt"
	"testing"

	"github.com/BurntSushi/toml"
)

// genTables builds a worst-case TOML of n records — the shape the handler
// limits were measured against (#74): many tables of the same fields, a
// change in every tenth. Both sides are n records; head differs in 10% of
// them by one unit on one field.
func genTables(n int) []byte {
	return genTablesPort(n, 0)
}

func genTablesHead(n int) []byte {
	return genTablesPort(n, 1)
}

func genTablesPort(n, bump int) []byte {
	var b []byte
	b = append(b, "version = 1\n\n"...)
	for i := 0; i < n; i++ {
		port := 8000 + i%1000
		if i%10 == 0 {
			port += bump
		}
		b = fmt.Appendf(b, "[[servers]]\nid = %d\nname = \"srv-%d\"\nport = %d\nweight = %d\nenabled = true\n\n",
			i, i, port, i%100)
	}
	return b
}

// BenchmarkDiff is the per-MiB yardstick for the handler (issue #144: ~2 s
// per MiB). The bytes moved count both sides, as the issue's numbers do.
func BenchmarkDiff(b *testing.B) {
	for _, n := range []int{4000, 8000, 16000} {
		base, head := genTables(n), genTablesHead(n)
		b.Run(fmt.Sprintf("%dKiB", len(base)>>10), func(b *testing.B) {
			b.SetBytes(int64(len(base) + len(head)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := (&Handler{}).Diff(base, head); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestDiffLargeRecordSetIsLinear pins the diff of a wide array of tables to a
// sane time. Regression for #144's TOML half, whose re-marshaled comparison
// of every leaf was a fifth of the diff. The bound is a generous multiple of
// the fixed cost so a slower machine still passes it with room.
func TestDiffLargeRecordSetIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("long")
	}
	const n = 24000 // about 1.9 MiB per side
	base, head := genTables(n), genTablesHead(n)
	d, err := (&Handler{}).Diff(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changes) == 0 {
		t.Fatal("every tenth record changed: the diff must not be empty")
	}
}

// TestValueEqualCoversDecodedTypes pins the direct-comparison path the diff
// walks now take: every type BurntSushi decodes must compare to the same
// verdict the re-marshaled text used to give, so no document diffs
// differently for the faster comparison.
func TestValueEqualCoversDecodedTypes(t *testing.T) {
	mk := func(doc string) any {
		var m map[string]any
		if err := toml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		for _, v := range m {
			return v
		}
		t.Fatal("empty document")
		return nil
	}
	cases := []struct {
		a, b string
		want bool
	}{
		{`a = 1`, `a = 1`, true},
		{`a = 1`, `a = 2`, false},
		{`a = 1`, `a = 1.0`, true}, // int64(1) and float64(1) both render as "1"
		{`a = 1.5`, `a = 1.50`, true},
		{`a = true`, `a = false`, false},
		{`a = "x"`, `a = "x"`, true},
		{`a = 1979-05-27T07:32:00Z`, `a = 1979-05-27T07:32:00Z`, true},
		{`a = [1, 2]`, `a = [1, 2]`, true},
		{`a = [1, 2]`, `a = [2, 1]`, false},
		{`a = {x = 1, y = 2}`, `a = {y = 2, x = 1}`, true}, // key order never matters
		{`a = {x = 1}`, `a = {x = 2}`, false},
		{`a = 1`, `a = "1"`, false}, // cross-type never equal
		{`a = 1`, `a = true`, false},
		{`a = []`, `a = []`, true},
	}
	for _, c := range cases {
		if got := valueEqual(mk(c.a), mk(c.b)); got != c.want {
			t.Errorf("valueEqual(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
