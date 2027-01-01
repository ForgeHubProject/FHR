// Package main is the PLY (Polygon File Format / Stanford Triangle Format)
// handler: ASCII and binary (little- and big-endian) files, with positions,
// normals, texture coordinates, vertex colours, polygon faces, edges, and bare
// point clouds. A PLY has no named objects, so a file is one object called
// "mesh"; the semantic diff is over the glTF that object becomes.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/forgehubproject/fhr/packages/go/scene"
)

// Codec is the PLY format.
var Codec = &scene.Codec{
	ID:      "ply",
	Formats: []string{".ply"},
	Decode:  decode,
	Encode:  encode,
}

type prop struct {
	name      string
	typ       string // scalar type, or the element type of a list
	list      bool
	countType string // list length type
}

type element struct {
	name  string
	count int
	props []prop
}

type header struct {
	format   string // ascii | binary_little_endian | binary_big_endian
	elements []*element
}

var typeSize = map[string]int{
	"char": 1, "uchar": 1, "short": 2, "ushort": 2, "int": 4, "uint": 4, "float": 4, "double": 8,
	"int8": 1, "uint8": 1, "int16": 2, "uint16": 2, "int32": 4, "uint32": 4, "float32": 4, "float64": 8,
}

func parseHeader(blob []byte) (*header, []byte, error) {
	if !bytes.HasPrefix(blob, []byte("ply")) {
		return nil, nil, fmt.Errorf("not a PLY file: missing \"ply\" magic")
	}
	h := &header{}
	rest := blob
	var cur *element
	for first := true; ; first = false {
		nl := bytes.IndexByte(rest, '\n')
		if nl < 0 {
			return nil, nil, fmt.Errorf("PLY header has no end_header")
		}
		line := strings.TrimSpace(string(rest[:nl]))
		rest = rest[nl+1:]
		f := strings.Fields(line)
		if first {
			if line != "ply" {
				return nil, nil, fmt.Errorf("not a PLY file: bad magic line %q", line)
			}
			continue
		}
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "format":
			if len(f) < 2 {
				return nil, nil, fmt.Errorf("bad format line %q", line)
			}
			h.format = f[1]
			if h.format != "ascii" && h.format != "binary_little_endian" && h.format != "binary_big_endian" {
				return nil, nil, fmt.Errorf("unknown PLY format %q", h.format)
			}
		case "comment", "obj_info":
		case "element":
			if len(f) != 3 {
				return nil, nil, fmt.Errorf("bad element line %q", line)
			}
			n, err := strconv.Atoi(f[2])
			if err != nil || n < 0 {
				return nil, nil, fmt.Errorf("bad element count in %q", line)
			}
			cur = &element{name: f[1], count: n}
			h.elements = append(h.elements, cur)
		case "property":
			if cur == nil {
				return nil, nil, fmt.Errorf("property before any element: %q", line)
			}
			p := prop{}
			switch {
			case len(f) == 5 && f[1] == "list":
				p = prop{name: f[4], typ: f[3], list: true, countType: f[2]}
				if _, ok := typeSize[p.countType]; !ok {
					return nil, nil, fmt.Errorf("unknown type %q", p.countType)
				}
			case len(f) == 3:
				p = prop{name: f[2], typ: f[1]}
			default:
				return nil, nil, fmt.Errorf("bad property line %q", line)
			}
			if _, ok := typeSize[p.typ]; !ok {
				return nil, nil, fmt.Errorf("unknown type %q", p.typ)
			}
			cur.props = append(cur.props, p)
		case "end_header":
			if h.format == "" {
				return nil, nil, fmt.Errorf("PLY header has no format line")
			}
			return h, rest, nil
		default:
			return nil, nil, fmt.Errorf("unknown header keyword %q", f[0])
		}
	}
}

// reader yields successive numbers from either the ASCII or binary body.
type reader struct {
	ascii []string // remaining ASCII tokens
	bin   []byte
	order binary.ByteOrder
	err   error
}

