package scene

// The document builder as it was before it wrote straight into one buffer
// (modeler.Write* over float32 copies). Kept, renamed, as the reference the
// new builder must match byte for byte (TestDocumentMatchesTheModelerBuilder).

import (
	"fmt"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"
)

// Document builds the glTF the model describes: one node per object (named as
// the object is, in the object's order), a mesh per object with primitives,
// and a material per distinct (name, colour). Deterministic — the same model
// always yields the same document — which the diff's content signatures rely on.
func modelerDocument(m *Model) (*gltf.Document, error) {
	doc := &gltf.Document{
		Asset:  gltf.Asset{Version: "2.0", Generator: "FHR"},
		Scene:  gltf.Index(0),
		Scenes: []*gltf.Scene{{}},
	}
	b := modelerBuilder{docBuilder{doc: doc, materials: map[string]int{}}}
	for _, r := range m.Roots {
		i, err := b.node(r)
		if err != nil {
			return nil, err
		}
		doc.Scenes[0].Nodes = append(doc.Scenes[0].Nodes, i)
	}
	return doc, nil
}

type modelerBuilder struct{ docBuilder }

func (b *modelerBuilder) node(o *Object) (int, error) {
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

func (b *modelerBuilder) primitive(p *FlatPrim) (*gltf.Primitive, error) {
	n := len(p.Positions)
	if n == 0 || len(p.Indices) == 0 {
		return nil, nil
	}
	if (p.Normals != nil && len(p.Normals) != n) || (p.UVs != nil && len(p.UVs) != n) || (p.Colors != nil && len(p.Colors) != n) {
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
	pos := make([][3]float32, n)
	for i, v := range p.Positions {
		pos[i] = [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}
	}
	gp := &gltf.Primitive{
		Mode:       mode,
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: modeler.WritePosition(b.doc, pos)},
		Indices:    gltf.Index(modeler.WriteIndices(b.doc, p.Indices)),
	}
	if p.Normals != nil {
		ns := make([][3]float32, n)
		for i, v := range p.Normals {
			u := unit3(v)
			ns[i] = [3]float32{float32(u[0]), float32(u[1]), float32(u[2])}
		}
		gp.Attributes[gltf.NORMAL] = modeler.WriteNormal(b.doc, ns)
	}
	if p.UVs != nil {
		uv := make([][2]float32, n)
		for i, v := range p.UVs {
			uv[i] = [2]float32{float32(v[0]), float32(v[1])}
		}
		gp.Attributes[gltf.TEXCOORD_0] = modeler.WriteTextureCoord(b.doc, uv)
	}
	if p.Colors != nil {
		cs := make([][4]float32, n)
		for i, v := range p.Colors {
			cs[i] = [4]float32{float32(v[0]), float32(v[1]), float32(v[2]), float32(v[3])}
		}
		gp.Attributes[gltf.COLOR_0] = modeler.WriteColor(b.doc, cs)
	}
	if p.Material != "" || p.BaseColor != nil {
		gp.Material = gltf.Index(b.material(p))
	}
	return gp, nil
}
