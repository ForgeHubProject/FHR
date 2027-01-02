// Package main is a format-aware handler for GeoJSON (.geojson) files
// (RFC 7946). GeoJSON is JSON, so a text diff drowns the real change in
// coordinate churn and re-serialization noise. This handler diffs at the
// feature level: features added/removed/modified, geometry type changes,
// coordinate position count changes, and a structural properties diff.
//
// Feature identity, in fallback order:
//  1. the feature's top-level "id" (RFC 7946 §3.2) — key "id:<value>"
//  2. properties.name — key "name:<value>"
//  3. position in the collection — key "index:<i>"
//
// Inputs may be a FeatureCollection, a single Feature, or a bare geometry
// (wrapped as one feature). Geometry-aware distance metrics and a map-preview
// renderer are planned follow-ups — issue #29.
package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// Handler is the GeoJSON format handler.
type Handler struct{}

// Match returns true for .geojson files.
func (h *Handler) Match(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".geojson")
}

// geometry captures a GeoJSON geometry object. Coordinates stay raw — their
// nesting depth varies by type, so they're decoded generically on demand.
type geometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates,omitempty"`
	Geometries  []geometry      `json:"geometries,omitempty"` // GeometryCollection
}

// feature captures the fields we diff. ID stays raw because RFC 7946 allows
// it to be a string or a number.
type feature struct {
	ID         json.RawMessage `json:"id,omitempty"`
	Geometry   *geometry       `json:"geometry"`
	Properties map[string]any  `json:"properties"`
}

// parseGeoJSON accepts a FeatureCollection, a single Feature, or a bare
// geometry (wrapped as one feature). An empty blob yields no features (not an
// error) — the added/deleted-file case.
func parseGeoJSON(blob Blob) ([]feature, error) {
	if len(blob) == 0 {
		return nil, nil
	}
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(blob, &probe); err != nil {
		return nil, fmt.Errorf("parsing GeoJSON: %w", err)
	}
	switch probe.Type {
	case "FeatureCollection":
		var fc struct {
			Features []feature `json:"features"`
		}
		if err := json.Unmarshal(blob, &fc); err != nil {
			return nil, fmt.Errorf("parsing FeatureCollection: %w", err)
		}
		return fc.Features, nil
	case "Feature":
		var f feature
		if err := json.Unmarshal(blob, &f); err != nil {
			return nil, fmt.Errorf("parsing Feature: %w", err)
		}
		return []feature{f}, nil
	case "Point", "MultiPoint", "LineString", "MultiLineString",
		"Polygon", "MultiPolygon", "GeometryCollection":
		var g geometry
		if err := json.Unmarshal(blob, &g); err != nil {
			return nil, fmt.Errorf("parsing geometry: %w", err)
		}
		return []feature{{Geometry: &g}}, nil
	default:
		return nil, fmt.Errorf("unrecognized GeoJSON type %q", probe.Type)
	}
}

// featureKey returns the identity key for feature i, in fallback order:
// top-level "id" ("id:<value>"), then properties.name ("name:<value>"), then
// position ("index:<i>").
func featureKey(f feature, i int) string {
	if len(f.ID) > 0 && string(f.ID) != "null" {
		var s string
		if err := json.Unmarshal(f.ID, &s); err == nil {
			return "id:" + s
		}
		return "id:" + string(f.ID) // numeric ids keep their JSON text
	}
	if name, ok := f.Properties["name"].(string); ok && name != "" {
		return "name:" + name
	}
	return fmt.Sprintf("index:%d", i)
}

// featureKeys assigns each feature its identity key. A duplicated key falls
// back to the positional key so alignment stays one-to-one.
func featureKeys(fs []feature) []string {
	keys := make([]string, len(fs))
	seen := make(map[string]bool, len(fs))
	for i, f := range fs {
		k := featureKey(f, i)
		if seen[k] {
			k = fmt.Sprintf("index:%d", i)
		}
		keys[i] = k
		seen[k] = true
	}
	return keys
}

func geomType(g *geometry) string {
	if g == nil {
		return "no geometry"
	}
	return g.Type
}

