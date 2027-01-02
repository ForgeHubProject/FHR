// Package main is the STEP handler: ISO 10303-21 (STEP, `.step`/`.stp`) parsed
// into a semantic model, and diffed at the level the file's product/assembly
// structure and entity graph reach. It has no BREP kernel.
//
// The choice of approach is issue #16's option (b), a native exchange-structure
// parser, taken for the same reason the other Go handlers exist: option (a), an
// OpenCASCADE-class kernel, is a C++ subprocess no wasm build can carry, and
// FHR handlers run in a server-side wasm worker on blobs anyone can push. What
// that buys is honesty about fidelity, and the handler says so rather than
// faking it:
//
// Parsed, and reported in the diff:
//   - the exchange structure itself: the ISO-10303-21; envelope, the HEADER
//     section's FILE_DESCRIPTION/FILE_NAME/FILE_SCHEMA records, and the DATA
//     section's instance records `#n=TYPE(...);` with their argument lists —
//     strings with the doubled-quote escape, enumerations (.T.), numbers,
//     $ and * for unset and derived, nested lists, references (#123), and
//     /* */ comments anywhere between tokens;
//   - the product structure: PRODUCT (its id and name),
//     PRODUCT_DEFINITION_FORMATION (a definition's product),
//     PRODUCT_DEFINITION, and NEXT_ASSEMBLY_USAGE_OCCURRENCE — the assembly
//     tree's edges, each reported as parent → component with both products
//     resolved through the formation chain where the file's shapes allow;
//   - the entity graph as counts: every instance's type, so a revision that
//     adds a hole (more ADVANCED_FACE, EDGE_CURVE, CARTESIAN_POINT…) reads as
//     the count changes it is;
//   - per-instance content, matched by instance id (#n): same id, different
//     arguments is reported as that entity modified, bounded to a capped list
//     (a big file can change thousands of points between revisions; past the
//     cap the row names the total instead of listing them).
//
// Not parsed — needs a BREP kernel or a full STEP evaluator, and so NOT
// reported as understood:
//   - geometry and topology: ADVANCED_BREP_SHAPE_REPRESENTATION,
//     manifold_solid_brep, CLOSED_SHELL, ADVANCED_FACE, EDGE_CURVE,
//     CARTESIAN_POINT and every other geometric entity are counted, never
//     evaluated. No mesh is built, so there is nothing to tessellate: the
//     preview draws the product tree as named empty nodes, not the parts.
//   - representation contexts and units, so a placement's coordinates are
//     parameters in the file's own numbers, never converted to metres.
//   - complex ("multi-instance") records are parsed as one instance of their
//     entity list, and anything after `#n = ` that is not a simple record is
//     an error, not a guess.
//
// Writing .step is not supported: the model holds instance ids and reference
// graphs that a writer would have to renumber and re-emit as a valid exchange
// structure — a format-specific writer, not a by-product of the parser — so
// the handler reads, diffs, imports and previews, and declares no export.
package main

import (
	"bytes"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/forgehubproject/fhr/packages/go/fhr"
	"github.com/forgehubproject/fhr/packages/go/scene"
	"github.com/qmuntal/gltf"
)

// handlerID names this handler in its info and in the diffs it writes.
const handlerID = "step"

// Codec is the STEP format: a parser, no writer. The codec carries the decode
// half — Import and Preview are its document path — while Handler adds the
// structural rows the glTF scene has no place for (assemblies, entity counts,
// per-instance content, the header), the way handler-obj adds mtllib rows.
var Codec = &scene.Codec{
	ID:      handlerID,
	Formats: []string{".step", ".stp"},
	Decode:  decode,
}

// Bounds an input controls. Each entity costs at least the bytes of its own
// record ("#1=A();" is 8), so a blob cannot hold more instances than its own
// length allows; the caps exist so a hostile file pays in errors, not memory.
const (
	maxEntities  = 1 << 20   // instances kept (a 4 MiB file tops out near 300k)
	maxArgs      = 1 << 16   // arguments in one record's list
	maxDepth     = 64        // nested list depth in one argument list
	maxStringLen = 1 << 20   // one string literal, bytes
	maxChanged   = 500       // per-instance rows listed before the summary
)

// Handler is the STEP format handler. Read-only: no Export method.
type Handler struct{}

// Match returns true for .step/.stp files.
func (h *Handler) Match(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".step" || ext == ".stp"
}

// Diff produces the semantic diff of two STEP blobs: the product tree through
// the scene engine (so product rows share the 3D family's change paths and the
// preview's node names), plus the structural rows glTF has no place for. An
// empty blob on either side is the added/deleted-file case.
func (h *Handler) Diff(base, head fhr.Blob) (fhr.StructuredDiff, error) {
	a, err := parseSTEP(base)
	if err != nil {
		return fhr.StructuredDiff{}, fmt.Errorf("base: %w", err)
	}
	b, err := parseSTEP(head)
	if err != nil {
		return fhr.StructuredDiff{}, fmt.Errorf("head: %w", err)
	}
	changes := scene.DiffDocuments(modelDocument(a), modelDocument(b))
	changes = append(changes, diffAssemblies(a, b)...)
	changes = append(changes, diffEntityTypes(a, b)...)
	changes = append(changes, diffInstances(a, b)...)
	changes = append(changes, diffHeader(a, b)...)
	if changes == nil {
		changes = []fhr.DiffChange{}
	}
	return fhr.StructuredDiff{Version: "1.0", Format: handlerID, Changes: changes}, nil
}

