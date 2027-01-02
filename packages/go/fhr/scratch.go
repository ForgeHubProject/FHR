package fhr

import "sync"

// ScratchMin is the size from which Scratch maps a file rather than using
// the heap. Smaller working data gains nothing from a file. It is a variable so
// tests can exercise the mapping with small data.
var ScratchMin = 64 << 20

// Scratch returns n zeroed bytes for a handler's large working data: the glTF
// built from a multi-gigabyte model, or the GLB written from it. From
// ScratchMin up, the bytes are a shared mapping of a scratch file that is
// deleted as soon as it is made. Under memory pressure the kernel writes those
// pages to disk and reads them back, as it does a mapped input file's, rather
// than the handler being killed for its memory. The disk space is returned
// when the mapping goes, however the process ends. Where no file can be mapped
// (Windows, wasip1, no writable disk), the bytes are heap.
//
// A call's scratch is unmapped once its answer is written; a slice from Scratch
// must not be used after that.
func Scratch(n int) []byte {
	if n < ScratchMin {
		return make([]byte, n)
	}
	if b, release := mapScratch(n); b != nil {
		scratchMu.Lock()
		scratchHeld = append(scratchHeld, release)
		scratchMu.Unlock()
		return b
	}
	return make([]byte, n)
}

var (
	scratchMu   sync.Mutex
	scratchHeld []func()
)

// releaseScratch unmaps every scratch mapping made so far.
func releaseScratch() {
	scratchMu.Lock()
	held := scratchHeld
	scratchHeld = nil
	scratchMu.Unlock()
	for _, release := range held {
		release()
	}
}
