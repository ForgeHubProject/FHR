package fhr

// headroom is a memory budget: how many more bytes this handler could use
// without the machine turning to swap, or a cgroup limit killing it. ok is
// false when nothing could be read, in which case the budget is unknown rather
// than zero — an unknown budget is not a reason to hand out heap.
type headroom struct {
	bytes int64
	ok    bool
}

// scratchHeadroom is what the handler can really use: the smaller of the
// machine's available memory and its cgroup headroom. Where neither can be
// read (macOS has no /proc, wasip1 has neither) the budget is unknown and the
// file is kept.
//
// On Linux this reads /proc/meminfo and the cgroup files. Both are injected
// through readFile so tests can feed fake ones.
var scratchHeadroom = scratchHeadroomOS

// takeScratchHeap decides whether n bytes of scratch should be plain heap
// rather than a mapped file. It is the whole decision, so tests drive it
// without /proc or a cgroup.
//
// Heap is taken only when n is at most half of what is left after the bytes
// scratch has already handed out. The half is the margin: memory free when a
// call starts can be taken by something else before the call ends, and heap
// that no longer fits can only go to swap, whereas a mapped file has a disk to
// go to. So the closer the fit, the more the file is worth.
func takeScratchHeap(n int64, room headroom, handedOut int64) bool {
	if !room.ok || n <= 0 {
		return false
	}
	left := room.bytes - handedOut
	if left <= 0 {
		return false
	}
	// n <= left/2, written without 2*n so a huge room cannot overflow it.
	return n <= left/2
}

// lessHeadroom is the smaller of two budgets. An unknown one defers to the
// known one: a source that could not be read places no limit of its own, and
// the other figure still says something.
func lessHeadroom(a, b headroom) headroom {
	switch {
	case !a.ok:
		return b
	case !b.ok:
		return a
	case a.bytes < b.bytes:
		return a
	default:
		return b
	}
}
