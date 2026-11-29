package scene

// FHR#136: browser-ready glTF, its textures KTX2 (KHR_texture_basisu) and its
// geometry Draco-compressed (KHR_draco_mesh_compression), in the diff and the
// merge. The fixtures in testdata/webbuild are real files: a crate whose two
// textures are UASTC KTX2 (crate-ktx2-*), the same crate with its geometry
// compressed by Google's encoder, draco3dgltf 1.5.9 (crate-draco-ktx2-*), and
// that one untextured (crate-draco-*). Variant b repaints both textures and
// raises and tilts the lid; the meshes are the same in both.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/qmuntal/gltf"
)

func webBuild(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/webbuild/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// rows lists every change with a value as "path: before → after".
func rows(d StructuredDiff) []string {
	var out []string
	walk(d.Changes, func(c *DiffChange, _ int) {
		if c.Before != nil || c.After != nil {
			out = append(out, fmt.Sprintf("%s: %v → %v", c.Path, c.Before, c.After))
		}
	})
	return out
}

func TestDiffWebBuild(t *testing.T) {
	lid := []string{"nodes/Lid/translation", "nodes/Lid/rotation"}
	repaint := []string{"materials/Planks/baseColorTexture", "materials/LidPaint/baseColorTexture"}
	for _, tc := range []struct {
		name, a, b string
		want       []string
	}{
		{"KTX2", "crate-ktx2-a.glb", "crate-ktx2-b.glb", append(lid, repaint...)},
		{"Draco and KTX2", "crate-draco-ktx2-a.glb", "crate-draco-ktx2-b.glb", append(lid, repaint...)},
		{"Draco", "crate-draco-a.glb", "crate-draco-b.glb", lid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := diffOf(t, webBuild(t, tc.a), webBuild(t, tc.b))
			// Exactly these: a repainted texture is a change, and a Draco mesh that
			// is the same bytes is not.
			if got := paths(d); !sameSet(leafPaths(d), tc.want) {
				t.Fatalf("changes = %v\nwant leaves %v\nrows:\n%s", got, tc.want, strings.Join(rows(d), "\n"))
			}
			for _, p := range tc.want {
				if !strings.HasSuffix(p, "Texture") {
					continue
				}
				c := mustChange(t, d, p)
				for _, v := range []any{c.Before, c.After} {
					if s := fmt.Sprint(v); !strings.Contains(s, "mime=image/ktx2") || !strings.Contains(s, "via=KHR_texture_basisu") {
						t.Errorf("%s = %q, want the KTX2 image it samples", p, s)
					}
				}
			}
			if same := diffOf(t, webBuild(t, tc.b), webBuild(t, tc.b)); len(same.Changes) != 0 {
				t.Errorf("a file against itself: %v", rows(same))
			}
		})
	}

	t.Run("compressing the geometry is a geometry change", func(t *testing.T) {
		d := diffOf(t, webBuild(t, "crate-ktx2-a.glb"), webBuild(t, "crate-draco-ktx2-a.glb"))
		c := mustChange(t, d, "meshes/CrateBody/primitives/0/geometry")
		if c.Before != "uncompressed (POSITION NORMAL TEXCOORD_0 indices)" {
			t.Errorf("before = %v", c.Before)
		}
		if after := fmt.Sprint(c.After); !strings.HasPrefix(after, "Draco 211 B (POSITION NORMAL TEXCOORD_0 indices) hash=") {
			t.Errorf("after = %v", after)
		}
		// Nothing about the streams' bytes: a Draco accessor has none.
		for _, r := range rows(d) {
			if strings.Contains(r, "<unreadable>") || strings.Contains(r, notComparable) {
				t.Errorf("row %s", r)
			}
		}
	})

	t.Run("different Draco bytes are a geometry change", func(t *testing.T) {
		// The body's compressed geometry swapped for the lid's: the same shape
		// of accessors, other bytes.
		edited := editDoc(t, webBuild(t, "crate-draco-a.glb"), func(doc *gltf.Document) {
			body, lid := doc.Meshes[0].Primitives[0], doc.Meshes[1].Primitives[0]
			body.Extensions = lid.Extensions
		})
		d := diffOf(t, webBuild(t, "crate-draco-a.glb"), edited)
		c := mustChange(t, d, "meshes/CrateBody/primitives/0/geometry")
		if c.Before == c.After || !strings.HasPrefix(fmt.Sprint(c.After), "Draco 210 B") {
			t.Errorf("geometry %v → %v", c.Before, c.After)
		}
		if findChange(d, "meshes/CrateLid/primitives/0/geometry") != nil {
			t.Error("the lid's geometry is unchanged")
		}
	})

	t.Run("unreadable Draco bytes are never unchanged", func(t *testing.T) {
		broken := editDoc(t, webBuild(t, "crate-draco-a.glb"), func(doc *gltf.Document) {
			p := doc.Meshes[0].Primitives[0]
			p.Extensions = withExtensionField(p.Extensions, dracoExtension, "bufferView", 99)
		})
		c := mustChange(t, diffOf(t, broken, broken), "meshes/CrateBody/primitives/0/geometry")
		if !strings.HasSuffix(fmt.Sprint(c.Before), "hash=<unreadable>") {
			t.Errorf("before = %v", c.Before)
		}
	})

	t.Run("a texture with a fallback image and a KTX2 one describes both", func(t *testing.T) {
		withFallback := func(fallback string) []byte {
			return editDoc(t, webBuild(t, "crate-ktx2-a.glb"), func(doc *gltf.Document) {
				doc.Images = append(doc.Images, &gltf.Image{URI: fallback})
				doc.Textures[0].Source = gltf.Index(len(doc.Images) - 1)
			})
		}
		c := mustChange(t, diffOf(t, withFallback("planks.png"), withFallback("planks-v2.png")), "materials/Planks/baseColorTexture")
		before := fmt.Sprint(c.Before)
		if !strings.HasPrefix(before, "image=planks.png image=bufferView mime=image/ktx2") || !strings.Contains(before, "via=KHR_texture_basisu") {
			t.Errorf("before = %v", before)
		}
	})
}

