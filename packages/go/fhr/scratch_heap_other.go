//go:build !(linux)

package fhr

// scratchHeadroomOS is unknown off Linux: macOS has no /proc, and no portable
// way to read a memory budget; the BSDs and Windows likewise. The file is
// kept, as before.
func scratchHeadroomOS() headroom { return headroom{} }
