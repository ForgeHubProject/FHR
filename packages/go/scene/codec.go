package scene

import (
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/forgehubproject/fhr/packages/go/fhr"
	"github.com/qmuntal/gltf"
)

// A Codec is a 3D format reduced to its two real jobs: reading its bytes into
// a Model, and writing a flattened scene back out. Handler turns that pair into
// a complete FHR handler — semantic diff, import, export and preview all
// derive from the same glTF the model builds — so adding a format to the 3D
// family costs a parser and a writer, never a diff or a converter.
type Codec struct {
	ID      string
	Formats []string // extensions, lowercase with the dot
	// Decode reads one file. It is never called with an empty blob.
	Decode func(Blob) (*Model, error)
	// Encode writes a flattened scene (Flatten) as one of Formats. Nil for a
	// format that is read but not written; use ReadOnly for its handler.
	Encode func(roots []*FlatNode, format string) (Blob, error)
	// Merge is not offered: formats without stable element identity cannot be
	// merged semantically, and forge falls back to blob-pick for them.
}

// Model is a decoded file: a forest of objects.
type Model struct {
	Roots []*Object
}

// Object is one named thing in a model. Prims are in the object's own
// space; Matrix (column-major, glTF's layout), when set, places it in its
// parent's.
type Object struct {
	Name     string
	Matrix   *[16]float64
	Prims    []*FlatPrim
	Children []*Object
}

// Info is the handler's declaration for fhr.Run.
func (c *Codec) Info() fhr.Info {
	return fhr.Info{ID: c.ID, Formats: c.Formats, Capabilities: &fhr.Capabilities{SemanticCompare: true}}
}

// Handler returns the FHR handler for the codec.
func (c *Codec) Handler() *CodecHandler { return &CodecHandler{c: c} }

// CodecHandler is the handler a Codec derives. It implements fhr.Handler,
// Previewer, Importer and Exporter.
type CodecHandler struct{ c *Codec }

func (h *CodecHandler) Match(path string) bool {
	return slices.Contains(h.c.Formats, strings.ToLower(filepath.Ext(path)))
}

func (h *CodecHandler) document(blob Blob) (*gltf.Document, error) {
	if len(blob) == 0 {
		return (&Model{}).Document()
	}
	m, err := h.c.Decode(blob)
	if err != nil {
		return nil, err
	}
	return m.Document()
}

// Diff compares the two files as the glTF scenes they describe. An empty blob
// is the added/deleted-file case.
func (h *CodecHandler) Diff(base, head Blob) (StructuredDiff, error) {
	a, err := h.document(base)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("base: %w", err)
	}
	b, err := h.document(head)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("head: %w", err)
	}
	return StructuredDiff{Version: "1.0", Format: h.c.ID, Changes: DiffDocuments(a, b)}, nil
}

// ReadOnly returns a handler that reads the format but declares no export — for
// a format that cannot be written (a codec with a nil Encode). A handler whose
// Export always fails would still advertise one, so the method has to be absent.
func (c *Codec) ReadOnly() fhr.Handler { return readOnly{c.Handler()} }

type readOnly struct{ h *CodecHandler }

func (r readOnly) Match(path string) bool                 { return r.h.Match(path) }
func (r readOnly) Diff(a, b Blob) (StructuredDiff, error) { return r.h.Diff(a, b) }
func (r readOnly) Merge(a, b, c Blob) (Blob, *ConflictInfo, error) {
	return r.h.Merge(a, b, c)
}
func (r readOnly) Import(blob Blob) (Blob, error)  { return r.h.Import(blob) }
func (r readOnly) PreviewMediaType() string        { return r.h.PreviewMediaType() }
func (r readOnly) Preview(blob Blob) (Blob, error) { return r.h.Preview(blob) }

// Merge is unsupported; see Codec.
func (h *CodecHandler) Merge(_, _, _ Blob) (Blob, *ConflictInfo, error) {
	return nil, nil, fmt.Errorf("semantic merge is not supported for %s", h.c.ID)
}

// glbDocument is document for a result that is a GLB, refused before it is
// built when its buffer alone is more than a GLB can hold: building the 4.7 GB
// of a hundred-million-point scan only to find that out took half a minute.
func (h *CodecHandler) glbDocument(blob Blob) (*gltf.Document, error) {
	if len(blob) == 0 {
		return h.document(blob)
	}
	m, err := h.c.Decode(blob)
	if err != nil {
		return nil, err
	}
	if n := bufferSize(m.Roots, 0); n > maxGLB {
		return nil, fmt.Errorf("the model is %.1f GB as a GLB, over the 4.3 GB (4 GiB) a GLB can hold", float64(n)/1e9)
	}
	return m.Document()
}

