package main

import (
	"fmt"
	"testing"
)

// genFC builds a worst-case FeatureCollection of n features — the shape the
// handler limits were measured against (#74): same-shaped point features, a
// change in one property of the last one, so alignment does all the work.
func genFC(n int) []byte {
	var b []byte
	b = append(b, `{"type":"FeatureCollection","features":[`...)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = fmt.Appendf(b, `{"type":"Feature","id":%d,"geometry":{"type":"Point","coordinates":[%d.5,%d.5]},"properties":{"name":"f%d","kind":"park"}}`, i, i%360, i%180, i)
	}
	return append(b, `]}`...)
}

// genFCHead is genFC with the last feature's "kind" property changed.
func genFCHead(n int) []byte {
	s := genFC(n)
	mark := `"kind":"park"`
	i := len(s) - len(mark) - len(`}}]}`)
	head := make([]byte, 0, len(s)+8)
	head = append(head, s[:i]...)
	head = append(head, `"kind":"zoo"`...)
	head = append(head, s[i+len(mark):]...)
	return head
}

// BenchmarkDiff is the per-MiB yardstick for the handler (issue #144: ~1.2 s
// per MiB). The bytes moved count both sides, as the issue's numbers do.
func BenchmarkDiff(b *testing.B) {
	for _, n := range []int{4000, 8000, 16000} {
		base, head := genFC(n), genFCHead(n)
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