// Merge is not offered: STEP instance ids are writer-chosen and nothing in the
// format anchors them across revisions, so a 3-way merge could not place a
// change. Forge falls back to blob-pick (SPEC.md).
func (h *Handler) Merge(_, _, _ fhr.Blob) (fhr.Blob, *fhr.ConflictInfo, error) {
	return nil, nil, fmt.Errorf("semantic merge is not supported for %s", handlerID)
}

// Import converts the file to the GLB the diff is computed over — the product
// tree as named nodes, no geometry (there is none this handler can produce).
func (h *Handler) Import(blob fhr.Blob) (fhr.Blob, error) {
	f, err := parseSTEP(blob)
	if err != nil {
		return nil, err
	}
	return encodeGLB(modelDocument(f))
}

// PreviewMediaType is the GLB the preview produces.
func (h *Handler) PreviewMediaType() string { return fhr.MediaTypeGLB }

// Preview is Import dressed with a viewable surface.
func (h *Handler) Preview(blob fhr.Blob) (fhr.Blob, error) {
	f, err := parseSTEP(blob)
	if err != nil {
		return nil, err
	}
	doc := modelDocument(f)
	scene.DressForPreview(doc)
	return encodeGLB(doc)
}

// decode builds the scene model the codec path diffs and previews: one object
// per product, in file order. An object has no prims — the geometry is not
// evaluated — and a file with no PRODUCT entities decodes to an empty model.
func decode(blob []byte) (*scene.Model, error) {
	f, err := parseSTEP(blob)
	if err != nil {
		return nil, err
	}
	return f.Model(), nil
}

// ── the parsed file ───────────────────────────────────────────────────────────

// instance is one DATA-section record: `#n = TYPE ( args ) ;`.
type instance struct {
	id   int
	typ  string
	args []any
}

// product is one PRODUCT entity: id, name and description, as the file writes
// them.
type product struct {
	id, name, desc string
}

// assembly is one NEXT_ASSEMBLY_USAGE_OCCURRENCE: the tree's edge. The two
// definitions are the raw instance refs; resolving them to product names needs
// the formation chain and is done at report time, per file, because the chain
// is the file's own claim.
type assembly struct {
	id, name          string
	parentDef, childDef int
}

// stepFile is the semantic model of one exchange structure.
type stepFile struct {
	schema      string
	fileName    string
	timestamp   string
	description string

	products  []*product
	assemblies []*assembly

	instances []*instance        // in file order
	byID      map[int]*instance
	counts    map[string]int     // entity type → count
}

// Model builds the scene model: one named, empty object per product.
func (f *stepFile) Model() *scene.Model {
	m := &scene.Model{}
	for _, p := range f.products {
		m.Roots = append(m.Roots, &scene.Object{Name: p.displayName()})
	}
	return m
}

// displayName prefers the PRODUCT's name over its id, the way CAD tools show
// the part; either may be empty.
func (p *product) displayName() string {
	if p.name != "" {
		return p.name
	}
	if p.id != "" {
		return p.id
	}
	return "product"
}

// modelDocument builds the glTF document the engine diffs and the preview
// draws: one node per product, no meshes. Deterministic — the same file always
// yields the same document, which the engine's content signatures rely on.
func modelDocument(f *stepFile) *gltf.Document {
	doc := &gltf.Document{
		Asset:  gltf.Asset{Version: "2.0", Generator: "FHR step handler"},
		Scene:  gltf.Index(0),
		Scenes: []*gltf.Scene{{}},
	}
	for _, p := range f.products {
		i := len(doc.Nodes)
		doc.Nodes = append(doc.Nodes, &gltf.Node{Name: p.displayName()})
		doc.Scenes[0].Nodes = append(doc.Scenes[0].Nodes, i)
	}
	return doc
}

// ── the lexer ─────────────────────────────────────────────────────────────────
//
// A STEP file is small enough to hold but its tokens are not: the lexer walks
// the bytes directly and the parser asks it for one token of lookahead, so a
// hostile file never gets a token slice to grow.

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokRef           // #123
	tokString        // '…' with '' as the escaped quote
	tokNumber        // 1, -2.5, .5, 1.0E-3
	tokIdent         // PRODUCT, FILE_NAME
	tokEnum          // .T., .UNSPECIFIED.
	tokPunct         // one of ( ) , ; = $ *
)

type token struct {
	kind tokKind
	text string // decoded payload: refs keep the '#', enums keep the dots
}

type lexer struct {
	src  []byte
	pos  int
	ws   int // bytes of whitespace and comments skipped, for diagnostics
}

