package fhr

import "github.com/BurntSushi/toml"

// The source manifest's [limits] table (SPEC.md §4): one figure per handler,
// the largest file, per side, a host gives it at the reference budget — what
// the glTF handler takes inside a 5 s timeout, 32 MiB (DefaultMaxBytes). A
// host scales every figure by its own budget (ForgeHub:
// FORGEHUB_HANDLER_MAX_BYTES) and gives a handler the table says nothing about
// the budget itself; forge's local diff has no limit and ignores the table.
//
// The figures are measured, not guessed (ForgeHub's scripts/handler-limits/),
// so they live in the manifest rather than in any SDK: a handler written in
// either language declares the same figure its host reads, and a host that has
// never heard of a handler still limits it honestly.

// DefaultMaxBytes is the reference budget: what the glTF handler takes inside
// a 5 s timeout. A handler with no figure of its own gets this; a host with no
// setting of its own scales by it.
const DefaultMaxBytes = 32 * 1024 * 1024

// limitsTable is the manifest's [limits]: handler id → its figure. A figure
// that is not a positive whole number of bytes is ignored, as a host ignores a
// FORGEHUB_HANDLER_MAX_BYTES it cannot read — a wrong figure must never
// shrink a handler to zero.
type limitsTable struct {
	Limits map[string]struct {
		// int64, not uint64: BurntSushi wraps a negative figure into a
		// uint64 rather than refusing it, and −4 must read as malformed,
		// not as a number near 2^64.
		MaxBytes *int64 `toml:"max-bytes"`
	} `toml:"limits"`
}

// ManifestMaxBytes reads one handler's figure out of a source manifest, 0 when
// the manifest gives it none (the host then uses its own budget) and for a
// manifest that declares no [limits] at all. Unknown handlers, unknown keys
// and malformed figures are ignored rather than errors: the manifest is read
// over the network by hosts that must keep working when a figure is mistyped.
//
//	toml := string(manifestBytes) // the fetched manifest.toml
//	limit := fhr.ManifestMaxBytes(toml, "ply")
//	if limit == 0 { limit = budget } // the host's own scaling
func ManifestMaxBytes(manifestTOML, handlerID string) uint64 {
	if handlerID == "" {
		return 0
	}
	var t limitsTable
	if _, err := toml.Decode(manifestTOML, &t); err != nil {
		return 0
	}
	e, ok := t.Limits[handlerID]
	if !ok || e.MaxBytes == nil || *e.MaxBytes <= 0 {
		return 0
	}
	return uint64(*e.MaxBytes)
}

// ScaleMaxBytes scales one handler's manifest figure to a host's own budget:
// at half the reference budget every handler gets half its figure, and a
// handler with no figure gets the budget itself. A budget that is not a
// positive number of bytes leaves the figure alone — the same rule a host
// applies to its FORGEHUB_HANDLER_MAX_BYTES.
//
//	forgeHub:
//	  limit := fhr.ScaleMaxBytes(fhr.ManifestMaxBytes(manifest, id), budget)
func ScaleMaxBytes(figure, budget uint64) uint64 {
	if budget == 0 || budget > DefaultMaxBytes {
		return figure
	}
	return figure * budget / DefaultMaxBytes
}
