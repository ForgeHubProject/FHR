package main

// The decoder as it was before it streamed vertices (every vertex appended to
// float64 slices). Kept, renamed, as the reference the streaming decoder must
// match byte for byte (TestDecodeMatchesTheSliceDecoder).

import (
	"fmt"
	"strings"

	"github.com/forgehubproject/fhr/packages/go/scene"
)

func decodeSlices(blob []byte) (*scene.Model, error) {
	h, body, err := parseHeader(blob)
	if err != nil {
		return nil, err
	}
	r := newReader(h, body)
	var (
		pos               [][3]float64
		nrm               [][3]float64
		uvs               [][2]float64
		cols              [][4]float64
		hasN, hasUV, hasC bool
		faces             [][]uint32
		edges             [][2]uint32
	)
	for _, e := range h.elements {
		if e.count > r.remaining() {
			return nil, fmt.Errorf("element %q claims %d entries but the body is too short", e.name, e.count)
		}
		switch e.name {
		case "vertex":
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
			hasN = has("nx", "ny", "nz")
			uName, vName := "", ""
			for _, pair := range [][2]string{{"s", "t"}, {"u", "v"}, {"texture_u", "texture_v"}, {"texture_s", "texture_t"}} {
				if has(pair[0], pair[1]) {
					uName, vName, hasUV = pair[0], pair[1], true
					break
				}
			}
			hasC = has("red", "green", "blue")
			hasA := has("alpha")
			colorScale := 1.0 / 255 // uchar colours; float colours are already 0..1
			if hasC && strings.HasPrefix(e.props[col["red"]].typ, "float") {
				colorScale = 1
			}
			vals := make([]float64, len(e.props))
			for i := 0; i < e.count; i++ {
				for j, p := range e.props {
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
					return nil, r.err
				}
				pos = append(pos, [3]float64{vals[col["x"]], vals[col["y"]], vals[col["z"]]})
				if hasN {
					nrm = append(nrm, [3]float64{vals[col["nx"]], vals[col["ny"]], vals[col["nz"]]})
				}
				if hasUV {
					uvs = append(uvs, [2]float64{vals[col[uName]], 1 - vals[col[vName]]})
				}
				if hasC {
					c := [4]float64{vals[col["red"]] * colorScale, vals[col["green"]] * colorScale, vals[col["blue"]] * colorScale, 1}
					if hasA {
						c[3] = vals[col["alpha"]] * colorScale
					}
					cols = append(cols, c)
				}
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
					var f []uint32
					for k := 0; k < n; k++ {
						f = append(f, uint32(r.next(p.typ)))
					}
					if j == listIdx {
						faces = append(faces, f)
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
	if len(pos) == 0 {
		return &scene.Model{}, nil
	}

	base := scene.FlatPrim{MaterialIndex: -1, Positions: pos}
	if hasN {
		base.Normals = nrm
	}
	if hasUV {
		base.UVs = uvs
	}
	if hasC {
		base.Colors = cols
	}
	obj := &scene.Object{Name: "mesh"}
	add := func(kind scene.PrimKind, idx []uint32) {
		p := base
		p.Kind, p.Indices = kind, idx
		obj.Prims = append(obj.Prims, &p)
	}
	var tri, line, point []uint32
	for fi, f := range faces {
		for _, i := range f {
			if int(i) >= len(pos) {
				return nil, fmt.Errorf("face %d refers to vertex %d of %d", fi, i, len(pos))
			}
		}
		for k := 1; k+1 < len(f); k++ { // fan-triangulate polygons
			tri = append(tri, f[0], f[k], f[k+1])
		}
	}
	for _, e := range edges {
		if int(e[0]) >= len(pos) || int(e[1]) >= len(pos) {
			return nil, fmt.Errorf("edge refers to a vertex out of range")
		}
		line = append(line, e[0], e[1])
	}
	if len(faces) == 0 && len(edges) == 0 { // a point cloud
		for i := range pos {
			point = append(point, uint32(i))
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
	return &scene.Model{Roots: []*scene.Object{obj}}, nil
}
