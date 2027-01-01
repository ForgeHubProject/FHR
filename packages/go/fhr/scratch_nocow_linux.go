//go:build linux && (amd64 || arm64)

package fhr

import (
	"os"
	"syscall"
	"unsafe"
)

// The inode-flag ioctls (linux/fs.h) for a 64-bit long, and the flag.
const (
	fsIocGetflags = 0x80086601
	fsIocSetflags = 0x40086602
	fsNocowFl     = 0x00800000
)

// noCOW asks the filesystem not to copy the file's blocks on write. On btrfs
// a page written through a shared mapping is otherwise copied and checksummed
// each time it goes to disk, which nearly doubled a large diff's time; a
// scratch file has no use for either. It must be set while the file is empty.
// Where the filesystem has no such flag, the ioctl fails and nothing changes.
func noCOW(f *os.File) {
	var flags int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), fsIocGetflags, uintptr(unsafe.Pointer(&flags))); e != 0 {
		return
	}
	flags |= fsNocowFl
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), fsIocSetflags, uintptr(unsafe.Pointer(&flags)))
}
