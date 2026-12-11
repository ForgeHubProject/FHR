package main

import "github.com/forgehubproject/fhr/packages/go/fhr"

// The subprocess protocol (native builds) and the fhr-wasm-1 module (wasip1)
// both come from fhr.Run, so they run this exact Handler.
func main() {
	fhr.Run(&Handler{}, fhr.Info{
		ID:           "stl",
		Formats:      []string{".stl"},
		Capabilities: &fhr.Capabilities{SemanticCompare: true},
	})
}