// Draco meshes renamed between revisions still pair with themselves. Their
// streams are described by the compressed bytes; as <unreadable>, two meshes of
// the same shape and material were indistinguishable, and a rename of both read
// as two removed meshes and two added.
func TestDiffDracoMeshRenamesPair(t *testing.T) {
	base := editDoc(t, webBuild(t, "crate-draco-a.glb"), func(doc *gltf.Document) {
		for _, m := range doc.Meshes {
			m.Primitives[0].Material = gltf.Index(0)
		}
	})
	head := editDoc(t, base, func(doc *gltf.Document) {
		doc.Meshes[0].Name, doc.Meshes[1].Name = "Hull", "Cover"
	})
	d := diffOf(t, base, head)
	for from, to := range map[string]string{"CrateBody": "Hull", "CrateLid": "Cover"} {
		c := findChange(d, "meshes/"+to)
		if c == nil || c.Kind != Renamed || c.Before != from {
			t.Errorf("want %s renamed %s; changes:\n%s", from, to, strings.Join(rows(d), "\n"))
		}
	}
}

// ── the merge ─────────────────────────────────────────────────────────────────

// Each side's edit survives a merge of web builds, and the result is a file a
// viewer can decode: every KTX2 image and Draco buffer it names is there, and
// is the bytes the side it came from had.
func TestMergeWebBuild(t *testing.T) {
	for _, file := range []string{"crate-draco-ktx2", "crate-ktx2"} {
		t.Run(file, func(t *testing.T) {
			base := webBuild(t, file+"-a.glb")
			ours := webBuild(t, file+"-b.glb") // repainted, lid raised
			theirs := editDoc(t, base, func(doc *gltf.Document) {
				doc.Nodes[0].Translation = [3]float64{2, 0, 0}
			})
			out, conflicts := merge(t, base, ours, theirs)
			if len(conflicts) != 0 {
				t.Fatalf("conflicts %v", conflictPaths(conflicts))
			}
			got := webBuildContent(t, out)
			want := webBuildContent(t, ours)
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %s, want ours' %s", k, got[k], v)
				}
			}
			doc, _ := parseDoc(out)
			if doc.Nodes[0].Translation != [3]float64{2, 0, 0} {
				t.Errorf("their move of the crate was lost: %v", doc.Nodes[0].Translation)
			}
		})
	}

	// The two edits the fingerprints used to miss, because they compared the
	// index an extension names instead of the bytes behind it.
	t.Run("their repaint at the same image index", func(t *testing.T) {
		base := webBuild(t, "crate-ktx2-a.glb")
		ours := editDoc(t, base, func(doc *gltf.Document) { doc.Nodes[1].Translation = [3]float64{0, 1, 0} })
		repainted := webBuildBytes(t, webBuild(t, "crate-ktx2-b.glb"))
		theirs := editDoc(t, base, func(doc *gltf.Document) {
			replaceBufferView(doc, *doc.Images[0].BufferView, repainted["image planks"])
		})
		out, conflicts := merge(t, base, ours, theirs)
		if len(conflicts) != 0 {
			t.Fatalf("conflicts %v", conflictPaths(conflicts))
		}
		if got, want := webBuildContent(t, out)["material Planks"], webBuildContent(t, theirs)["material Planks"]; got != want {
			t.Errorf("their repaint was lost: %s, want %s", got, want)
		}
	})

	t.Run("their geometry edit at the same buffer view", func(t *testing.T) {
		base := webBuild(t, "crate-draco-a.glb")
		ours := editDoc(t, base, func(doc *gltf.Document) { doc.Nodes[1].Translation = [3]float64{0, 1, 0} })
		lidBytes := webBuildBytes(t, base)["draco CrateLid"]
		theirs := editDoc(t, base, func(doc *gltf.Document) {
			body, _ := primitiveDraco(doc.Meshes[0].Primitives[0])
			replaceBufferView(doc, body.BufferView, lidBytes)
		})
		out, conflicts := merge(t, base, ours, theirs)
		if len(conflicts) != 0 {
			t.Fatalf("conflicts %v", conflictPaths(conflicts))
		}
		if got := webBuildBytes(t, out)["draco CrateBody"]; string(got) != string(lidBytes) {
			t.Error("their geometry edit was lost")
		}
	})
}

