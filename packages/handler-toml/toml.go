// Package main is a format-aware handler for .toml files. It produces a
// semantic diff at table / key / value granularity rather than a line patch,
// mirroring the .json handler design: tables nest as maps, arrays of tables
// as arrays of maps, and the diff is a structural walk with dotted paths
// (servers.alpha.port), so a single changed key reads as exactly that.
//
// v0 is diff-only and compares arrays positionally. Comment/format
// preservation and a key-level 3-way merge are the planned follow-ups — see
// issue #27.
package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// maxDepth caps recursion into nested tables/arrays; below it, subtrees
	// are compared wholesale by re-marshaled equality.
	maxDepth = 64
	// maxChanges caps the total number of emitted changes so a pathological
	// document can't produce an unbounded diff.
	maxChanges = 2000
	// maxValueLen is the rune budget for a rendered before/after value.
	maxValueLen = 120
)

// Handler is the TOML format handler.
type Handler struct{}

// Match returns true for .toml files.
func (h *Handler) Match(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".toml")
}

// parseTOML decodes a blob into a generic document map. An empty blob yields
// an empty map (not an error) — the added/deleted file case.
func parseTOML(blob Blob) (map[string]any, error) {
	doc := map[string]any{}
	if len(blob) == 0 {
		return doc, nil
	}
	if err := toml.Unmarshal(blob, &doc); err != nil {
		return nil, fmt.Errorf("parsing TOML: %w", err)
	}
	return doc, nil
}

// Diff produces a table/key/value structural diff of two TOML blobs. An empty
// blob on either side is the added/deleted-file case (everything added /
// removed).
func (h *Handler) Diff(base, head Blob) (StructuredDiff, error) {
	baseDoc, err := parseTOML(base)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("base: %w", err)
	}
	headDoc, err := parseTOML(head)
	if err != nil {
		return StructuredDiff{}, fmt.Errorf("head: %w", err)
	}

	// Non-nil so an empty diff marshals as [] (never null).
	d := &differ{changes: []DiffChange{}}
	d.diffTables("", baseDoc, headDoc, 0)

	return StructuredDiff{Version: "1.0", Format: "toml", Changes: d.changes}, nil
}

// differ accumulates changes from the structural walk, enforcing maxChanges.
type differ struct {
	changes []DiffChange
	full    bool
}

func (d *differ) emit(c DiffChange) {
	if len(d.changes) >= maxChanges {
		d.full = true
		return
	}
	d.changes = append(d.changes, c)
}

// diffTables walks two tables (maps), recursing into nested tables and
// arrays. Keys are visited in sorted order so output is deterministic.
func (d *differ) diffTables(path string, a, b map[string]any, depth int) {
	if d.full {
		return
	}
	for _, k := range sortedKeys(a, b) {
		av, aok := a[k]
		bv, bok := b[k]
		p := joinPath(path, k)
		switch {
		case !aok && bok:
			d.emit(DiffChange{Path: p, Kind: Added, Label: k, After: compactValue(bv)})
		case aok && !bok:
			d.emit(DiffChange{Path: p, Kind: Removed, Label: k, Before: compactValue(av)})
		default:
			d.diffValues(p, k, av, bv, depth+1)
		}
	}
}

// diffValues compares two values at the same path: tables recurse, arrays
// compare positionally, and leaves compare by re-marshaled equality. At
// maxDepth, whole subtrees fall back to leaf comparison.
func (d *differ) diffValues(path, label string, a, b any, depth int) {
	if d.full {
		return
	}
	if depth >= maxDepth {
		d.diffLeaves(path, label, a, b)
		return
	}
	am, aIsTable := asTable(a)
	bm, bIsTable := asTable(b)
	if aIsTable && bIsTable {
		d.diffTables(path, am, bm, depth)
		return
	}
	as, aIsArray := asArray(a)
	bs, bIsArray := asArray(b)
	if aIsArray && bIsArray {
		d.diffArrays(path, as, bs, depth)
		return
	}
	d.diffLeaves(path, label, a, b)
}