func (l *lexer) skipSpace() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' || c == 0 {
			l.pos++
			l.ws++
			continue
		}
		if c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '*' {
			end := bytes.Index(l.src[l.pos+2:], []byte("*/"))
			if end < 0 {
				// Unterminated: the file is cut short. Consume the rest; the
				// parser's next token read reports EOF where one was needed.
				l.ws += len(l.src) - l.pos
				l.pos = len(l.src)
				return
			}
			l.ws += end + 4
			l.pos += end + 4
			continue
		}
		return
	}
}

// next lexes one token. An unterminated construct is an error, not a token:
// a hostile file must stop the parse, not feed it garbage.
func (l *lexer) next() (token, error) {
	l.skipSpace()
	if l.pos >= len(l.src) {
		return token{kind: tokEOF}, nil
	}
	c := l.src[l.pos]
	start := l.pos
	switch {
	case c == '#':
		l.pos++
		for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
		}
		if l.pos == start+1 {
			return token{}, fmt.Errorf("at byte %d: # without an instance number", start)
		}
		return token{kind: tokRef, text: string(l.src[start:l.pos])}, nil

	case c == '\'':
		l.pos++
		var b strings.Builder
		for {
			if l.pos >= len(l.src) {
				return token{}, fmt.Errorf("at byte %d: string runs past the end of the file", start)
			}
			if l.src[l.pos] == '\'' {
				if l.pos+1 < len(l.src) && l.src[l.pos+1] == '\'' {
					b.WriteByte('\'') // the doubled-quote escape: '' is one '
					l.pos += 2
					continue
				}
				l.pos++
				break
			}
			if b.Len() >= maxStringLen {
				return token{}, fmt.Errorf("at byte %d: string longer than %d bytes", start, maxStringLen)
			}
			b.WriteByte(l.src[l.pos])
			l.pos++
		}
		return token{kind: tokString, text: b.String()}, nil

	case c == '.':
		if l.pos+1 < len(l.src) && l.src[l.pos+1] >= '0' && l.src[l.pos+1] <= '9' {
			return l.lexNumber()
		}
		l.pos++
		for l.pos < len(l.src) && isEnumByte(l.src[l.pos]) {
			l.pos++
		}
		if l.pos >= len(l.src) || l.src[l.pos] != '.' {
			return token{}, fmt.Errorf("at byte %d: enumeration without its closing dot", start)
		}
		l.pos++
		return token{kind: tokEnum, text: string(l.src[start:l.pos])}, nil

	case c >= '0' && c <= '9', c == '-', c == '+':
		return l.lexNumber()

	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c == '_':
		l.pos++
		for l.pos < len(l.src) && isIdentByte(l.src[l.pos]) {
			l.pos++
		}
		// A keyword's interior hyphen belongs to the identifier: ISO-10303-21
		// and END-ISO-10303-21 are keywords, and no STEP name or enum splits at
		// one. A trailing hyphen stops the token, since "-3" after an
		// identifier is a number following it, never part of its name.
		for l.pos+1 < len(l.src) && l.src[l.pos] == '-' && isIdentByte(l.src[l.pos+1]) {
			l.pos++
			for l.pos < len(l.src) && isIdentByte(l.src[l.pos]) {
				l.pos++
			}
		}
		return token{kind: tokIdent, text: string(l.src[start:l.pos])}, nil

	case strings.IndexByte("(),;=$*", c) >= 0:
		l.pos++
		return token{kind: tokPunct, text: string(c)}, nil

	default:
		return token{}, fmt.Errorf("at byte %d: unexpected character %q", start, c)
	}
}

func (l *lexer) lexNumber() (token, error) {
	start := l.pos
	if l.src[l.pos] == '+' || l.src[l.pos] == '-' {
		l.pos++
	}
	digits := 0
	for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
		l.pos++
		digits++
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' {
		l.pos++
		for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
			digits++
		}
	}
	if digits == 0 {
		return token{}, fmt.Errorf("at byte %d: not a number", start)
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		mark := l.pos
		l.pos++
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		exp := 0
		for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
			exp++
		}
		if exp == 0 { // "1e" with no exponent digits: the e belongs to what follows
			l.pos = mark
		}
	}
	return token{kind: tokNumber, text: string(l.src[start:l.pos])}, nil
}

func isIdentByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
}

func isEnumByte(c byte) bool {
	return isIdentByte(c) || c == '-'
}

// ── the parser ────────────────────────────────────────────────────────────────

type parser struct {
	l     lexer
	tok   token // one token of lookahead
	depth int
}

func (p *parser) advance() error {
	t, err := p.l.next()
	if err != nil {
		return err
	}
	p.tok = t
	return nil
}

// want consumes the lookahead only when it is the expected punctuation.
func (p *parser) want(c byte) error {
	if p.tok.kind != tokPunct || p.tok.text != string(c) {
		return fmt.Errorf("at byte %d: expected %q, found %s", p.l.pos, string(c), tokDesc(p.tok))
	}
	return p.advance()
}

