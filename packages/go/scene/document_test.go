package scene

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forgehubproject/fhr/packages/go/fhr"
	"github.com/qmuntal/gltf"
)

// sliceStream is a VertexStream over a FlatPrim's slices.
type sliceStream struct{ p FlatPrim }

func (s sliceStream) Len() int { return len(s.p.Positions) }
func (s sliceStream) Attributes() (bool, bool, bool) {
	return s.p.Normals != nil, s.p.UVs != nil, s.p.Colors != nil
}
func (s sliceStream) Each(f func(*Vertex)) error {
	var v Vertex
	for i := range s.p.Positions {
		v.Position = s.p.Positions[i]
		if s.p.Normals != nil {
			v.Normal = s.p.Normals[i]
		}
		if s.p.UVs != nil {
			v.UV = s.p.UVs[i]
		}
		if s.p.Colors != nil {
			v.Color = s.p.Colors[i]
		}
		f(&v)
	}
	return nil
}

// streamed is m with every primitive's vertices moved into a stream.
func streamed(m *Model) *Model {
	var walk func([]*Object) []*Object
	walk = func(objs []*Object) []*Object {
		var out []*Object
		for _, o := range objs {
			c := *o
			c.Prims = nil
			for _, p := range o.Prims {
				q := *p
				q.Vertices = sliceStream{*p}
				q.Positions, q.Normals, q.UVs, q.Colors = nil, nil, nil, nil
				c.Prims = append(c.Prims, &q)
			}
			c.Children = walk(o.Children)
			out = append(out, &c)
		}
		return out
	}
	return &Model{Roots: walk(m.Roots)}
}

// odd is a float that is now and then one a careless writer gets wrong.
func odd(r *rand.Rand) float64 {
	switch r.IntN(40) {
	case 0:
		return math.NaN()
	case 1:
		return math.Inf(1 - 2*r.IntN(2))
	case 2:
		return math.Copysign(0, -1)
	case 3:
		return 1e300 // beyond float32
	}
	return (r.Float64() - 0.5) * 200
}

func randomModel(r *rand.Rand, depth int) []*Object {
	var objs []*Object
	for range 1 + r.IntN(3) {
		o := &Object{}
		if r.IntN(4) > 0 {
			o.Name = []string{"a", "b", "mesh", "Ü 名"}[r.IntN(4)]
		}
		if r.IntN(3) == 0 {
			m := [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, r.Float64() * 9, 2, 3, 1}
			if r.IntN(2) == 0 {
				m[0] = -1 // mirrored
			}
			o.Matrix = &m
		}
		for range r.IntN(4) {
			n := r.IntN(40)
			p := &FlatPrim{Kind: PrimKind(r.IntN(3)), MaterialIndex: -1}
			for range n {
				p.Positions = append(p.Positions, [3]float64{odd(r), odd(r), odd(r)})
			}
			if r.IntN(2) == 0 {
				p.Normals = make([][3]float64, n)
				for i := range p.Normals {
					switch r.IntN(5) {
					case 0: // zero length: left as it is
					case 1:
						p.Normals[i] = [3]float64{0, 0, 1}
					default:
						p.Normals[i] = [3]float64{odd(r), odd(r), odd(r)}
					}
				}
			}
			if r.IntN(2) == 0 {
				p.UVs = make([][2]float64, n)
				for i := range p.UVs {
					p.UVs[i] = [2]float64{r.Float64(), 1 - r.Float64()}
				}
			}
			if r.IntN(2) == 0 {
				p.Colors = make([][4]float64, n)
				for i := range p.Colors {
					p.Colors[i] = [4]float64{r.Float64(), r.Float64(), float64(r.IntN(256)) / 255, 1}
				}
			}
			if n > 0 && r.IntN(6) > 0 {
				for range r.IntN(3*n) + 1 {
					p.Indices = append(p.Indices, uint32(r.IntN(n)))
				}
			}
			switch r.IntN(4) {
			case 0:
				p.Material = "steel"
			case 1:
				p.BaseColor = &[4]float64{r.Float64(), 0.5, 0.25, []float64{1, 0.5}[r.IntN(2)]}
			}
			o.Prims = append(o.Prims, p)
		}
		if depth < 2 && r.IntN(3) == 0 {
			o.Children = randomModel(r, depth+1)
		}
		objs = append(objs, o)
	}
	return objs
}

