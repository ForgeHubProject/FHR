//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package fhr

import "os"

// inRAM is false: these systems' temporary directories are on disk by default.
func inRAM(string) bool { return false }

// reserve sizes the file; these systems have no portable way to allocate its
// blocks ahead, so a disk that fills faults while the pages are written, which
// a call answers as an error (debug.SetPanicOnFault).
func reserve(f *os.File, n int64) error { return f.Truncate(n) }

// noCOW does nothing: copy-on-write per file is Linux's btrfs.
func noCOW(*os.File) {}