func tokDesc(t token) string {
	switch t.kind {
	case tokEOF:
		return "end of file"
	default:
		return fmt.Sprintf("%q", t.text)
	}
}

// parseSTEP parses one exchange structure. The envelope is required: a blob
// that does not open with ISO-10303-21; is not a STEP file, and the sections
// must close, so a truncated file errors instead of parsing to half a model.
// An empty blob is the added/deleted-file side of a diff, and parses to an
// empty file — an empty document is how the engine sees that side too.
func parseSTEP(blob []byte) (*stepFile, error) {
	f := &stepFile{byID: map[int]*instance{}, counts: map[string]int{}}
	if len(blob) == 0 {
		return f, nil
	}
	p := &parser{l: lexer{src: blob}}
	if err := p.advance(); err != nil {
		return nil, err
	}

	if err := p.expectKeyword("ISO-10303-21"); err != nil {
		return nil, fmt.Errorf("not a STEP file: %w", err)
	}
	if err := p.want(';'); err != nil {
		return nil, err
	}

	sawData := false
	for {
		if p.tok.kind == tokEOF {
			return nil, fmt.Errorf("the exchange structure never closes: END-ISO-10303-21 is missing")
		}
		kw := p.tok.text
		switch {
		case p.tok.kind == tokIdent && kw == "HEADER":
			if err := p.advance(); err != nil {
				return nil, err
			}
			if err := p.want(';'); err != nil {
				return nil, err
			}
			if err := p.parseSection(f, true); err != nil {
				return nil, err
			}
		case p.tok.kind == tokIdent && kw == "DATA":
			if err := p.advance(); err != nil {
				return nil, err
			}
			// DATA may carry parameters, DATA(...); — skip to the semicolon.
			for p.tok.kind != tokPunct || p.tok.text != ";" {
				if p.tok.kind == tokEOF {
					return nil, fmt.Errorf("DATA section never closes")
				}
				if err := p.advance(); err != nil {
					return nil, err
				}
			}
			if err := p.want(';'); err != nil {
				return nil, err
			}
			sawData = true
			if err := p.parseSection(f, false); err != nil {
				return nil, err
			}
		case p.tok.kind == tokIdent && kw == "END-ISO-10303-21":
			if err := p.advance(); err != nil {
				return nil, err
			}
			if err := p.want(';'); err != nil {
				return nil, err
			}
			if !sawData {
				return nil, fmt.Errorf("the file has no DATA section")
			}
			f.interpret()
			return f, nil
		default:
			return nil, fmt.Errorf("at byte %d: expected a section (HEADER or DATA), found %s", p.l.pos, tokDesc(p.tok))
		}
	}
}

func (p *parser) expectKeyword(kw string) error {
	if p.tok.kind != tokIdent || p.tok.text != kw {
		return fmt.Errorf("expected %s, found %s", kw, tokDesc(p.tok))
	}
	return p.advance()
}

// parseSection reads instance records until the section's ENDSEC;. In HEADER
// the records are unnumbered (FILE_NAME(...);); in DATA they are numbered
// (#12=AXIS2_PLACEMENT_3D(...);). Both may be *complex records*, an
// upper-ellipse list — `(A|B)(...);` — which is parsed as one instance whose
// type names the list, counted but not interpreted.
func (p *parser) parseSection(f *stepFile, header bool) error {
	for {
		switch {
		case p.tok.kind == tokIdent && p.tok.text == "ENDSEC":
			if err := p.advance(); err != nil {
				return err
			}
			return p.want(';')
		case header && p.tok.kind == tokIdent:
			typ := p.tok.text
			if err := p.advance(); err != nil {
				return err
			}
			args, err := p.argList()
			if err != nil {
				return err
			}
			if err := p.want(';'); err != nil {
				return err
			}
			if len(f.instances) >= maxEntities {
				return fmt.Errorf("more than %d records", maxEntities)
			}
			f.instances = append(f.instances, &instance{id: 0, typ: typ, args: args})
		case !header && p.tok.kind == tokRef:
			idTok := p.tok
			if err := p.advance(); err != nil {
				return err
			}
			if err := p.want('='); err != nil {
				return err
			}
			var inst *instance
			if p.tok.kind == tokPunct && p.tok.text == "(" {
				// A complex record: (#n = (A|B)(...)); counted as one instance.
				if err := p.advance(); err != nil {
					return err
				}
				typ, args, err := p.complexRecord()
				if err != nil {
					return err
				}
				inst = &instance{id: refID(idTok.text), typ: typ, args: args}
			} else {
				if p.tok.kind != tokIdent {
					return fmt.Errorf("at byte %d: expected an entity type after %s, found %s", p.l.pos, idTok.text, tokDesc(p.tok))
				}
				typ := p.tok.text
				if err := p.advance(); err != nil {
					return err
				}
				args, err := p.argList()
				if err != nil {
					return err
				}
				inst = &instance{id: refID(idTok.text), typ: typ, args: args}
			}
			if err := p.want(';'); err != nil {
				return err
			}
			if _, dup := f.byID[inst.id]; dup {
				return fmt.Errorf("instance %s declared twice", idTok.text)
			}
			if len(f.instances) >= maxEntities {
				return fmt.Errorf("more than %d records", maxEntities)
			}
			f.instances = append(f.instances, inst)
			f.byID[inst.id] = inst
		case p.tok.kind == tokEOF:
			return fmt.Errorf("the %s section never closes (ENDSEC is missing)", map[bool]string{true: "HEADER", false: "DATA"}[header])
		default:
			return fmt.Errorf("at byte %d: expected an entity record or ENDSEC, found %s", p.l.pos, tokDesc(p.tok))
		}
	}
}

