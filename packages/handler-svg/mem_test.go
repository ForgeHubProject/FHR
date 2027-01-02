package main

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// The #144 memory regressions: a handler's cost must track its input, not
// square it. These tests hold the two ways parseSVG used to multiply — a text
// node arrived at in many CharData tokens, and every parsed byte copied —
// behind allocation bounds a doubling of the input cannot pass.

// genDoc builds an SVG of about target bytes: n elements separated by a
// newline apiece (the pretty-printed shape every editor writes), every tenth
// carrying an id. The newlines are each their own CharData token, so this is
// the document shape the quadratic text accumulation bit hardest.
func genDoc(n int) []byte {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000">` + "\n")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString("\n")
		}
		if i%10 == 0 {
			fmt.Fprintf(&b, `<rect id="r%d" x="%d" y="%d" width="4" height="4" fill="#abc"/>`, i, i%1000, i/1000)
		} else {
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="4" height="4" fill="#abc"/>`, i%1000, i/1000)
		}
	}
	b.WriteString("\n</svg>\n")
	return []byte(b.String())
}

// diffAllocs diffs base and head once and reports how much was allocated.
func diffAllocs(base, head []byte) (uint64, error) {
	h := &Handler{}
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := h.Diff(base, head)
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc, err
}

// TestParseAllocsTrackInput pins parse allocation to a small multiple of the
// input. The quadratic text accumulation reached 410x at a 1.3 MiB document
// (and 4 GiB at 4.4 MiB through the runtime); the honest cost here is about
// 26x — encoding/xml's per-token garbage plus the per-element map and
// strings the diff reads, which no representation below a struct-per-element
// avoids — so 32x fails only a return to quadratic growth.
func TestParseAllocsTrackInput(t *testing.T) {
	for _, n := range []int{2000, 8000, 32000} {
		blob := genDoc(n)
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if _, err := parseSVG(blob); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		alloc := m1.TotalAlloc - m0.TotalAlloc
		ratio := float64(alloc) / float64(len(blob))
		if ratio > 32 {
			t.Fatalf("parsing %d elements: %d allocated for %d input (%.0fx); memory must track the input, not square it",
				n, alloc, len(blob), ratio)
		}
		t.Logf("n=%d input=%dKiB alloc=%.1fx", n, len(blob)>>10, ratio)
	}
}

// TestParseAllocsDoubleLinear is the scaling check: from one document size to
// twice it, allocated-per-byte may not grow materially. It is the doubling
// pattern the issue reported (5x, then 13x) expressed as a test.
func TestParseAllocsDoubleLinear(t *testing.T) {
	ratio := func(n int) float64 {
		blob := genDoc(n)
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if _, err := parseSVG(blob); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		return float64(m1.TotalAlloc-m0.TotalAlloc) / float64(len(blob))
	}
	small, big := ratio(16000), ratio(64000)
	if big > small*1.25 {
		t.Fatalf("alloc-per-byte grew from %.1fx at 16k elements to %.1fx at 64k: superlinear", small, big)
	}
}

// TestDiffLargeDocumentRunsInLinearMemory diffs a 2.7 MiB pair (the shape of
// the issue's 4.4 MiB row, which crashed a 4 GiB budget) and bounds the whole
// call's allocations. Regression only: the shape it fails on is the quadratic
// text copy, so an honest bound is one the fixed parse passes with room.
func TestDiffLargeDocumentRunsInLinearMemory(t *testing.T) {
	base := genDoc(48000) // about 2.7 MiB
	head := genDoc(48000)
	alloc, err := diffAllocs(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if alloc > 200<<20 {
		t.Fatalf("diff of two %d KiB documents allocated %d MiB", len(base)>>10, alloc>>20)
	}
}

// TestChunkedTextRoundTrips pins correctness of the buffered text build: a
// text node longer than encoding/xml's chunk (4096 bytes) must come out whole
// and trimmed, and mixed whitespace around elements must vanish.
func TestChunkedTextRoundTrips(t *testing.T) {
	long := strings.Repeat("abcd", 3000) // 12000 bytes, three CharData tokens
	blob := "<svg>  <text>\n  " + long + "  \n</text><text>short</text>  </svg>"
	root, err := parseSVG([]byte(blob))
	if err != nil {
		t.Fatal(err)
	}
	if len(root.children) != 2 {
		t.Fatalf("expected two text elements, got %d", len(root.children))
	}
	if got := root.children[0].text; got != long {
		t.Fatalf("chunked text node corrupted: %d bytes, want %d (prefix %q...)", len(got), len(long), got[:min(20, len(got))])
	}
	if got := root.children[1].text; got != "short" {
		t.Fatalf("second text node wrong: %q", got)
	}
	if root.text != "" {
		t.Fatalf("inter-element whitespace must not become root text, got %q", root.text)
	}
}

// TestManyTextNodesAllocsLinear bounds documents of many mid-sized text nodes
// (an exported drawing's labels), the other shape the += used to multiply on.
func TestManyTextNodesAllocsLinear(t *testing.T) {
	gen := func(n int) []byte {
		var b strings.Builder
		b.WriteString("<svg>")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, `<text x="%d" y="%d">%s</text>`, i%500, i/500, strings.Repeat("label", 40))
		}
		b.WriteString("</svg>")
		return []byte(b.String())
	}
	ratio := func(n int) float64 {
		blob := gen(n)
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if _, err := parseSVG(blob); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		return float64(m1.TotalAlloc-m0.TotalAlloc) / float64(len(blob))
	}
	small, big := ratio(500), ratio(4000)
	if big > small*1.25 {
		t.Fatalf("alloc-per-byte grew from %.1fx at 500 text nodes to %.1fx at 4000: superlinear", small, big)
	}
}