// Import converts the file to a GLB, faithfully.
func (h *CodecHandler) Import(blob Blob) (Blob, error) {
	doc, err := h.glbDocument(blob)
	if err != nil {
		return nil, err
	}
	return encodeBlob(doc, true)
}

// PreviewMediaType is the GLB the preview produces.
func (h *CodecHandler) PreviewMediaType() string { return fhr.MediaTypeGLB }

// Preview is Import dressed with a viewable surface (DressForPreview).
func (h *CodecHandler) Preview(blob Blob) (Blob, error) {
	doc, err := h.glbDocument(blob)
	if err != nil {
		return nil, err
	}
	DressForPreview(doc)
	return encodeBlob(doc, true)
}

// Export writes a GLB as one of the codec's formats.
func (h *CodecHandler) Export(glb Blob, format string) (Blob, error) {
	format = strings.ToLower(format)
	if !slices.Contains(h.c.Formats, format) {
		return nil, fmt.Errorf("%s exports %v, not %q", h.c.ID, h.c.Formats, format)
	}
	roots, err := Flatten(glb)
	if err != nil {
		return nil, fmt.Errorf("reading glTF: %w", err)
	}
	return h.c.Encode(roots, format)
}

// Document builds the glTF the model describes: one node per object (named as
// the object is, in the object's order), a mesh per object with primitives,
// and a material per distinct (name, colour). Deterministic — the same model
// always yields the same document — which the diff's content signatures rely on.
//
// Every vertex is written straight into the document's one buffer, which is
// sized exactly before anything is written and comes from fhr.Scratch, so a
// model built from a multi-gigabyte file is held once, in pages the kernel can
// put on disk. The layout is the one qmuntal/gltf's modeler writes (a view per
// accessor, in the order position, indices, normal, texture coordinate,
// colour), so documents are byte for byte what they were when it built them.
func (m *Model) Document() (*gltf.Document, error) {
	doc := &gltf.Document{
		Asset:  gltf.Asset{Version: "2.0", Generator: "FHR"},
		Scene:  gltf.Index(0),
		Scenes: []*gltf.Scene{{}},
	}
	b := docBuilder{doc: doc, materials: map[string]int{}}
	if n := bufferSize(m.Roots, 0); n > 0 {
		b.data = fhr.Scratch(n)
	}
	for _, r := range m.Roots {
		i, err := b.node(r)
		if err != nil {
			return nil, err
		}
		doc.Scenes[0].Nodes = append(doc.Scenes[0].Nodes, i)
	}
	if b.off > 0 {
		doc.Buffers = []*gltf.Buffer{{ByteLength: b.off, Data: b.data[:b.off]}}
	}
	return doc, nil
}

type docBuilder struct {
	doc       *gltf.Document
	materials map[string]int
	data      []byte // the buffer, at its final size; off is how much is written
	off       int
}

// bufferSize is the bytes the objects' primitives write, from size on: what
// primitive writes, in the order node walks them.
func bufferSize(objs []*Object, size int) int {
	for _, o := range objs {
		for _, p := range o.Prims {
			n := p.vertexCount()
			if n == 0 || len(p.Indices) == 0 {
				continue
			}
			normals, uvs, colors := p.attributes()
			size = pad4(size) + n*12
			size = pad4(size) + len(p.Indices)*4
			if normals {
				size = pad4(size) + n*12
			}
			if uvs {
				size = pad4(size) + n*8
			}
			if colors {
				size = pad4(size) + n*16
			}
		}
		size = bufferSize(o.Children, size)
	}
	return size
}

func pad4(n int) int { return (n + 3) &^ 3 }

