//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package fhr

// mapFile reads the file whole on platforms where the SDK does not map files
// (Windows, wasip1): the call still skips the base64 and JSON copies.
func mapFile(path string) (Blob, func(), error) { return readWhole(path) }
