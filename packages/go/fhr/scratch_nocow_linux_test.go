//go:build linux && (amd64 || arm64)

package fhr

import (
	"os"
	"syscall"
	"testing"
	"unsafe"
)

func TestScratchFilesSkipCopyOnWriteOnBtrfs(t *testing.T) {
	dir := diskDir(t)
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || uint32(st.Type) != 0x9123683e {
		t.Skip("not btrfs")
	}
	f, err := os.CreateTemp(dir, "nocow-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	noCOW(f)
	var flags int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), fsIocGetflags, uintptr(unsafe.Pointer(&flags))); e != 0 || flags&fsNocowFl == 0 {
		t.Fatalf("flags %#x (errno %v): not marked no-copy-on-write", flags, e)
	}
}