func (b *docBuilder) node(o *Object) (int, error) {
	idx := len(b.doc.Nodes)
	name := o.Name
	if name == "" {
		name = fmt.Sprintf("object%d", idx)
	}
	n := &gltf.Node{Name: name}
	if o.Matrix != nil {
		setTransform(n, *o.Matrix)
	}
	b.doc.Nodes = append(b.doc.Nodes, n)
	if len(o.Prims) > 0 {
		mesh := &gltf.Mesh{Name: name}
		for _, p := range o.Prims {
			gp, err := b.primitive(p)
			if err != nil {
				return 0, fmt.Errorf("object %q: %w", name, err)
			}
			if gp != nil {
				mesh.Primitives = append(mesh.Primitives, gp)
			}
		}
		if len(mesh.Primitives) > 0 {
			b.doc.Meshes = append(b.doc.Meshes, mesh)
			n.Mesh = gltf.Index(len(b.doc.Meshes) - 1)
		}
	}
	for _, c := range o.Children {
		ci, err := b.node(c)
		if err != nil {
			return 0, err
		}
		n.Children = append(n.Children, ci)
	}
	return idx, nil
}

func (b *docBuilder) primitive(p *FlatPrim) (*gltf.Primitive, error) {
	n := p.vertexCount()
	if n == 0 || len(p.Indices) == 0 {
		return nil, nil
	}
	if p.Vertices == nil && ((p.Normals != nil && len(p.Normals) != n) || (p.UVs != nil && len(p.UVs) != n) || (p.Colors != nil && len(p.Colors) != n)) {
		return nil, fmt.Errorf("attribute counts disagree with positions")
	}
	for _, i := range p.Indices {
		if int(i) >= n {
			return nil, fmt.Errorf("index %d out of range (%d vertices)", i, n)
		}
	}
	mode := gltf.PrimitiveTriangles
	switch p.Kind {
	case KindLines:
		mode = gltf.PrimitiveLines
	case KindPoints:
		mode = gltf.PrimitivePoints
	}
	normals, uvs, colors := p.attributes()
	posAcc, pos := b.view(gltf.TargetArrayBuffer, gltf.ComponentFloat, gltf.AccessorVec3, n)
	idxAcc, idx := b.view(gltf.TargetElementArrayBuffer, gltf.ComponentUint, gltf.AccessorScalar, len(p.Indices))
	for k, i := range p.Indices {
		binary.LittleEndian.PutUint32(idx[k*4:], i)
	}
	gp := &gltf.Primitive{
		Mode:       mode,
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: posAcc},
		Indices:    gltf.Index(idxAcc),
	}
	var nrm, uv, col []byte
	if normals {
		gp.Attributes[gltf.NORMAL], nrm = b.view(gltf.TargetArrayBuffer, gltf.ComponentFloat, gltf.AccessorVec3, n)
	}
	if uvs {
		gp.Attributes[gltf.TEXCOORD_0], uv = b.view(gltf.TargetArrayBuffer, gltf.ComponentFloat, gltf.AccessorVec2, n)
	}
	if colors {
		gp.Attributes[gltf.COLOR_0], col = b.view(gltf.TargetArrayBuffer, gltf.ComponentFloat, gltf.AccessorVec4, n)
	}

	w := vertexWriter{pos: pos, nrm: nrm, uv: uv, col: col,
		lo: [3]float64{math.MaxFloat64, math.MaxFloat64, math.MaxFloat64},
		hi: [3]float64{-math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64}}
	if p.Vertices != nil {
		i := 0
		err := p.Vertices.Each(func(v *Vertex) {
			if i < n {
				w.put(i, v)
			}
			i++
		})
		if err != nil {
			return nil, err
		}
		if i != n {
			return nil, fmt.Errorf("the vertex stream gave %d vertices of the %d it stated", i, n)
		}
	} else {
		var v Vertex
		for i, position := range p.Positions {
			v.Position = position
			if normals {
				v.Normal = p.Normals[i]
			}
			if uvs {
				v.UV = p.UVs[i]
			}
			if colors {
				v.Color = p.Colors[i]
			}
			w.put(i, &v)
		}
	}
	lo, hi := w.lo, w.hi
	b.doc.Accessors[posAcc].Min, b.doc.Accessors[posAcc].Max = lo[:], hi[:]
	if p.Material != "" || p.BaseColor != nil {
		gp.Material = gltf.Index(b.material(p))
	}
	return gp, nil
}

// vertexWriter writes vertices into a primitive's views as modeler wrote them
// from float32 copies: positions as they are, normals made unit length first,
// and POSITION's bounds (lo, hi) over the float32 values. A view that is nil
// is an attribute the primitive does not have.
type vertexWriter struct {
	pos, nrm, uv, col []byte
	lo, hi            [3]float64
}

