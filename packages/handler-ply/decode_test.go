package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/forgehubproject/fhr/packages/go/scene"
	"github.com/qmuntal/gltf"
)

// built is what a decoder's model becomes, as bytes to compare: its GLB, with
// the accessor bounds written out bit for bit (a NaN bound has no JSON), or
// the error that stopped it. A caller sees one error whichever of decoding and
// building the document raised it (the codec returns either), so the two
// compare alike; stage says which it was.
func built(t *testing.T, decode func([]byte) (*scene.Model, error), blob []byte) []byte {
	b, _ := builtAt(t, decode, blob)
	return b
}

func builtAt(t *testing.T, decode func([]byte) (*scene.Model, error), blob []byte) (out []byte, stage string) {
	t.Helper()
	m, err := decode(blob)
	if err != nil {
		return []byte("error: " + err.Error()), "decode"
	}
	doc, err := m.Document()
	if err != nil {
		return []byte("error: " + err.Error()), "document"
	}
	var buf bytes.Buffer
	for _, a := range doc.Accessors {
		for _, x := range append(a.Min, a.Max...) {
			_ = binary.Write(&buf, binary.LittleEndian, math.Float64bits(x))
		}
		a.Min, a.Max = nil, nil
	}
	enc := gltf.NewEncoder(&buf)
	enc.AsBinary = true
	if err := enc.Encode(doc); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), "glb"
}

var plyTypes = []string{"char", "uchar", "short", "ushort", "int", "uint", "float", "double", "int8", "uint8", "int16", "uint16", "int32", "uint32", "float32", "float64"}

type plyProp struct {
	name, typ, countType string // countType set: a list
}

type plyElem struct {
	name  string
	count int
	props []plyProp
}

// randomPLY is a PLY file of random shape: vertex elements with any mix of
// positions, normals, texture coordinates under each naming, colours (uchar or
// float, with or without alpha) and other properties, lists on vertices,
// faces, edges and elements this handler does not read, in any of the three
// encodings, with indices now and then out of range.
func randomPLY(r *rand.Rand) []byte {
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	scalar := func() string { return plyTypes[r.IntN(len(plyTypes))] }
	floaty := func() string { return pick("float", "double", "float32", "float64", "float", "int", "short") }
	var elems []plyElem
	nverts := 0
	for range 1 + r.IntN(3)/2 { // one vertex element, now and then two
		e := plyElem{name: "vertex", count: r.IntN(30)}
		nverts += e.count
		add := func(names ...string) {
			typ := floaty()
			for _, n := range names {
				e.props = append(e.props, plyProp{name: n, typ: typ})
			}
		}
		add("x", "y", "z")
		if r.IntN(2) == 0 {
			add("nx", "ny", "nz")
		}
		if r.IntN(2) == 0 {
			uv := [][]string{{"s", "t"}, {"u", "v"}, {"texture_u", "texture_v"}, {"texture_s", "texture_t"}}[r.IntN(4)]
			add(uv...)
		}
		if r.IntN(2) == 0 {
			typ := pick("uchar", "uint8", "float", "float32")
			for _, n := range []string{"red", "green", "blue"} {
				e.props = append(e.props, plyProp{name: n, typ: typ})
			}
			if r.IntN(2) == 0 {
				e.props = append(e.props, plyProp{name: "alpha", typ: typ})
			}
		}
		if r.IntN(3) == 0 {
			e.props = append(e.props, plyProp{name: "quality", typ: scalar()})
		}
		if r.IntN(6) == 0 {
			e.props = append(e.props, plyProp{name: "extra", typ: scalar(), countType: pick("uchar", "int")})
		}
		r.Shuffle(len(e.props), func(i, j int) { e.props[i], e.props[j] = e.props[j], e.props[i] })
		elems = append(elems, e)
	}
	if r.IntN(2) == 0 {
		f := plyElem{name: "face", count: r.IntN(12), props: []plyProp{{name: pick("vertex_indices", "vertex_index"), typ: pick("int", "uint", "int32", "uint32"), countType: pick("uchar", "int", "uint8")}}}
		if r.IntN(3) == 0 {
			f.props = append(f.props, plyProp{name: "flags", typ: "uchar"})
		}
		if r.IntN(4) == 0 {
			f.props = append(f.props, plyProp{name: "texcoord", typ: "float", countType: "uchar"})
		}
		elems = append(elems, f)
	}
	if r.IntN(3) == 0 {
		elems = append(elems, plyElem{name: "edge", count: r.IntN(8), props: []plyProp{{name: "vertex1", typ: "int"}, {name: "vertex2", typ: "int"}, {name: "red", typ: "uchar"}}})
	}
	if r.IntN(4) == 0 {
		elems = append(elems, plyElem{name: "material", count: r.IntN(3), props: []plyProp{{name: "ambient", typ: "float"}, {name: "names", typ: "uchar", countType: "uchar"}}})
	}
	r.Shuffle(len(elems), func(i, j int) { elems[i], elems[j] = elems[j], elems[i] })

	format := pick("ascii", "binary_little_endian", "binary_big_endian")
	var b bytes.Buffer
	fmt.Fprintf(&b, "ply\nformat %s 1.0\ncomment random\n", format)
	for _, e := range elems {
		fmt.Fprintf(&b, "element %s %d\n", e.name, e.count)
		for _, p := range e.props {
			if p.countType != "" {
				fmt.Fprintf(&b, "property list %s %s %s\n", p.countType, p.typ, p.name)
			} else {
				fmt.Fprintf(&b, "property %s %s\n", p.typ, p.name)
			}
		}
	}
	b.WriteString("end_header\n")
	var order binary.ByteOrder = binary.LittleEndian
	if format == "binary_big_endian" {
		order = binary.BigEndian
	}
	value := func(typ string, x float64) {
		if format == "ascii" {
			if strings.HasPrefix(typ, "float") || typ == "double" {
				fmt.Fprintf(&b, "%g ", x)
			} else {
				fmt.Fprintf(&b, "%d ", int64(x))
			}
			return
		}
		switch kindOf(typ) {
		case kInt8:
			b.WriteByte(byte(int8(x)))
		case kUint8:
			b.WriteByte(byte(uint8(x)))
		case kInt16:
			_ = binary.Write(&b, order, int16(x))
		case kUint16:
			_ = binary.Write(&b, order, uint16(x))
		case kInt32:
			_ = binary.Write(&b, order, int32(x))
		case kUint32:
			_ = binary.Write(&b, order, uint32(x))
		case kFloat32:
			_ = binary.Write(&b, order, float32(x))
		default:
			_ = binary.Write(&b, order, x)
		}
	}
	num := func(typ string) float64 {
		switch kindOf(typ) {
		case kInt8:
			return float64(r.IntN(256) - 128)
		case kUint8:
			return float64(r.IntN(256))
		case kInt16, kInt32:
			return float64(r.IntN(2000) - 1000)
		case kUint16, kUint32:
			return float64(r.IntN(2000))
		}
		return (r.Float64() - 0.5) * 100
	}
	for _, e := range elems {
		for range e.count {
			for _, p := range e.props {
				if p.countType == "" {
					if (p.name == "vertex1" || p.name == "vertex2") && nverts > 0 {
						value(p.typ, float64(r.IntN(nverts+1))) // now and then out of range
						continue
					}
					value(p.typ, num(p.typ))
					continue
				}
				n := r.IntN(6)
				value(p.countType, float64(n))
				for range n {
					if strings.HasPrefix(p.name, "vertex_ind") && nverts > 0 {
						value(p.typ, float64(r.IntN(nverts+nverts/10+1)))
					} else {
						value(p.typ, num(p.typ))
					}
				}
			}
			if format == "ascii" {
				b.WriteString("\n")
			}
		}
	}
	return b.Bytes()
}