// editDoc is blob, parsed, changed by edit and written back as a GLB.
func editDoc(t *testing.T, blob []byte, edit func(*gltf.Document)) []byte {
	t.Helper()
	doc, err := parseDoc(blob)
	if err != nil {
		t.Fatal(err)
	}
	edit(doc)
	out, err := encodeBlob(doc, true)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// replaceBufferView points buffer view i at a copy of data, appended to buffer 0.
func replaceBufferView(doc *gltf.Document, i int, data []byte) {
	buf := doc.Buffers[0]
	for len(buf.Data)%4 != 0 {
		buf.Data = append(buf.Data, 0)
	}
	bv := doc.BufferViews[i]
	bv.Buffer, bv.ByteOffset, bv.ByteLength = 0, len(buf.Data), len(data)
	buf.Data = append(buf.Data, data...)
	buf.ByteLength = len(buf.Data)
}

// webBuildBytes is what a viewer decodes from a web build, by name: each
// mesh's Draco buffer ("draco <mesh>") and each image ("image <name>"). It
// fails the test when an extension names something that isn't there.
func webBuildBytes(t *testing.T, blob []byte) map[string][]byte {
	t.Helper()
	validDoc(t, blob)
	doc, err := parseDoc(blob)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			if d, ok := primitiveDraco(p); ok {
				b, ok := bufferViewBytes(doc, d.BufferView)
				if !ok {
					t.Fatalf("mesh %s: Draco buffer view %d isn't there", m.Name, d.BufferView)
				}
				out["draco "+m.Name] = b
			}
		}
	}
	for i, tex := range doc.Textures {
		for _, es := range textureExtensionSources(tex) {
			if es.source < 0 || es.source >= len(doc.Images) {
				t.Fatalf("texture %d: %s names image %d, which isn't there", i, es.extension, es.source)
			}
		}
	}
	for _, im := range doc.Images {
		if im.BufferView != nil {
			b, ok := bufferViewBytes(doc, *im.BufferView)
			if !ok {
				t.Fatalf("image %s isn't there", im.Name)
			}
			out["image "+im.Name] = b
		}
	}
	return out
}

// webBuildContent is a digest of what each mesh and material draws with: the
// mesh's Draco bytes, the material's KTX2 base colour image.
func webBuildContent(t *testing.T, blob []byte) map[string]string {
	t.Helper()
	bytesOf := webBuildBytes(t, blob)
	doc, _ := parseDoc(blob)
	digest := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:6]) }
	out := map[string]string{}
	for k, b := range bytesOf {
		if strings.HasPrefix(k, "draco ") {
			out[k] = digest(b)
		}
	}
	for _, m := range doc.Materials {
		bct := m.PBRMetallicRoughness.BaseColorTexture
		srcs := textureExtensionSources(doc.Textures[bct.Index])
		if len(srcs) != 1 {
			t.Fatalf("material %s: %d extension images", m.Name, len(srcs))
		}
		im := doc.Images[srcs[0].source]
		b, _ := bufferViewBytes(doc, *im.BufferView)
		out["material "+m.Name] = im.MimeType + " " + digest(b)
	}
	return out
}

// leafPaths lists the paths of the changes that carry a value.
func leafPaths(d StructuredDiff) []string {
	var out []string
	walk(d.Changes, func(c *DiffChange, _ int) {
		if c.Before != nil || c.After != nil {
			out = append(out, c.Path)
		}
	})
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