func (w *vertexWriter) put(i int, v *Vertex) {
	le := binary.LittleEndian
	for k := range 3 {
		f := float32(v.Position[k])
		le.PutUint32(w.pos[i*12+k*4:], math.Float32bits(f))
		x := float64(f)
		w.lo[k], w.hi[k] = math.Min(w.lo[k], x), math.Max(w.hi[k], x)
	}
	if w.nrm != nil {
		u := unit3(v.Normal)
		for k := range 3 {
			le.PutUint32(w.nrm[i*12+k*4:], math.Float32bits(float32(u[k])))
		}
	}
	if w.uv != nil {
		for k := range 2 {
			le.PutUint32(w.uv[i*8+k*4:], math.Float32bits(float32(v.UV[k])))
		}
	}
	if w.col != nil {
		for k := range 4 {
			le.PutUint32(w.col[i*16+k*4:], math.Float32bits(float32(v.Color[k])))
		}
	}
}

// view appends a buffer view of count elements and its accessor, as
// modeler.WriteAccessor does, and returns the accessor's index and the view's
// bytes to fill.
func (b *docBuilder) view(target gltf.Target, c gltf.ComponentType, a gltf.AccessorType, count int) (int, []byte) {
	start := pad4(b.off)
	size := count * gltf.SizeOfElement(c, a)
	if start+size > len(b.data) { // never, when bufferSize is right; safe if not
		b.data = append(b.data[:b.off], make([]byte, start+size-b.off)...)
	}
	clear(b.data[b.off:start])
	b.off = start + size
	b.doc.BufferViews = append(b.doc.BufferViews, &gltf.BufferView{ByteLength: size, ByteOffset: start, Target: target})
	b.doc.Accessors = append(b.doc.Accessors, &gltf.Accessor{
		BufferView:    gltf.Index(len(b.doc.BufferViews) - 1),
		ComponentType: c,
		Type:          a,
		Count:         count,
	})
	return len(b.doc.Accessors) - 1, b.data[start:b.off]
}

// material returns the index of the material for p, adding it on first use.
// Materials are keyed by name and colour, so two surfaces that differ only in
// colour are two materials.
func (b *docBuilder) material(p *FlatPrim) int {
	key := fmt.Sprintf("%s|%v", p.Material, p.BaseColor)
	if i, ok := b.materials[key]; ok {
		return i
	}
	m := &gltf.Material{Name: p.Material}
	if p.BaseColor != nil {
		m.PBRMetallicRoughness = &gltf.PBRMetallicRoughness{BaseColorFactor: p.BaseColor}
		if p.BaseColor[3] < 1 {
			m.AlphaMode = gltf.AlphaBlend
		}
	}
	b.doc.Materials = append(b.doc.Materials, m)
	b.materials[key] = len(b.doc.Materials) - 1
	return b.materials[key]
}

// DressForPreview gives a document the surface a viewer should draw: a
// neutral, non-metallic, double-sided material everywhere (glTF's defaults are
// fully metallic, which renders near-black without an environment map, and mesh
// winding is too often inconsistent to cull back faces). Materials that state
// a base colour keep it; every other is restyled, and material-less primitives
// share one unnamed material, so every node and mesh name — what the diff's
// paths address — is unchanged.
func DressForPreview(doc *gltf.Document) {
	neutral := func(m *gltf.Material) {
		m.DoubleSided = true
		color := &[4]float64{0.8, 0.8, 0.8, 1}
		if m.PBRMetallicRoughness != nil && m.PBRMetallicRoughness.BaseColorFactor != nil {
			color = m.PBRMetallicRoughness.BaseColorFactor
		}
		m.PBRMetallicRoughness = &gltf.PBRMetallicRoughness{
			BaseColorFactor: color,
			MetallicFactor:  gltf.Float(0),
			RoughnessFactor: gltf.Float(0.9),
		}
	}
	for _, m := range doc.Materials {
		neutral(m)
	}
	fallback := -1
	for _, mesh := range doc.Meshes {
		for _, p := range mesh.Primitives {
			if p.Material != nil {
				continue
			}
			if fallback < 0 {
				m := &gltf.Material{}
				neutral(m)
				doc.Materials = append(doc.Materials, m)
				fallback = len(doc.Materials) - 1
			}
			p.Material = gltf.Index(fallback)
		}
	}
}
