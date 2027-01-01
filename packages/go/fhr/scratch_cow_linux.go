//go:build linux && !(amd64 || arm64)

package fhr

import "os"

// noCOW does nothing where the ioctl numbers above are not known to hold.
func noCOW(*os.File) {}
