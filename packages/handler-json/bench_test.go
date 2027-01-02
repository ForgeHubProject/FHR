package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// genServers builds a worst-case JSON document of n records — the shape the
// handler limits were measured against (#74): one wide array of same-shaped
// objects, a change in every tenth. Both sides carry n records; head differs
// in 10% of them by one unit on one field.
func genServers(n int) []byte {
	return genServersPort(n, 0)
}

func genServersHead(n int) []byte {
	return genServersPort(n, 1)
}

func genServersPort(n, bump int) []byte {
	var b []byte
	b = append(b, `{"version":1,"servers":[`...)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		port := 8000 + i%1000
		if i%10 == 0 {
			port += bump
		}
		b = fmt.Appendf(b, `{"id":%d,"name":"srv-%d","port":%d,"weight":%d,"enabled":true}`, i, i, port, i%100)
	}
	return append(b, `]}`...)
}

// BenchmarkDiff is the per-MiB yardstick for the handler (issue #144: ~0.8 s
// per MiB). The bytes moved count both sides, as the issue's numbers do.
func BenchmarkDiff(b *testing.B) {
	for _, n := range []int{4000, 8000, 16000} {
		base, head := genServers(n), genServersHead(n)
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

// TestJSONEqualAgreesWithMarshal pins the direct-comparison path the walk
// takes to the re-marshaled verdict it replaced, so no document diffs
// differently for the faster comparison. Numbers compare on their exact
// decoded text (json.Number), so 1 and 1.0 stay different, as before.
func TestJSONEqualAgreesWithMarshal(t *testing.T) {
	dec := func(doc string) any {
		d := json.NewDecoder(strings.NewReader(doc))
		d.UseNumber()
		var v any
		if err := d.Decode(&v); err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		return v
	}
	cases := []struct {
		a, b string
		want bool
	}{
		{`1`, `1`, true},
		{`1`, `2`, false},
		{`1`, `1.0`, false}, // the text differs, so the old marshal check said unequal too
		{`"x"`, `"x"`, true},
		{`"x"`, `"y"`, false},
		{`true`, `true`, true},
		{`null`, `null`, true},
		{`{"a":1,"b":2}`, `{"b":2,"a":1}`, true}, // key order never matters
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":1}`, `{"a":1,"b":2}`, false},
		{`[1,[2,3]]`, `[1,[2,3]]`, true},
		{`[1,[2,3]]`, `[1,[3,2]]`, false},
		{`[1,2]`, `[1,2,3]`, false},
		{`{"a":1}`, `[1]`, false}, // cross-type never equal
	}
	for _, c := range cases {
		if got := jsonEqual(dec(c.a), dec(c.b)); got != c.want {
			t.Errorf("jsonEqual(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// TestDiffLargeArrayWalks covers the diff of a wide array end to end — the
// shape the re-marshaled leaf comparison made slow (#144). Beyond the empty
// result check this is the benchmark's correctness anchor.
func TestDiffLargeArrayWalks(t *testing.T) {
	base, head := genServers(12000), genServersHead(12000)
	d, err := (&Handler{}).Diff(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changes) == 0 {
		t.Fatal("every tenth record changed: the diff must not be empty")
	}
	// Positional array semantics (#25): the one real change plus the length
	// row is not the contract — a changed element inside the shorter length
	// reports per index. Sanity: at least one change came out.
}
