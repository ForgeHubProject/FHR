//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package fhr

import (
	"os"
	"syscall"
)

// mapScratch maps n bytes of a deleted scratch file, or returns nil. The file
// goes where temporary files go, unless that is held in RAM (a tmpfs /tmp):
// pages there have no disk to go to, so they are no better than heap. Then it
// goes in the user's cache directory.
func mapScratch(n int) ([]byte, func()) {
	var dirs []string
	if tmp := os.TempDir(); !inRAM(tmp) {
		dirs = append(dirs, tmp)
	}
	// The cache directory is made if it is not there yet (a new account, a
	// container), as any program that keeps a cache would.
	if cache, err := os.UserCacheDir(); err == nil && os.MkdirAll(cache, 0o700) == nil && !inRAM(cache) {
		dirs = append(dirs, cache)
	}
	for _, dir := range dirs {
		if b := mapScratchIn(dir, n); b != nil {
			return b, func() { _ = syscall.Munmap(b) }
		}
	}
	return nil, nil
}

func mapScratchIn(dir string, n int) []byte {
	f, err := os.CreateTemp(dir, ".fhr-scratch-*")
	if err != nil {
		return nil
	}
	defer f.Close()
	// Deleted at once: the mapping keeps the file, and nothing is left behind
	// however the handler ends.
	if err := os.Remove(f.Name()); err != nil {
		return nil
	}
	noCOW(f)
	// Space is reserved before the pages are touched, so a full disk is a
	// refusal here rather than a fault in the middle of writing them.
	if err := reserve(f, int64(n)); err != nil {
		return nil
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil
	}
	return b
}
