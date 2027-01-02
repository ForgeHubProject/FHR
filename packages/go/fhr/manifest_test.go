package fhr

import "testing"

// The source manifest's [limits] table (#74): one measured figure per handler,
// which a host scales by its own budget. These pin the reading and the
// scaling; the enforcement itself is call_test.go's and cli_test.go's.

const limitsManifest = `# FHR Official Source Manifest
name        = "fhr-official"
description = "Official Forge Handler Repository"

[formats]
".ply"  = { handler = "ply", build = "b196a39" }
".gltf" = { handler = "gltf-scene", build = "b196a39" }
".csv"  = { handler = "csv", build = "c5de69f" }

# The real figures of manifest.toml's head.
[limits]
"png"        = { max-bytes = 134217728 }  # 128 MiB
"stl"        = { max-bytes = 67108864 }   # 64 MiB
"gltf-scene" = { max-bytes = 33554432 }   # 32 MiB
"csv"        = { max-bytes = 16777216 }   # 16 MiB
"ply"        = { max-bytes = 8388608 }    # 8 MiB
"svg"        = { max-bytes = 1048576 }    # 1 MiB
`

func TestManifestMaxBytesReadsOneHandlersFigure(t *testing.T) {
	for id, want := range map[string]uint64{
		"png":        134217728,
		"stl":        67108864,
		"gltf-scene": 33554432,
		"csv":        16777216,
		"ply":        8388608,
		"svg":        1048576,
	} {
		if got := ManifestMaxBytes(limitsManifest, id); got != want {
			t.Errorf("%s: got %d, want %d", id, got, want)
		}
	}
}

func TestManifestMaxBytesMissingMeansZero(t *testing.T) {
	// A handler the table says nothing about, an unknown one, and an empty id
	// all mean "no figure": the host falls back to its own budget.
	for _, id := range []string{"wav", "no-such-handler", ""} {
		if got := ManifestMaxBytes(limitsManifest, id); got != 0 {
			t.Errorf("%q: got %d, want 0", id, got)
		}
	}
}

func TestManifestMaxBytesWithoutALimitsTable(t *testing.T) {
	// Older manifests, and any manifest that says nothing about size, parse to
	// no figures at all rather than an error.
	for _, m := range []string{"", "name = \"fhr-official\"\n", "[formats]\n\".ply\" = { handler = \"ply\" }\n"} {
		if got := ManifestMaxBytes(m, "ply"); got != 0 {
			t.Errorf("%q: got %d, want 0", m, got)
		}
	}
}

func TestManifestMaxBytesIgnoresMalformedFigures(t *testing.T) {
	// A figure that is not a positive whole number of bytes is ignored, the
	// same rule a host applies to a FORGEHUB_HANDLER_MAX_BYTES it cannot read:
	// a mistyped figure must never shrink a handler to zero or stop it working.
	cases := map[string]string{
		"zero":      "[limits]\n\"ply\" = { max-bytes = 0 }\n",
		"negative":  "[limits]\n\"ply\" = { max-bytes = -4 }\n",
		"not a int": "[limits]\n\"ply\" = { max-bytes = \"big\" }\n",
	}
	for name, m := range cases {
		if got := ManifestMaxBytes(m, "ply"); got != 0 {
			t.Errorf("%s: got %d, want 0", name, got)
		}
	}
}

func TestScaleMaxBytesFollowsTheBudget(t *testing.T) {
	for _, tc := range []struct {
		name           string
		figure, budget uint64
		want           uint64
	}{
		{"at the reference budget the figure stands", 8388608, DefaultMaxBytes, 8388608},
		{"half the budget, half the figure", 8388608, DefaultMaxBytes / 2, 4194304},
		{"a quarter", 33554432, DefaultMaxBytes / 4, 8388608},
		{"over the reference budget changes nothing", 8388608, DefaultMaxBytes * 4, 8388608},
		{"no budget changes nothing", 8388608, 0, 8388608},
		{"a small budget floors to whole bytes", 10, 1, 0},
	} {
		if got := ScaleMaxBytes(tc.figure, tc.budget); got != tc.want {
			t.Errorf("%s: ScaleMaxBytes(%d, %d) = %d, want %d", tc.name, tc.figure, tc.budget, got, tc.want)
		}
	}
}