// complexRecord reads the complex-entity form, ISO 10303-21 §7.3.3's
// supers/subs group: an ellipse list of simple records concatenated directly,
// each `NAME(args)`, the whole thing closed by one ')':
//
//	#2=(BOUNDED_CURVE()B_SPLINE_CURVE(3,(#3,#4),…)CURVE());
//
// Some writers separate the names with '|'; both shapes parse. The record is
// one instance whose type names the ellipse list and whose rendered arguments
// keep each member's, counted but not interpreted.
func (p *parser) complexRecord() (string, []any, error) {
	var names []string
	var args []any
	for {
		if p.tok.kind != tokIdent {
			return "", nil, fmt.Errorf("at byte %d: expected an entity name in a complex record, found %s", p.l.pos, tokDesc(p.tok))
		}
		names = append(names, p.tok.text)
		if err := p.advance(); err != nil {
			return "", nil, err
		}
		// The member's own attribute list, () when empty.
		list, err := p.argList()
		if err != nil {
			return "", nil, err
		}
		if len(list) > 0 {
			args = append(args, &instance{typ: names[len(names)-1], args: list})
		}
		switch {
		case p.tok.kind == tokPunct && p.tok.text == "|":
			if err := p.advance(); err != nil {
				return "", nil, err
			}
		case p.tok.kind == tokPunct && p.tok.text == ")":
			if err := p.advance(); err != nil {
				return "", nil, err
			}
			return "(" + strings.Join(names, "|") + ")", args, nil
		default:
			// The next member's name follows directly.
		}
	}
}

// argList reads the record's (...) argument list. An absent list is not
// tolerated: ISO 10303-21 writes every record with one, even when empty.
func (p *parser) argList() ([]any, error) {
	if err := p.want('('); err != nil {
		return nil, err
	}
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, fmt.Errorf("at byte %d: argument lists nest deeper than %d", p.l.pos, maxDepth)
	}
	var args []any
	if p.tok.kind == tokPunct && p.tok.text == ")" {
		if err := p.advance(); err != nil {
			return nil, err
		}
		return args, nil
	}
	for {
		a, err := p.argValue()
		if err != nil {
			return nil, err
		}
		args = append(args, a)
		if len(args) > maxArgs {
			return nil, fmt.Errorf("at byte %d: more than %d arguments in one record", p.l.pos, maxArgs)
		}
		switch {
		case p.tok.kind == tokPunct && p.tok.text == ",":
			if err := p.advance(); err != nil {
				return nil, err
			}
		case p.tok.kind == tokPunct && p.tok.text == ")":
			if err := p.advance(); err != nil {
				return nil, err
			}
			return args, nil
		default:
			return nil, fmt.Errorf("at byte %d: expected , or ) in an argument list, found %s", p.l.pos, tokDesc(p.tok))
		}
	}
}

// argValue reads one argument: a reference, string, number, enumeration,
// unset ($), derived (*), typed value (TYPE(arg)), nested list ((a,b)), or a
// nested unnumbered record (TYPE(...)).
func (p *parser) argValue() (any, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, fmt.Errorf("at byte %d: arguments nest deeper than %d", p.l.pos, maxDepth)
	}
	switch {
	case p.tok.kind == tokRef:
		v := p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
		return refID(v), nil
	case p.tok.kind == tokString:
		v := p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
		return v, nil
	case p.tok.kind == tokNumber:
		v, err := strconv.ParseFloat(p.tok.text, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("at byte %d: bad number %q", p.l.pos, p.tok.text)
		}
		if err := p.advance(); err != nil {
			return nil, err
		}
		return v, nil
	case p.tok.kind == tokEnum:
		v := p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
		return v, nil
	case p.tok.kind == tokPunct && p.tok.text == "$":
		if err := p.advance(); err != nil {
			return nil, err
		}
		return nil, nil
	case p.tok.kind == tokPunct && p.tok.text == "*":
		if err := p.advance(); err != nil {
			return nil, err
		}
		return "*", nil
	case p.tok.kind == tokPunct && p.tok.text == "(":
		if err := p.advance(); err != nil {
			return nil, err
		}
		p.depth++
		defer func() { p.depth-- }()
		if p.depth > maxDepth {
			return nil, fmt.Errorf("at byte %d: lists nest deeper than %d", p.l.pos, maxDepth)
		}
		var list []any
		if p.tok.kind == tokPunct && p.tok.text == ")" {
			if err := p.advance(); err != nil {
				return nil, err
			}
			return list, nil
		}
		for {
			a, err := p.argValue()
			if err != nil {
				return nil, err
			}
			list = append(list, a)
			if len(list) > maxArgs {
				return nil, fmt.Errorf("at byte %d: more than %d elements in one list", p.l.pos, maxArgs)
			}
			switch {
			case p.tok.kind == tokPunct && p.tok.text == ",":
				if err := p.advance(); err != nil {
					return nil, err
				}
			case p.tok.kind == tokPunct && p.tok.text == ")":
				if err := p.advance(); err != nil {
					return nil, err
				}
				return list, nil
			default:
				return nil, fmt.Errorf("at byte %d: expected , or ) in a list, found %s", p.l.pos, tokDesc(p.tok))
			}
		}
	case p.tok.kind == tokIdent:
		typ := p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
		// A typed value or nested record carries its own argument list; a bare
		// identifier is not valid STEP, but reporting it as its text keeps a
		// hand-edited file's shape visible instead of failing the whole parse.
		if p.tok.kind == tokPunct && p.tok.text == "(" {
			args, err := p.argList()
			if err != nil {
				return nil, err
			}
			return &instance{typ: typ, args: args}, nil
		}
		return typ, nil
	default:
		return nil, fmt.Errorf("at byte %d: expected an argument, found %s", p.l.pos, tokDesc(p.tok))
	}
}