func newReader(h *header, body []byte) *reader {
	r := &reader{}
	switch h.format {
	case "ascii":
		r.ascii = strings.Fields(string(body))
	case "binary_little_endian":
		r.bin, r.order = body, binary.LittleEndian
	default:
		r.bin, r.order = body, binary.BigEndian
	}
	return r
}

func (r *reader) next(typ string) float64 {
	if r.err != nil {
		return 0
	}
	if r.bin == nil && r.order == nil { // ASCII
		if len(r.ascii) == 0 {
			r.err = fmt.Errorf("PLY body ends early")
			return 0
		}
		t := r.ascii[0]
		r.ascii = r.ascii[1:]
		v, err := strconv.ParseFloat(t, 64)
		if err != nil {
			r.err = fmt.Errorf("bad number %q in PLY body", t)
		}
		return v
	}
	n := typeSize[typ]
	if len(r.bin) < n {
		r.err = fmt.Errorf("PLY body ends early")
		return 0
	}
	v := valueOf(kindOf(typ), r.bin[:n], r.order)
	r.bin = r.bin[n:]
	return v
}

// kind is a scalar type as valueOf decodes it.
type kind uint8

const (
	kInt8 kind = iota
	kUint8
	kInt16
	kUint16
	kInt32
	kUint32
	kFloat32
	kFloat64
)

func kindOf(typ string) kind {
	switch typ {
	case "char", "int8":
		return kInt8
	case "uchar", "uint8":
		return kUint8
	case "short", "int16":
		return kInt16
	case "ushort", "uint16":
		return kUint16
	case "int", "int32":
		return kInt32
	case "uint", "uint32":
		return kUint32
	case "float", "float32":
		return kFloat32
	default: // double, float64
		return kFloat64
	}
}

// valueOf decodes one binary scalar of kind k from the front of b.
func valueOf(k kind, b []byte, order binary.ByteOrder) float64 {
	switch k {
	case kInt8:
		return float64(int8(b[0]))
	case kUint8:
		return float64(b[0])
	case kInt16:
		return float64(int16(order.Uint16(b)))
	case kUint16:
		return float64(order.Uint16(b))
	case kInt32:
		return float64(int32(order.Uint32(b)))
	case kUint32:
		return float64(order.Uint32(b))
	case kFloat32:
		return float64(math.Float32frombits(order.Uint32(b)))
	default:
		return math.Float64frombits(order.Uint64(b))
	}
}

// remaining is how many more values the body can still hold at the very most:
// the cap that keeps a hostile element count from allocating gigabytes.
func (r *reader) remaining() int {
	if r.bin == nil && r.order == nil {
		return len(r.ascii)
	}
	return len(r.bin)
}