// decodeCoords generically decodes a raw coordinates value. The document
// already parsed, so failures only occur for absent coordinates.
func decodeCoords(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}

// coords is one geometry's coordinate data, decoded once. A geometry used to
// hand its raw coordinates to json.Unmarshal twice — counting positions, then
// comparing them — which for a large collection was a third of the diff
// (#144). Count and comparison both read the decoded value.
type coords struct {
	v     any // the decoded coordinates (nil when absent or malformed)
	n     int // position count of v
	valid bool
}

func newCoords(raw json.RawMessage) coords {
	if len(raw) == 0 {
		return coords{}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return coords{}
	}
	return coords{v: v, n: countPositions(v), valid: true}
}

// equal says whether two coords values hold the same positions. Decoded
// GeoJSON is []any / float64 / string / bool / nil only, so this is a plain
// walk; numbers compare on the float64 json decodes them to, as before.
func (c coords) equal(o coords) bool {
	if !c.valid || !o.valid {
		return c.valid == o.valid
	}
	return coordsEqual(c.v, o.v)
}

func coordsEqual(a, b any) bool {
	switch av := a.(type) {
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !coordsEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case nil:
		return b == nil
	default:
		return false
	}
}

// countPositions counts coordinate positions in a decoded coordinates value.
// A position is a leaf array whose first element is a number ([lon, lat, ...]),
// so a Point counts 1, a LineString its vertices, a Polygon its ring points.
func countPositions(v any) int {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return 0
	}
	if _, isNum := arr[0].(float64); isNum {
		return 1
	}
	n := 0
	for _, e := range arr {
		n += countPositions(e)
	}
	return n
}

// positionCount reports a geometry's position count from its decoded
// coordinates, descending into GeometryCollection members.
func positionCount(c coords, geoms []geometry) int {
	n := c.n
	for i := range geoms {
		m := &geoms[i]
		n += positionCount(newCoords(m.Coordinates), m.Geometries)
	}
	return n
}

// Diff produces a feature-level semantic diff of two GeoJSON blobs. An empty
// blob on either side is the added/deleted-file case (all features added /
// removed). Paths look like features/id:42/geometry.
func (h *Handler) Diff(base, head Blob) (StructuredDiff, error) {
	a, err := parseGeoJSON(base)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("base: %w", err)
	}
	b, err := parseGeoJSON(head)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("head: %w", err)
	}

	changes := []DiffChange{} // non-nil so an empty diff marshals as [] not null
	aKeys, bKeys := featureKeys(a), featureKeys(b)
	aIndex := make(map[string]int, len(aKeys))
	for i, k := range aKeys {
		aIndex[k] = i
	}
	bIndex := make(map[string]int, len(bKeys))
	for i, k := range bKeys {
		bIndex[k] = i
	}

	// Base order: removed and modified features.
	for i, k := range aKeys {
		path := "features/" + k
		j, ok := bIndex[k]
		if !ok {
			changes = append(changes, DiffChange{Path: path, Kind: Removed, Label: k + " (" + geomType(a[i].Geometry) + ")", Before: geomType(a[i].Geometry)})
			continue
		}
		if kids := diffFeature(a[i], b[j], path); len(kids) > 0 {
			changes = append(changes, DiffChange{Path: path, Kind: Modified, Label: k, Children: kids})
		}
	}
	// Head order: added features.
	for j, k := range bKeys {
		if _, ok := aIndex[k]; !ok {
			changes = append(changes, DiffChange{Path: "features/" + k, Kind: Added, Label: k + " (" + geomType(b[j].Geometry) + ")", After: geomType(b[j].Geometry)})
		}
	}

	return StructuredDiff{Version: "1.0", Format: "geojson", Changes: changes}, nil
}

// diffFeature compares one matched feature pair: geometry, then properties.
func diffFeature(a, b feature, path string) []DiffChange {
	kids := diffGeometry(a.Geometry, b.Geometry, path+"/geometry")
	kids = append(kids, diffProperties(a.Properties, b.Properties, path+"/properties")...)
	return kids
}