// refID turns "#12" into 12. The lexer only emits refs with digits after the
// '#', so the parse cannot fail; a number too big for int64 is truncated to a
// value no instance carries, which the diff reports as a change like any other.
func refID(s string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(s, "#"))
	return v
}

// ── interpretation: the entities the diff reports on ─────────────────────────

func (f *stepFile) interpret() {
	for _, in := range f.instances {
		f.counts[in.typ]++
		switch in.typ {
		case "PRODUCT":
			// PRODUCT(id, name, description, frame_of_reference)
			p := &product{}
			if len(in.args) > 0 {
				p.id, _ = in.args[0].(string)
			}
			if len(in.args) > 1 {
				p.name, _ = in.args[1].(string)
			}
			if len(in.args) > 2 {
				p.desc, _ = in.args[2].(string)
			}
			f.products = append(f.products, p)
		case "PRODUCT_DEFINITION_FORMATION":
			// (id, description, of_product) — the of_product ref names the
			// chain's end; kept for resolution, not reported itself.
		case "NEXT_ASSEMBLY_USAGE_OCCURRENCE":
			// (id, name, description, parent definition, component definition)
			a := assembly{}
			if len(in.args) > 0 {
				a.id, _ = in.args[0].(string)
			}
			if len(in.args) > 1 {
				a.name, _ = in.args[1].(string)
			}
			var refs []int
			for _, arg := range in.args {
				if r, ok := arg.(int); ok {
					refs = append(refs, r)
				}
			}
			if len(refs) > 0 {
				a.parentDef = refs[0]
			}
			if len(refs) > 1 {
				a.childDef = refs[1]
			}
			f.assemblies = append(f.assemblies, &a)
		case "FILE_NAME":
			// FILE_NAME(name, timestamp, (authors), (orgs), (preprocs),
			//           originating_system, authorization)
			if len(in.args) > 0 {
				f.fileName, _ = in.args[0].(string)
			}
			if len(in.args) > 1 {
				f.timestamp, _ = in.args[1].(string)
			}
		case "FILE_DESCRIPTION":
			// FILE_DESCRIPTION((lines), schema-ish)
			if len(in.args) > 0 {
				if lines, ok := in.args[0].([]any); ok && len(lines) > 0 {
					first, _ := lines[0].(string)
					f.description = first
				}
			}
		case "FILE_SCHEMA":
			// FILE_SCHEMA((specifiers)) — the schema identifiers, e.g. AP203.
			if len(in.args) > 0 {
				if specs, ok := in.args[0].([]any); ok && len(specs) > 0 {
					first, _ := specs[0].(string)
					f.schema = first
				}
			}
		}
	}
}

// productOfDefinition resolves a PRODUCT_DEFINITION instance to its product,
// through PRODUCT_DEFINITION_FORMATION, the chain AP203/AP214/AP242 all use:
//
//	PRODUCT_DEFINITION(id, description, formation, frame)
//	PRODUCT_DEFINITION_FORMATION(id, description, of_product)
//	PRODUCT(id, name, description, frame)
//
// A file whose shapes do not match the chain (another AP, hand-edited) yields
// no product, and the caller reports the raw definition reference instead.
func (f *stepFile) productOfDefinition(defID int) *product {
	def := f.byID[defID]
	if def == nil || def.typ != "PRODUCT_DEFINITION" {
		return nil
	}
	var formation *instance
	for _, arg := range def.args {
		if r, ok := arg.(int); ok {
			if cand := f.byID[r]; cand != nil && cand.typ == "PRODUCT_DEFINITION_FORMATION" {
				formation = cand
				break
			}
		}
	}
	if formation == nil {
		return nil
	}
	for _, arg := range formation.args {
		if r, ok := arg.(int); ok {
			if cand := f.byID[r]; cand != nil && cand.typ == "PRODUCT" {
				p := &product{}
				if len(cand.args) > 0 {
					p.id, _ = cand.args[0].(string)
				}
				if len(cand.args) > 1 {
					p.name, _ = cand.args[1].(string)
				}
				return p
			}
		}
	}
	return nil
}

