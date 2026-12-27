//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package fhr

import (
	"fmt"
	"os"
	"syscall"
)

// mapFile maps a file into memory rather than reading it, so a multi-gigabyte
// model costs page cache the kernel can drop and read back, not heap. The
// mapping is private and writable: a handler that edits its input in place
// edits its own copy of those pages, never the file.
func mapFile(path string) (Blob, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return readWhole(path)
	}
	size := st.Size()
	if size == 0 {
		return Blob{}, func() {}, nil
	}
	if size != int64(int(size)) {
		return nil, nil, fmt.Errorf("%d bytes is more than this platform can address", size)
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE)
	if err != nil {
		// A filesystem that cannot map files can still be read.
		return readWhole(path)
	}
	return b, func() { _ = syscall.Munmap(b) }, nil
}