// diffArrays compares arrays positionally: index i vs index i, extra tail
// entries are added/removed. Covers both plain arrays and arrays of tables.
func (d *differ) diffArrays(path string, a, b []any, depth int) {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		// Indexes join with plain concatenation: fmt.Sprintf spent more here
		// than the compare around it on wide arrays of tables (#144).
		p := joinIndex(path, i)
		label := "[" + strconv.Itoa(i) + "]"
		switch {
		case i >= len(a):
			d.emit(DiffChange{Path: p, Kind: Added, Label: label, After: compactValue(b[i])})
		case i >= len(b):
			d.emit(DiffChange{Path: p, Kind: Removed, Label: label, Before: compactValue(a[i])})
		default:
			d.diffValues(p, label, a[i], b[i], depth+1)
		}
	}
}

// diffLeaves compares two leaf values and emits a modified change when they
// differ. Equality is decided without rendering either value when the decoded
// types differ (different types are never equal) and otherwise by valueEqual,
// which for the scalar types BurntSushi decodes is a direct compare — the
// json.Marshal round this used to do for every leaf was most of a large
// document diff's time (#144).
func (d *differ) diffLeaves(path, label string, a, b any) {
	if !valueEqual(a, b) {
		d.emit(DiffChange{Path: path, Kind: Modified, Label: label, Before: compactValue(a), After: compactValue(b)})
	}
}

// asTable normalizes a decoded value to a table (map). BurntSushi decodes
// tables and inline tables as map[string]any.
func asTable(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

// asArray normalizes a decoded value to []any. BurntSushi decodes plain
// arrays as []any but arrays of tables as []map[string]any.
func asArray(v any) ([]any, bool) {
	switch s := v.(type) {
	case []any:
		return s, true
	case []map[string]any:
		out := make([]any, len(s))
		for i, e := range s {
			out[i] = e
		}
		return out, true
	default:
		return nil, false
	}
}

func sortedKeys(a, b map[string]any) []string {
	// The maps a diff walks hold distinct keys — Go maps cannot repeat one —
	// so the union is their concatenation when b adds nothing new, checked
	// against a itself instead of a second map keyed like the first (#144).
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

func joinPath(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

// joinIndex extends a path with an array index: "servers" + 2 → "servers.2".
func joinIndex(base string, i int) string {
	if base == "" {
		return strconv.Itoa(i)
	}
	return base + "." + strconv.Itoa(i)
}

// marshalValue renders a value canonically for equality checks. JSON is
// deterministic here (map keys sort), and every TOML value type marshals.
func marshalValue(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// valueEqual compares two decoded TOML values. Scalars — what a leaf almost
// always is — compare directly, with no rendering; composites walk their
// elements. Cross-kind pairs (int64 vs float64, a table vs a string) keep the
// re-marshaled verdict they always had, so no document diffs differently for
// the faster comparison. BurntSushi decodes only the types handled here:
// bool, the signed integers, float64, string, time (RFC 3339 shapes), and
// composites of those.
func valueEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch av := a.(type) {
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case int64:
		switch bv := b.(type) {
		case int64:
			return av == bv
		case float64:
			return marshalValue(av) == marshalValue(bv) // int 1 and float 1.0 both render "1", as before
		default:
			return false
		}
	case float64:
		switch bv := b.(type) {
		case float64:
			return av == bv
		case int64:
			return marshalValue(av) == marshalValue(bv)
		default:
			return false
		}
	case time.Time:
		bv, ok := b.(time.Time)
		return ok && av.Equal(bv)
	case []map[string]any:
		bv, ok := b.([]map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !mapEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !valueEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		return ok && mapEqual(av, bv)
	default:
		return marshalValue(a) == marshalValue(b)
	}
}

// mapEqual compares two decoded tables: same keys, same values.
func mapEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !valueEqual(av, bv) {
			return false
		}
	}
	return true
}

// compactValue renders a value for display, truncated to maxValueLen runes.
func compactValue(v any) string {
	s := marshalValue(v)
	runes := []rune(s)
	if len(runes) <= maxValueLen {
		return s
	}
	return string(runes[:maxValueLen]) + "…"
}

// Merge is not yet supported for TOML (v0 is diff-only). Decoding to maps
// drops comments and formatting, which is fine for diff but not for writing a
// merged file back out — comment/format-preserving merge is the planned
// follow-up (issue #27).
func (h *Handler) Merge(_, _, _ Blob) (Blob, *ConflictInfo, error) {
	return nil, nil, fmt.Errorf("semantic merge is not yet supported for toml")
}
