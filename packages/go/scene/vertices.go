package scene

// VertexStream is a primitive's vertices, for a decoder whose files are too
// big to hold as float64 slices: a PLY scan of a hundred million points is a
// 3 GB file and would be 9 GB that way. Model.Document reads the stream once
// per primitive, writing each vertex straight into the glTF buffer.
//
// A decoder that sets FlatPrim.Vertices leaves Positions, Normals, UVs and
// Colors nil. The values a stream gives are what those slices would have held,
// so the document is the same either way.
type VertexStream interface {
	// Len is how many vertices Each visits.
	Len() int
	// Attributes says which of Normal, UV and Color the vertices carry.
	Attributes() (normals, uvs, colors bool)
	// Each calls f with every vertex, in order. v is reused from one call to
	// the next. It may be called more than once.
	Each(f func(v *Vertex)) error
}

// Vertex is one vertex of a VertexStream. Normal, UV and Color mean what
// FlatPrim's slices of them do, and are ignored when Attributes says the
// stream has none.
type Vertex struct {
	Position, Normal [3]float64
	UV               [2]float64
	Color            [4]float64
}

// vertexCount is how many vertices p has, from whichever of its stream and
// slices holds them.
func (p *FlatPrim) vertexCount() int {
	if p.Vertices != nil {
		return p.Vertices.Len()
	}
	return len(p.Positions)
}

// attributes says which per-vertex attributes p carries besides position.
func (p *FlatPrim) attributes() (normals, uvs, colors bool) {
	if p.Vertices != nil {
		return p.Vertices.Attributes()
	}
	return p.Normals != nil, p.UVs != nil, p.Colors != nil
}