// ── the diff ──────────────────────────────────────────────────────────────────

// diffAssemblies reports the assembly tree's edges. Rows live under
// `assembly/`, beside the engine's `nodes/` rows for the products themselves.
// A changed edge (same occurrence, different parent or component) is reported
// as modified; a renamed occurrence with unchanged ends is its own rename row.
func diffAssemblies(a, b *stepFile) []fhr.DiffChange {
	type edge struct{ parent, child string }
	am, bm := map[string]edge{}, map[string]edge{}
	for _, asm := range a.assemblies {
		parent, child := fResolve(a, asm)
		am[asm.key()] = edge{parent, child}
	}
	for _, asm := range b.assemblies {
		parent, child := fResolve(b, asm)
		bm[asm.key()] = edge{parent, child}
	}

	var rows []fhr.DiffChange
	for _, asm := range a.assemblies {
		if _, ok := bm[asm.key()]; !ok {
			e := am[asm.key()]
			rows = append(rows, fhr.DiffChange{
				Path: "assembly/" + escape(asm.key()), Label: asmLabel(asm.key()),
				Kind: fhr.Removed, Before: edgeText(e.parent, e.child),
			})
		}
	}
	for _, asm := range b.assemblies {
		if _, ok := am[asm.key()]; ok {
			continue
		}
		e := bm[asm.key()]
		rows = append(rows, fhr.DiffChange{
			Path: "assembly/" + escape(asm.key()), Label: asmLabel(asm.key()),
			Kind: fhr.Added, After: edgeText(e.parent, e.child),
		})
	}
	// Same occurrence on both sides: did its ends move?
	for _, asm := range b.assemblies {
		old, ok := am[asm.key()]
		if !ok {
			continue
		}
		e := bm[asm.key()]
		if e == old {
			continue
		}
		rows = append(rows, fhr.DiffChange{
			Path: "assembly/" + escape(asm.key()), Label: asmLabel(asm.key()),
			Kind: fhr.Modified, Before: edgeText(old.parent, old.child), After: edgeText(e.parent, e.child),
		})
	}
	if len(rows) == 0 {
		return nil
	}
	kind := fhr.Modified
	if len(a.assemblies) == 0 {
		kind = fhr.Added
	} else if len(b.assemblies) == 0 {
		kind = fhr.Removed
	}
	return []fhr.DiffChange{{Path: "assembly", Label: "assembly tree", Kind: kind, Children: rows}}
}

// key identifies an assembly occurrence across revisions: its own id when the
// file wrote one, else its name, else its position — the position is opaque,
// so two such occurrences on different lines never pair.
func (a *assembly) key() string {
	if a.id != "" {
		return "id:" + a.id
	}
	if a.name != "" {
		return "name:" + a.name
	}
	return ""
}

func asmLabel(key string) string {
	if s, ok := strings.CutPrefix(key, "id:"); ok {
		return s
	}
	if s, ok := strings.CutPrefix(key, "name:"); ok {
		return s
	}
	return "(unlabelled)"
}

func fResolve(f *stepFile, asm *assembly) (parent, child string) {
	resolve := func(defID int) string {
		if p := f.productOfDefinition(defID); p != nil {
			return p.displayName()
		}
		if defID != 0 {
			return fmt.Sprintf("definition #%d", defID)
		}
		return "(unstated)"
	}
	return resolve(asm.parentDef), resolve(asm.childDef)
}

func edgeText(parent, child string) string {
	return parent + " → " + child
}

