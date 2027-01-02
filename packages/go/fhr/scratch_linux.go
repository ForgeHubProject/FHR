package fhr

import (
	"os"
	"syscall"
)

// inRAM says whether dir is on a filesystem held in memory (tmpfs, ramfs).
func inRAM(dir string) bool {
	const tmpfsMagic, ramfsMagic = 0x01021994, 0x858458f6
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return true // unknown: not worth a file
	}
	t := uint32(st.Type) // int32 on 32-bit systems
	return t == tmpfsMagic || t == ramfsMagic
}

// reserve allocates the file's blocks, so a full disk refuses now.
func reserve(f *os.File, n int64) error {
	if err := syscall.Fallocate(int(f.Fd()), 0, 0, n); err != syscall.EOPNOTSUPP {
		return err
	}
	return f.Truncate(n) // a filesystem that cannot allocate ahead
}
