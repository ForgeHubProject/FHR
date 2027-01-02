package main

import "github.com/forgehubproject/fhr/packages/go/fhr"

// STEP is read by a scene.Codec — a parser, no writer — and ReadOnly turns it
// into a handler that diffs, imports and previews but declares no export: a full
// BREP kernel is out of scope, so only the exchange structure (product/assembly
// names and entity counts/types) is exposed. The subprocess protocol and the
// fhr-wasm-1 module both come from fhr.Run.
func main() {
	fhr.Run(Codec.ReadOnly(), Codec.Info())
}