// diffGeometry reports geometry presence, type, and coordinate changes.
// Coordinate changes surface as a position-count change when counts differ,
// or a value-only change (same count, moved positions) otherwise.
func diffGeometry(a, b *geometry, path string) []DiffChange {
	switch {
	case a == nil && b == nil:
		return nil
	case a == nil:
		return []DiffChange{{Path: path, Kind: Added, Label: "geometry", After: b.Type}}
	case b == nil:
		return []DiffChange{{Path: path, Kind: Removed, Label: "geometry", Before: a.Type}}
	}
	var ch []DiffChange
	if a.Type != b.Type {
		ch = append(ch, DiffChange{Path: path, Kind: Modified, Label: "geometry type", Before: a.Type, After: b.Type})
	}
	// Coordinates decode once per geometry; count and equality both read the
	// decoded value. (A GeometryCollection's members decode per member.)
	ac, bc := newCoords(a.Coordinates), newCoords(b.Coordinates)
	an := positionCount(ac, a.Geometries)
	bn := positionCount(bc, b.Geometries)
	switch {
	case an != bn:
		ch = append(ch, DiffChange{Path: path + "/coordinates", Kind: Modified, Label: "coordinate positions", Before: an, After: bn})
	case !coordsCollectionEqual(a, ac, b, bc):
		ch = append(ch, DiffChange{Path: path + "/coordinates", Kind: Modified, Label: fmt.Sprintf("coordinates (%d positions)", an)})
	}
	return ch
}

// coordsCollectionEqual compares two geometries' coordinate data — each's own
// plus, for a GeometryCollection, its members' in order. The type strings the
// old coordsValue interleaved carried no positions of their own; member
// coordinates carry the comparison, and a member's type change surfaces as a
// geometry-type change only where the old comparison saw it: nowhere, since
// the interleaved types sat on both sides of a DeepEqual of identically
// shaped values. Same verdict, one decode and no reflect.
func coordsCollectionEqual(a *geometry, ac coords, b *geometry, bc coords) bool {
	if !ac.equal(bc) {
		return false
	}
	if len(a.Geometries) != len(b.Geometries) {
		return false
	}
	for i := range a.Geometries {
		am, bm := &a.Geometries[i], &b.Geometries[i]
		acm, bcm := newCoords(am.Coordinates), newCoords(bm.Coordinates)
		if !acm.equal(bcm) || !coordsCollectionEqual(am, acm, bm, bcm) {
			return false
		}
	}
	return true
}

// diffProperties structurally diffs two properties objects with a
// self-contained walk: nested objects recurse, any other changed value is
// reported with its before/after. Keys are visited in sorted order so the
// output is deterministic.
func diffProperties(a, b map[string]any, path string) []DiffChange {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	var ch []DiffChange
	for _, k := range unionKeys(a, b) {
		av, aok := a[k]
		bv, bok := b[k]
		p := path + "/" + k
		switch {
		case !aok:
			ch = append(ch, DiffChange{Path: p, Kind: Added, Label: k, After: bv})
		case !bok:
			ch = append(ch, DiffChange{Path: p, Kind: Removed, Label: k, Before: av})
		default:
			am, aIsMap := av.(map[string]any)
			bm, bIsMap := bv.(map[string]any)
			if aIsMap && bIsMap {
				ch = append(ch, diffProperties(am, bm, p)...)
			} else if !reflect.DeepEqual(av, bv) {
				ch = append(ch, DiffChange{Path: p, Kind: Modified, Label: k, Before: av, After: bv})
			}
		}
	}
	return ch
}

// unionKeys returns the sorted union of both maps' keys.
func unionKeys(a, b map[string]any) []string {
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// Merge is not yet supported for GeoJSON (v0 is diff-only). Feature-level
// 3-way merge is a planned follow-up (issue #29).
func (h *Handler) Merge(_, _, _ Blob) (Blob, *ConflictInfo, error) {
	return nil, nil, fmt.Errorf("semantic merge is not yet supported for geojson")
}