func decode(blob []byte) (*scene.Model, error) {
	h, body, err := parseHeader(blob)
	if err != nil {
		return nil, err
	}
	r := newReader(h, body)
	var (
		verts    plyVertices
		faceIdx  []uint32 // every face's vertex indices, one face after another
		faceEnds []int    // where each face's indices end in faceIdx
		edges    [][2]uint32
	)
	for _, e := range h.elements {
		if e.count > r.remaining() {
			return nil, fmt.Errorf("element %q claims %d entries but the body is too short", e.name, e.count)
		}
		switch e.name {
		case "vertex":
			seg, err := verts.add(r, e)
			if err != nil {
				return nil, err
			}
			if err := seg.skip(r); err != nil {
				return nil, err
			}
		case "face":
			listIdx := -1
			for i, p := range e.props {
				if p.list && (p.name == "vertex_indices" || p.name == "vertex_index") {
					listIdx = i
				}
			}
			if listIdx < 0 {
				return nil, fmt.Errorf("face element has no vertex_indices list")
			}
			for i := 0; i < e.count; i++ {
				for j, p := range e.props {
					if !p.list {
						r.next(p.typ)
						continue
					}
					n := int(r.next(p.countType))
					if n < 0 || n > r.remaining() {
						return nil, fmt.Errorf("face %d has an impossible vertex count %d", i, n)
					}
					for k := 0; k < n; k++ {
						v := uint32(r.next(p.typ))
						if j == listIdx {
							faceIdx = append(faceIdx, v)
						}
					}
					if j == listIdx {
						faceEnds = append(faceEnds, len(faceIdx))
					}
				}
				if r.err != nil {
					return nil, r.err
				}
			}
		case "edge":
			c1, c2 := -1, -1
			for i, p := range e.props {
				switch p.name {
				case "vertex1":
					c1 = i
				case "vertex2":
					c2 = i
				}
			}
			for i := 0; i < e.count; i++ {
				var a, b float64
				for j, p := range e.props {
					v := r.next(p.typ)
					if j == c1 {
						a = v
					}
					if j == c2 {
						b = v
					}
				}
				if r.err != nil {
					return nil, r.err
				}
				if c1 >= 0 && c2 >= 0 {
					edges = append(edges, [2]uint32{uint32(a), uint32(b)})
				}
			}
		default: // an element this handler does not interpret: read past it
			for i := 0; i < e.count; i++ {
				for _, p := range e.props {
					if !p.list {
						r.next(p.typ)
						continue
					}
					n := int(r.next(p.countType))
					if n < 0 || n > r.remaining() {
						return nil, fmt.Errorf("element %q has an impossible list length %d", e.name, n)
					}
					for k := 0; k < n; k++ {
						r.next(p.typ)
					}
				}
				if r.err != nil {
					return nil, r.err
				}
			}
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	nv := verts.Len()
	if nv == 0 {
		return &scene.Model{}, nil
	}
	consistent := verts.settle()

	obj := &scene.Object{Name: "mesh"}
	add := func(kind scene.PrimKind, idx []uint32) {
		obj.Prims = append(obj.Prims, &scene.FlatPrim{Kind: kind, MaterialIndex: -1, Vertices: &verts, Indices: idx})
	}
	var tri, line, point []uint32
	ntri, start := 0, 0
	for _, end := range faceEnds {
		ntri += max(0, end-start-2)
		start = end
	}
	if ntri > 0 {
		tri = make([]uint32, 0, 3*ntri)
	}
	start = 0
	for fi, end := range faceEnds {
		f := faceIdx[start:end]
		start = end
		for _, i := range f {
			if int(i) >= nv {
				return nil, fmt.Errorf("face %d refers to vertex %d of %d", fi, i, nv)
			}
		}
		for k := 1; k+1 < len(f); k++ { // fan-triangulate polygons
			tri = append(tri, f[0], f[k], f[k+1])
		}
	}
	for _, e := range edges {
		if int(e[0]) >= nv || int(e[1]) >= nv {
			return nil, fmt.Errorf("edge refers to a vertex out of range")
		}
		line = append(line, e[0], e[1])
	}
	if len(faceEnds) == 0 && len(edges) == 0 { // a point cloud
		point = make([]uint32, nv)
		for i := range point {
			point[i] = uint32(i)
		}
	}
	if len(tri) > 0 {
		add(scene.KindTriangles, tri)
	}
	if len(line) > 0 {
		add(scene.KindLines, line)
	}
	if len(point) > 0 {
		add(scene.KindPoints, point)
	}
	// Several vertex elements whose attributes differ leave an attribute on
	// only some vertices: the model cannot be built, as before.
	if len(obj.Prims) > 0 && !consistent {
		return nil, fmt.Errorf("object %q: attribute counts disagree with positions", obj.Name)
	}
	return &scene.Model{Roots: []*scene.Object{obj}}, nil
}

// plyVertices is the file's vertices as a scene.VertexStream. A binary
// element is where its records are and how to read them, never the vertices
// themselves: a hundred-million-point scan is held as the file it is (mapped,
// not read), and each vertex is decoded as Model.Document writes it. Text has
// to be parsed to be read past, so an ASCII element keeps the numbers it gave.
type plyVertices struct {
	segs []*vertexSegment
	// The attributes the model has. As ever, normals and colours are the last
	// vertex element's, and texture coordinates any element's, from the first
	// that has them on.
	hasN, hasUV, hasC bool
}

// vertexSegment is one vertex element.
type vertexSegment struct {
	r     reader // at the element's first record, if read in place
	count int
	props []prop
	// Columns of x, y, z, nx, ny, nz, u, v, red, green, blue, alpha, a missing
	// name reading column 0, as a map lookup gave.
	x, y, z, nx, ny, nz, u, v, red, green, blue, alpha int
	hasN, hasUV, hasC, hasA                            bool // what this element gave
	colorScale                                         float64
	// need is the columns a vertex is built from, sorted and distinct.
	need []int
	// fixed: binary records of one size (no list properties), read in place:
	// off and kinds are each property's offset in the record, and its type.
	fixed   bool
	recSize int
	off     []int
	kinds   []kind
	// vals: the need columns of every record, one record after another, for
	// records that can't be read in place (ASCII, or a list on a vertex). They
	// are parsed once, as the element is read, and kept as numbers.
	vals []float64
}

// add records a vertex element read from r on, as the slice decoder read it.
func (vs *plyVertices) add(r *reader, e *element) (*vertexSegment, error) {
	col := map[string]int{}
	for i, p := range e.props {
		if !p.list {
			col[p.name] = i
		}
	}
	has := func(names ...string) bool {
		for _, n := range names {
			if _, ok := col[n]; !ok {
				return false
			}
		}
		return true
	}
	if !has("x", "y", "z") {
		return nil, fmt.Errorf("vertex element lacks x/y/z")
	}
	s := &vertexSegment{r: *r, count: e.count, props: e.props}
	s.x, s.y, s.z = col["x"], col["y"], col["z"]
	s.hasN = has("nx", "ny", "nz")
	s.nx, s.ny, s.nz = col["nx"], col["ny"], col["nz"]
	uName, vName := "", ""
	for _, pair := range [][2]string{{"s", "t"}, {"u", "v"}, {"texture_u", "texture_v"}, {"texture_s", "texture_t"}} {
		if has(pair[0], pair[1]) {
			uName, vName, vs.hasUV = pair[0], pair[1], true
			break
		}
	}
	s.u, s.v, s.hasUV = col[uName], col[vName], vs.hasUV
	s.hasC = has("red", "green", "blue")
	s.hasA = has("alpha")
	s.red, s.green, s.blue, s.alpha = col["red"], col["green"], col["blue"], col["alpha"]
	s.colorScale = 1.0 / 255 // uchar colours; float colours are already 0..1
	if s.hasC && strings.HasPrefix(e.props[col["red"]].typ, "float") {
		s.colorScale = 1
	}
	vs.hasN, vs.hasC = s.hasN, s.hasC
	s.need = []int{s.x, s.y, s.z, s.nx, s.ny, s.nz, s.u, s.v, s.red, s.green, s.blue, s.alpha}
	slices.Sort(s.need)
	s.need = slices.Compact(s.need)
	if r.bin != nil || r.order != nil {
		s.fixed = true
		for _, p := range e.props {
			if p.list {
				s.fixed = false
				break
			}
			s.off = append(s.off, s.recSize)
			s.kinds = append(s.kinds, kindOf(p.typ))
			s.recSize += typeSize[p.typ]
		}
	}
	vs.segs = append(vs.segs, s)
	return s, nil
}

// skip moves r past the segment's records, reporting what reading them would.
// Records that can't be read in place are read here, once, and their need
// columns kept for each.
func (s *vertexSegment) skip(r *reader) error {
	if s.fixed {
		if len(r.bin) < s.count*s.recSize {
			r.err = fmt.Errorf("PLY body ends early")
			return r.err
		}
		r.bin = r.bin[s.count*s.recSize:]
		return nil
	}
	// Each record takes at least a value per property, so the body holds
	// no more records than this whatever the count claims.
	n := min(s.count, r.remaining()/len(s.props))
	s.vals = make([]float64, 0, n*len(s.need))
	vals := make([]float64, len(s.props))
	for i := 0; i < s.count; i++ {
		for j, p := range s.props {
			if p.list { // a list on a vertex: read and discard
				n := int(r.next(p.countType))
				for k := 0; k < n && r.err == nil; k++ {
					r.next(p.typ)
				}
				continue
			}
			vals[j] = r.next(p.typ)
		}
		if r.err != nil {
			return r.err
		}
		for _, j := range s.need {
			s.vals = append(s.vals, vals[j])
		}
	}
	s.r = reader{} // nothing is read from the body again
	return nil
}

// each calls f with each of the segment's vertices.
func (s *vertexSegment) each(r *reader, f func(*scene.Vertex)) error {
	vals := make([]float64, len(s.props))
	var v scene.Vertex
	if s.fixed {
		// Only the columns a vertex is built from are decoded.
		body := r.bin
		for i := 0; i < s.count; i++ {
			rec := body[i*s.recSize:]
			for _, j := range s.need {
				vals[j] = valueOf(s.kinds[j], rec[s.off[j]:], r.order)
			}
			s.vertex(vals, &v)
			f(&v)
		}
		return nil
	}
	k := len(s.need)
	for i := 0; i < s.count; i++ {
		rec := s.vals[i*k : (i+1)*k]
		for c, j := range s.need {
			vals[j] = rec[c]
		}
		s.vertex(vals, &v)
		f(&v)
	}
	return nil
}

// vertex builds a vertex from a record's values, as the slice decoder did.
func (s *vertexSegment) vertex(vals []float64, v *scene.Vertex) {
	v.Position = [3]float64{vals[s.x], vals[s.y], vals[s.z]}
	if s.hasN {
		v.Normal = [3]float64{vals[s.nx], vals[s.ny], vals[s.nz]}
	}
	if s.hasUV {
		v.UV = [2]float64{vals[s.u], 1 - vals[s.v]}
	}
	if s.hasC {
		v.Color = [4]float64{vals[s.red] * s.colorScale, vals[s.green] * s.colorScale, vals[s.blue] * s.colorScale, 1}
		if s.hasA {
			v.Color[3] = vals[s.alpha] * s.colorScale
		}
	}
}

// settle decides the attributes the model has, once every vertex element is
// read, and says whether the vertices agree on them. An attribute the elements
// call for is the model's when every vertex has it, and not when none does;
// some vertices having it is the disagreement.
func (vs *plyVertices) settle() (consistent bool) {
	consistent = true
	one := func(want bool, has func(*vertexSegment) bool) bool {
		if !want {
			return false
		}
		with, all := 0, 0
		for _, s := range vs.segs {
			all += s.count
			if has(s) {
				with += s.count
			}
		}
		if with > 0 && with < all {
			consistent = false
		}
		return with > 0
	}
	vs.hasN = one(vs.hasN, func(s *vertexSegment) bool { return s.hasN })
	vs.hasUV = one(vs.hasUV, func(s *vertexSegment) bool { return s.hasUV })
	vs.hasC = one(vs.hasC, func(s *vertexSegment) bool { return s.hasC })
	return consistent
}

func (vs *plyVertices) Len() int {
	n := 0
	for _, s := range vs.segs {
		n += s.count
	}
	return n
}

func (vs *plyVertices) Attributes() (normals, uvs, colors bool) { return vs.hasN, vs.hasUV, vs.hasC }

func (vs *plyVertices) Each(f func(*scene.Vertex)) error {
	for _, s := range vs.segs {
		r := s.r
		if err := s.each(&r, f); err != nil {
			return err
		}
	}
	return nil
}

// encode writes every primitive in the scene as one little-endian binary PLY:
// a shared vertex list, triangle faces, line edges, and — when nothing else is
// drawn — the points. Normals, UVs and colours are written only when every
// primitive has them (a PLY vertex has the same properties throughout).
func encode(roots []*scene.FlatNode, _ string) ([]byte, error) {
	var prims []*scene.FlatPrim
	scene.Walk(roots, func(n *scene.FlatNode, _ int) { prims = append(prims, n.Prims...) })
	if len(prims) == 0 {
		return nil, fmt.Errorf("the scene has nothing to write")
	}
	all := func(has func(*scene.FlatPrim) bool) bool {
		for _, p := range prims {
			if !has(p) {
				return false
			}
		}
		return true
	}
	wantN := all(func(p *scene.FlatPrim) bool { return p.Normals != nil })
	wantUV := all(func(p *scene.FlatPrim) bool { return p.UVs != nil })
	wantC := all(func(p *scene.FlatPrim) bool { return p.Colors != nil })

	type vtx struct {
		p, n [3]float32
		uv   [2]float32
		c    [4]uint8
	}
	var vs []vtx
	var faces, edges [][]uint32
	var points int
	for _, p := range prims {
		base := uint32(len(vs))
		for i, v := range p.Positions {
			x := vtx{p: [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}}
			if wantN {
				n := p.Normals[i]
				x.n = [3]float32{float32(n[0]), float32(n[1]), float32(n[2])}
			}
			if wantUV {
				x.uv = [2]float32{float32(p.UVs[i][0]), float32(1 - p.UVs[i][1])}
			}
			if wantC {
				for k, c := range p.Colors[i] {
					x.c[k] = uint8(math.Round(math.Max(0, math.Min(1, c)) * 255))
				}
			}
			vs = append(vs, x)
		}
		switch p.Kind {
		case scene.KindTriangles:
			for i := 0; i+2 < len(p.Indices); i += 3 {
				faces = append(faces, []uint32{base + p.Indices[i], base + p.Indices[i+1], base + p.Indices[i+2]})
			}
		case scene.KindLines:
			for i := 0; i+1 < len(p.Indices); i += 2 {
				edges = append(edges, []uint32{base + p.Indices[i], base + p.Indices[i+1]})
			}
		case scene.KindPoints:
			points += len(p.Indices)
		}
	}

	var b bytes.Buffer
	b.WriteString("ply\nformat binary_little_endian 1.0\ncomment Exported by FHR ply handler\n")
	fmt.Fprintf(&b, "element vertex %d\nproperty float x\nproperty float y\nproperty float z\n", len(vs))
	if wantN {
		b.WriteString("property float nx\nproperty float ny\nproperty float nz\n")
	}
	if wantUV {
		b.WriteString("property float s\nproperty float t\n")
	}
	if wantC {
		b.WriteString("property uchar red\nproperty uchar green\nproperty uchar blue\nproperty uchar alpha\n")
	}
	if len(faces) > 0 {
		fmt.Fprintf(&b, "element face %d\nproperty list uchar int vertex_indices\n", len(faces))
	}
	if len(edges) > 0 {
		fmt.Fprintf(&b, "element edge %d\nproperty int vertex1\nproperty int vertex2\n", len(edges))
	}
	b.WriteString("end_header\n")
	le := binary.LittleEndian
	for _, v := range vs {
		_ = binary.Write(&b, le, v.p)
		if wantN {
			_ = binary.Write(&b, le, v.n)
		}
		if wantUV {
			_ = binary.Write(&b, le, v.uv)
		}
		if wantC {
			b.Write(v.c[:])
		}
	}
	for _, f := range faces {
		b.WriteByte(3)
		for _, i := range f {
			_ = binary.Write(&b, le, int32(i))
		}
	}
	for _, e := range edges {
		_ = binary.Write(&b, le, int32(e[0]))
		_ = binary.Write(&b, le, int32(e[1]))
	}
	return b.Bytes(), nil
}
