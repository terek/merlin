//go:build !windows

package fsx

import "os"

// Rename is os.Rename: on POSIX systems a rename over a file that is open elsewhere always
// works, the readers keep the old inode.
func Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// Open is os.Open.
func Open(name string) (*os.File, error) { return os.Open(name) }

// ReadFile is os.ReadFile.
func ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