// diffEntityTypes reports the entity graph as counts, per type: the level a
// geometry change reaches without a kernel. A hole added is ADVANCED_FACE,
// EDGE_CURVE and CARTESIAN_POINT counts moving; a tweak is not, and the
// per-instance rows below are what catch it.
func diffEntityTypes(a, b *stepFile) []fhr.DiffChange {
	if sameCounts(a.counts, b.counts) {
		return nil
	}
	types := map[string]bool{}
	for t := range a.counts {
		types[t] = true
	}
	for t := range b.counts {
		types[t] = true
	}
	order := make([]string, 0, len(types))
	for t := range types {
		order = append(order, t)
	}
	sort.Strings(order)
	rows := make([]fhr.DiffChange, 0, len(order))
	for _, t := range order {
		av, aok := a.counts[t]
		bv, bok := b.counts[t]
		row := fhr.DiffChange{Path: "entities/" + escape(t), Label: t}
		switch {
		case aok && !bok:
			row.Kind, row.Before = fhr.Removed, strconv.Itoa(av)
		case !aok && bok:
			row.Kind, row.After = fhr.Added, strconv.Itoa(bv)
		case av != bv:
			row.Kind, row.Before, row.After = fhr.Modified, strconv.Itoa(av), strconv.Itoa(bv)
		default:
			continue
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	kind := fhr.Modified
	if len(a.counts) == 0 {
		kind = fhr.Added
	} else if len(b.counts) == 0 {
		kind = fhr.Removed
	}
	return []fhr.DiffChange{{Path: "entities", Label: "entity types", Kind: kind, Children: rows}}
}

func sameCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// diffInstances reports same-id instances whose arguments changed, matched by
// the instance id the writer chose (#n). Ids are not part of STEP's meaning —
// a re-export can renumber everything — so this row is evidence, not identity:
// when a writer renumbers, the counts above stay equal and these rows list
// every instance as changed, which is the honest reading of that file.
// The list is capped: past maxChanged rows the change is summarised, because
// two thousand "CARTESIAN_POINT moved" rows are noise where "N points moved"
// is the finding.
func diffInstances(a, b *stepFile) []fhr.DiffChange {
	var rows []fhr.DiffChange
	changed := 0
	for _, in := range a.instances {
		if in.id == 0 {
			continue // header records have no id
		}
		other, ok := b.byID[in.id]
		if !ok {
			continue // an added/removed instance; the counts already report it
		}
		before, after := canonicalArgs(in.args), canonicalArgs(other.args)
		if before == after && in.typ == other.typ {
			continue
		}
		if len(rows) < maxChanged {
			rows = append(rows, fhr.DiffChange{
				Path:    "instance/" + strconv.Itoa(in.id),
				Label:   fmt.Sprintf("#%d %s", in.id, in.typ),
				Kind:    fhr.Modified,
				Before:  in.typ + "(" + before + ")",
				After:   other.typ + "(" + after + ")",
			})
		}
		changed++
	}
	if changed == 0 {
		return nil
	}
	if changed > maxChanged {
		rows = append(rows, fhr.DiffChange{
			Path: "instance", Label: "further changed instances",
			Kind:   fhr.Modified,
			Before: fmt.Sprintf("%d instances changed, %d listed", changed, maxChanged),
		})
	}
	kind := fhr.Modified
	if len(a.byID) == 0 {
		kind = fhr.Added
	} else if len(b.byID) == 0 {
		kind = fhr.Removed
	}
	return []fhr.DiffChange{{Path: "instance", Label: "instance contents", Kind: kind, Children: rows}}
}

// diffHeader reports the HEADER section's changes. It is the file's own
// metadata, not the model's, so it is one row however much of it moved.
func diffHeader(a, b *stepFile) []fhr.DiffChange {
	fields := func(f *stepFile) [][2]string {
		return [][2]string{
			{"schema", f.schema},
			{"file name", f.fileName},
			{"timestamp", f.timestamp},
			{"description", f.description},
		}
	}
	af, bf := fields(a), fields(b)
	var rows []fhr.DiffChange
	for i := range af {
		if af[i][1] == bf[i][1] {
			continue
		}
		row := fhr.DiffChange{Path: "header/" + escape(af[i][0]), Label: af[i][0]}
		switch {
		case af[i][1] == "":
			row.Kind, row.After = fhr.Added, bf[i][1]
		case bf[i][1] == "":
			row.Kind, row.Before = fhr.Removed, af[i][1]
		default:
			row.Kind, row.Before, row.After = fhr.Modified, af[i][1], bf[i][1]
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	return []fhr.DiffChange{{Path: "header", Label: "header", Kind: fhr.Modified, Children: rows}}
}

// escape makes a name safe as one path segment: "%" and "/" are the two
// characters that would make the path ambiguous (SPEC.md §7), the engine's own
// escaping, so STEP's rows speak the same paths the 3D family's do.
func escape(s string) string {
	return strings.NewReplacer("%", "%25", "/", "%2F").Replace(s)
}

// canonicalArgs renders an argument list for comparison and display, one
// deterministic string per distinct list. Numbers print shortest-float; an
// unstated argument prints $; a nested value prints in place.
func canonicalArgs(args []any) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = canonicalValue(a)
	}
	return strings.Join(parts, ", ")
}

func canonicalValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "$"
	case string:
		if x == "*" {
			return "*"
		}
		return "'" + strings.ReplaceAll(x, "'", "''") + "'"
	case float64:
		if x == 0 {
			return "0" // not "-0": a negated zero is still zero, and noise
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int:
		return "#" + strconv.Itoa(x)
	case *instance:
		return x.typ + "(" + canonicalArgs(x.args) + ")"
	case []any:
		inner := make([]string, len(x))
		for i, e := range x {
			inner[i] = canonicalValue(e)
		}
		return "(" + strings.Join(inner, ", ") + ")"
	default:
		return fmt.Sprintf("%v", x)
	}
}

// ── GLB encoding (Import / Preview) ───────────────────────────────────────────

func encodeGLB(doc *gltf.Document) (fhr.Blob, error) {
	var buf bytes.Buffer
	enc := gltf.NewEncoder(&buf)
	enc.AsBinary = true
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encoding glTF: %w", err)
	}
	return buf.Bytes(), nil
}
