package scene

// The two compressions a browser-ready glTF ships with (FHR#136), read where
// this package reads geometry and images. The glTF library keeps extensions it
// has no type for as raw JSON, and both of these carry an index into the
// document, so code that only follows the core properties went past them:
//
//	KHR_texture_basisu          a texture's image is the extension's `source`,
//	(and every image-format     usually with no core `source` beside it. Read
//	extension since)            only the core one, a repainted KTX2 texture
//	                            diffed as no change at all.
//	KHR_draco_mesh_compression  a primitive's geometry is one compressed buffer
//	                            view; its accessors have no bytes of their own.
//	                            Read only the accessors, every Draco mesh diffed
//	                            as "geometry edited", changed or not.
//
// Draco geometry is compared as the compressed bytes: the same bytes are the
// same mesh. Different bytes say the geometry changed but not which stream,
// since that needs the decoder; the change says so rather than guessing.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/qmuntal/gltf"
)

const dracoExtension = "KHR_draco_mesh_compression"

// extensionObject reads one extension as a JSON object, whatever form the
// library left it in (raw JSON for the ones it has no type for).
func extensionObject(exts gltf.Extensions, name string) (map[string]json.RawMessage, bool) {
	v, ok := exts[name]
	if !ok {
		return nil, false
	}
	raw, ok := v.(json.RawMessage)
	if !ok {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		raw = b
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// withExtensionField is exts with one field of one extension set to value: a
// new map, so the document exts came from is never written to.
func withExtensionField(exts gltf.Extensions, name, field string, value any) gltf.Extensions {
	obj, ok := extensionObject(exts, name)
	if !ok {
		return exts
	}
	b, err := json.Marshal(value)
	if err != nil {
		return exts
	}
	obj[field] = b
	raw, err := json.Marshal(obj)
	if err != nil {
		return exts
	}
	out := make(gltf.Extensions, len(exts))
	for k, v := range exts {
		out[k] = v
	}
	out[name] = json.RawMessage(raw)
	return out
}

// ── image-format texture extensions ───────────────────────────────────────────

// extensionSource is an image a texture extension names.
type extensionSource struct {
	extension string
	source    int
}

// textureExtensionSources lists the images a texture's extensions name, in
// extension-name order: KHR_texture_basisu's KTX2, EXT_texture_webp's WebP,
// EXT_texture_avif, MSFT_texture_dds. Every image-format extension so far
// names its image as `source`, so any extension with an integer `source` is
// read as one; that covers the next one too.
func textureExtensionSources(t *gltf.Texture) []extensionSource {
	var out []extensionSource
	for name := range t.Extensions {
		obj, ok := extensionObject(t.Extensions, name)
		if !ok {
			continue
		}
		var src int
		if raw, ok := obj["source"]; ok && json.Unmarshal(raw, &src) == nil {
			out = append(out, extensionSource{name, src})
		}
	}
	slices.SortFunc(out, func(a, b extensionSource) int { return strings.Compare(a.extension, b.extension) })
	return out
}

// textureImagesLabel describes every image a texture can sample: its own
// source, then each extension's, named by the extension. A texture with only
// an extension's image (a KTX2 web build has no PNG beside it) is described by
// that alone; one with neither is image=<none>, as before.
func textureImagesLabel(doc *gltf.Document, t *gltf.Texture) string {
	sources := textureExtensionSources(t)
	var parts []string
	if t.Source != nil || len(sources) == 0 {
		parts = append(parts, imageRefLabel(doc, t.Source))
	}
	for _, s := range sources {
		parts = append(parts, imageRefLabel(doc, &s.source)+" via="+s.extension)
	}
	return strings.Join(parts, " ")
}

// ── Draco geometry ────────────────────────────────────────────────────────────

// dracoPrimitive is a primitive's KHR_draco_mesh_compression object.
type dracoPrimitive struct {
	BufferView int            `json:"bufferView"`
	Attributes map[string]int `json:"attributes"`
}

// primitiveDraco reads a primitive's Draco extension. ok is false for a
// primitive without one; one present but unreadable as JSON is still Draco
// (its accessors have no bytes either way), with a dangling buffer view.
func primitiveDraco(p *gltf.Primitive) (dracoPrimitive, bool) {
	if _, ok := p.Extensions[dracoExtension]; !ok {
		return dracoPrimitive{}, false
	}
	d := dracoPrimitive{BufferView: -1}
	obj, ok := extensionObject(p.Extensions, dracoExtension)
	if !ok {
		return d, true
	}
	if raw, ok := obj["bufferView"]; ok {
		_ = json.Unmarshal(raw, &d.BufferView)
	}
	if raw, ok := obj["attributes"]; ok {
		_ = json.Unmarshal(raw, &d.Attributes)
	}
	return d, true
}

// geometryEncodingLabel describes how a primitive stores its geometry, for a
// pair where at least one side is Draco-compressed:
//
//	Draco 211 B (POSITION NORMAL TEXCOORD_0 indices) hash=…
//	uncompressed (POSITION NORMAL TEXCOORD_0 indices)
//
// (the streams in the order the rest of the geometry compare lists them).
//
// The hash covers what decoding depends on: the compressed bytes, which Draco
// attribute each semantic is, and the accessor types the decoder writes into.
// ok is false when the compressed bytes can't be read; the label then says so.
func geometryEncodingLabel(doc *gltf.Document, p *gltf.Primitive) (string, bool) {
	streams := primitiveStreams(p, p)
	list := "(" + strings.Join(streams, " ") + ")"

	d, isDraco := primitiveDraco(p)
	if !isDraco {
		return "uncompressed " + list, true
	}
	data, ok := bufferViewBytes(doc, d.BufferView)
	if !ok {
		return "Draco " + list + " hash=<unreadable>", false
	}
	var key strings.Builder
	for _, name := range streams {
		idx, _ := primitiveStreamIndex(p, name)
		fmt.Fprintf(&key, "%s=%d:%s;", name, dracoAttributeID(d, name), accessorShape(doc, idx))
	}
	key.Write(data)
	return fmt.Sprintf("Draco %d B %s hash=%s", len(data), list, contentHash([]byte(key.String()))), true
}

// dracoAttributeID is the Draco attribute a semantic decodes from, -1 for the
// index buffer (Draco's own) and for a semantic the extension doesn't map.
func dracoAttributeID(d dracoPrimitive, stream string) int {
	if id, ok := d.Attributes[stream]; ok && stream != indicesStream {
		return id
	}
	return -1
}

// accessorShape is what a decoded stream is written as: count, type, component
// type, normalization. No bytes, so it reads alike for a Draco accessor.
func accessorShape(doc *gltf.Document, idx int) string {
	if idx < 0 || idx >= len(doc.Accessors) {
		return fmt.Sprintf("<dangling accessor %d>", idx)
	}
	a := doc.Accessors[idx]
	return fmt.Sprintf("%d/%v/%v/%v", a.Count, a.Type, a.ComponentType, a.Normalized)
}

// diffCompressedGeometry is diffPrimitiveGeometry for a pair where either side
// is Draco-compressed: one geometry row when the encoded geometry differs, or
// can't be read, and none when it's the same bytes.
func diffCompressedGeometry(ap, bp *gltf.Primitive, a, b meshSide, geometryPath string) *DiffChange {
	before, aOK := geometryEncodingLabel(a.doc, ap)
	after, bOK := geometryEncodingLabel(b.doc, bp)
	if aOK && bOK && before == after {
		return nil
	}
	return &DiffChange{Path: geometryPath, Label: "geometry", Kind: Modified, Before: before, After: after}
}

// isDraco reports whether a primitive's geometry is Draco-compressed.
func isDraco(p *gltf.Primitive) bool {
	_, ok := primitiveDraco(p)
	return ok
}
