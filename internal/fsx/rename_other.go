//go:build !windows

package fsx

import "os"

// Rename is os.Rename: on POSIX systems a rename over a file that is open elsewhere always
// works, the readers keep the old inode.
func Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }
