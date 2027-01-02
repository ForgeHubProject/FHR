//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package fhr

// mapScratch maps nothing where the SDK does not map files (Windows, wasip1):
// Scratch's bytes are heap.
func mapScratch(int) ([]byte, func()) { return nil, nil }