func TestDecodeMatchesTheSliceDecoder(t *testing.T) {
	r := rand.New(rand.NewPCG(357, 1))
	kinds := map[string]int{}
	for i := range 20000 {
		blob := randomPLY(r)
		want, stage := builtAt(t, decodeSlices, blob)
		got := built(t, decode, blob)
		if !bytes.Equal(got, want) {
			t.Fatalf("file %d:\n%s\nstreaming: %.200q\nslices:    %.200q", i, blob[:bytes.Index(blob, []byte("end_header"))], got, want)
		}
		kinds[stage]++
	}
	// The corpus must reach every outcome, or it proves less than it claims.
	if kinds["glb"] < 5000 || kinds["decode"] < 500 || kinds["document"] < 50 {
		t.Fatalf("outcomes %v: the corpus misses some", kinds)
	}
	t.Logf("outcomes: %v", kinds)
}

func TestHostileInputDecodesAsTheSliceDecoderDid(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, good := range hostileSeeds(t) {
		try := func(b []byte) {
			if got, want := built(t, decode, b), built(t, decodeSlices, b); !bytes.Equal(got, want) {
				t.Fatalf("%q:\nstreaming: %.200q\nslices:    %.200q", b, got, want)
			}
		}
		for n := 0; n <= len(good); n++ { // every truncation
			try(good[:n])
		}
		for range 3000 { // corruptions
			b := bytes.Clone(good)
			for range 1 + rng.IntN(6) {
				b[rng.IntN(len(b))] = byte(rng.IntN(256))
			}
			try(b)
		}
	}
}

// A text vertex element is parsed once and its numbers kept, in room made for
// the records the body can hold, not the count it claims: twelve properties a
// vertex and a count as large as the body's tokens hold a twelfth of them.
func TestATextBodyTooShortForItsCountIsNotMadeRoomFor(t *testing.T) {
	const tokens = 1 << 20
	var hdr strings.Builder
	fmt.Fprintf(&hdr, "ply\nformat ascii 1.0\nelement vertex %d\n", tokens)
	for _, p := range []string{"x", "y", "z", "nx", "ny", "nz", "s", "t", "red", "green", "blue", "alpha"} {
		hdr.WriteString("property float " + p + "\n")
	}
	hdr.WriteString("end_header\n")
	blob := append([]byte(hdr.String()), bytes.Repeat([]byte("0 "), tokens)...)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := decode(blob)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "ends early") {
		t.Fatalf("err = %v, want the body ending early", err)
	}
	// Splitting the body takes about 18 bytes a token and the numbers a
	// twelfth of 96; room for the count claimed would be 96 more.
	if got := after.TotalAlloc - before.TotalAlloc; got > 48*tokens {
		t.Fatalf("decoding allocated %d MiB for a %d MiB body", got>>20, len(blob)>>20)
	}
}