// docGLB returns a function that encodes a builder's result as GLB, or names
// its error, so two builders' results compare as bytes. Accessor bounds are
// written out bit for bit and left out of the GLB: a model whose positions
// hold NaN or infinity has bounds JSON cannot carry.
func docGLB(t *testing.T) func(*gltf.Document, error) []byte {
	return func(doc *gltf.Document, err error) []byte {
		t.Helper()
		if err != nil {
			return []byte("error: " + err.Error())
		}
		var bounds []byte
		for _, a := range doc.Accessors {
			for _, x := range append(a.Min, a.Max...) {
				bounds = binary.LittleEndian.AppendUint64(bounds, math.Float64bits(x))
			}
			a.Min, a.Max = nil, nil
		}
		b, err := encodeBlob(doc, true)
		if err != nil {
			t.Fatal(err)
		}
		return append(bounds, b...)
	}
}

// scratchOnDisk lets small buffers map, in a directory on disk, with the
// user's cache pointed away from the real one.
func scratchOnDisk(t *testing.T) {
	dir, err := os.MkdirTemp(".", "scratch-test-")
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(dir)
	t.Cleanup(func() { os.RemoveAll(abs) })
	t.Setenv("TMPDIR", abs)
	t.Setenv("XDG_CACHE_HOME", abs)
	old := fhr.ScratchMin
	fhr.ScratchMin = 1
	t.Cleanup(func() { fhr.ScratchMin = old })
}

func TestDocumentMatchesTheModelerBuilder(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 357))
	check := func(t *testing.T, iters int) {
		glb := docGLB(t)
		for i := range iters {
			m := &Model{Roots: randomModel(r, 0)}
			want := glb(modelerDocument(m))
			if doc, err := m.Document(); err == nil && len(doc.Buffers) > 0 {
				// Sized exactly up front: had bufferSize been wrong, the buffer
				// would have been grown instead, the same bytes in more memory.
				if d := doc.Buffers[0].Data; cap(d) != len(d) {
					t.Fatalf("model %d: buffer of %d bytes in %d", i, len(d), cap(d))
				}
			}
			if got := glb(m.Document()); !bytes.Equal(got, want) {
				t.Fatalf("model %d: the builder's GLB differs from modeler's (%d vs %d bytes)", i, len(got), len(want))
			}
			if got := glb(streamed(m).Document()); !bytes.Equal(got, want) {
				t.Fatalf("model %d: built from a vertex stream, the GLB differs from modeler's", i)
			}
		}
	}
	t.Run("heap", func(t *testing.T) { check(t, 3000) })
	t.Run("scratch", func(t *testing.T) { scratchOnDisk(t); check(t, 100) })
}

func TestDocumentRefusesWhatTheModelerBuilderRefused(t *testing.T) {
	bad := []*FlatPrim{
		{Positions: [][3]float64{{0, 0, 0}, {1, 0, 0}}, Normals: [][3]float64{{0, 0, 1}}, Indices: []uint32{0, 1}},
		{Positions: [][3]float64{{0, 0, 0}}, Indices: []uint32{0, 1}},
	}
	for _, p := range bad {
		m := &Model{Roots: []*Object{{Name: "x", Prims: []*FlatPrim{p}}}}
		_, want := modelerDocument(m)
		_, got := m.Document()
		if want == nil || got == nil || got.Error() != want.Error() {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

// shortStream says it has more vertices than it gives.
type shortStream struct{ sliceStream }

func (s shortStream) Len() int { return s.sliceStream.Len() + 1 }

func TestAStreamThatGivesTooFewVerticesIsAnError(t *testing.T) {
	p := FlatPrim{Positions: [][3]float64{{0, 0, 0}, {1, 0, 0}}, Indices: []uint32{0, 1}}
	m := &Model{Roots: []*Object{{Prims: []*FlatPrim{{Kind: KindLines, Indices: p.Indices, Vertices: shortStream{sliceStream{p}}}}}}}
	if _, err := m.Document(); err == nil {
		t.Fatal("a stream short of its stated length built a document")
	}
}

func TestABigGLBIsWrittenAsTheEncoderWritesIt(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 57))
	scratchOnDisk(t)
	for i := range 200 {
		doc, err := (&Model{Roots: randomModel(r, 0)}).Document()
		if err != nil {
			continue
		}
		for _, a := range doc.Accessors { // bounds JSON can carry
			a.Min, a.Max = nil, nil
		}
		var want bytes.Buffer
		enc := gltf.NewEncoder(&want)
		enc.AsBinary = true
		if err := enc.Encode(doc); err != nil {
			t.Fatal(err)
		}
		got, err := encodeBlob(doc, true)
		if err != nil || !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("model %d: %v, %d bytes, want %d", i, err, len(got), want.Len())
		}
	}
}

func TestAGLBTooBigToStateItsLengthIsRefused(t *testing.T) {
	scratchOnDisk(t)
	old := maxGLB
	maxGLB = 1000
	t.Cleanup(func() { maxGLB = old })
	p := &FlatPrim{Kind: KindPoints}
	for i := range 100 {
		p.Positions = append(p.Positions, [3]float64{float64(i), 0, 0})
		p.Indices = append(p.Indices, uint32(i))
	}
	doc, err := (&Model{Roots: []*Object{{Name: "cloud", Prims: []*FlatPrim{p}}}}).Document()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encodeBlob(doc, true); err == nil || !strings.Contains(err.Error(), "over the 4.3 GB (4 GiB) a GLB can hold") {
		t.Fatalf("err = %v", err)
	}
}

// distinctSumBySort is how the centroid's sum was taken before it was split
// across processors: one sort, repeats dropped, added in order.
func distinctSumBySort(verts [][3]uint32) (sum [3]float64, n int) {
	v := slices.Clone(verts)
	slices.SortFunc(v, compareVert)
	v = slices.Compact(v)
	for _, x := range v {
		for k := range 3 {
			sum[k] += float64(math.Float32frombits(x[k]))
		}
	}
	return sum, len(v)
}

func TestTheCentroidSumIsTheOneSortWouldGive(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 22))
	special := []uint32{0, 0x80000000, 0x7f800000, 0xff800000, 0x7fc00000, 0xffc00001, 1, 0x3f800000}
	for _, n := range []int{0, 1, 2, 3, 100, 1 << 16, 1<<16 + 1, 3 << 16, 250_000, 1 << 20} {
		for _, procs := range []int{1, 2, 3, 8, 16} {
			verts := make([][3]uint32, n)
			for i := range verts {
				for k := range 3 {
					switch r.IntN(10) {
					case 0:
						verts[i][k] = special[r.IntN(len(special))]
					case 1, 2: // few distinct values: many repeats
						verts[i][k] = math.Float32bits(float32(r.IntN(4)))
					default:
						verts[i][k] = math.Float32bits(float32((r.Float64() - 0.5) * 1e4))
					}
				}
				if i > 0 && r.IntN(5) == 0 {
					verts[i] = verts[r.IntN(i)] // a repeated vertex
				}
			}
			wantSum, wantN := distinctSumBySort(verts)
			old := runtime.GOMAXPROCS(procs)
			gotSum, gotN := sortedDistinctSum(verts)
			runtime.GOMAXPROCS(old)
			for k := range 3 {
				// Bit for bit, but any NaN for a NaN: WebAssembly leaves a NaN
				// result's bits open, and V8 picks them by operand order.
				same := math.Float64bits(gotSum[k]) == math.Float64bits(wantSum[k]) || math.IsNaN(gotSum[k]) && math.IsNaN(wantSum[k])
				if !same {
					t.Fatalf("n=%d procs=%d: sum %v, want %v", n, procs, gotSum, wantSum)
				}
			}
			if gotN != wantN {
				t.Fatalf("n=%d procs=%d: %d distinct, want %d", n, procs, gotN, wantN)
			}
		}
	}
}

// cloudCodec decodes any file as a point cloud of len(file) points.
var cloudCodec = &Codec{ID: "cloud", Formats: []string{".cloud"}, Decode: func(b Blob) (*Model, error) {
	p := &FlatPrim{Kind: KindPoints, MaterialIndex: -1}
	for i := range b {
		p.Positions = append(p.Positions, [3]float64{float64(i), 0, 0})
		p.Indices = append(p.Indices, uint32(i))
	}
	return &Model{Roots: []*Object{{Name: "cloud", Prims: []*FlatPrim{p}}}}, nil
}}

func TestAPreviewTooBigForAGLBIsRefusedBeforeItIsBuilt(t *testing.T) {
	old := maxGLB
	maxGLB = 1000 // 100 points are 1600 bytes of buffer
	t.Cleanup(func() { maxGLB = old })
	h := cloudCodec.Handler()
	for name, call := range map[string]func(Blob) (Blob, error){"preview": h.Preview, "import": h.Import} {
		if _, err := call(make(Blob, 100)); err == nil || !strings.Contains(err.Error(), "over the 4.3 GB (4 GiB) a GLB can hold") {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := call(make(Blob, 10)); err != nil {
			t.Errorf("%s of a small model: %v", name, err)
		}
	}
}

// failingStream fails partway through.
type failingStream struct{ sliceStream }

func (failingStream) Each(f func(*Vertex)) error { return fmt.Errorf("the file shrank") }

func TestAStreamThatFailsFailsTheDocument(t *testing.T) {
	p := FlatPrim{Positions: [][3]float64{{0, 0, 0}, {1, 0, 0}}, Indices: []uint32{0, 1}}
	m := &Model{Roots: []*Object{{Prims: []*FlatPrim{{Kind: KindLines, Indices: p.Indices, Vertices: failingStream{sliceStream{p}}}}}}}
	if _, err := m.Document(); err == nil || !strings.Contains(err.Error(), "the file shrank") {
		t.Fatalf("err = %v", err)
	}
}
