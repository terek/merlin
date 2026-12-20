// Package fsx holds the file-system helpers whose behaviour differs by OS: Rename, Open and
// ReadFile, for state files that one goroutine or process replaces while others read them.
//
// On POSIX systems they are os.Rename, os.Open and os.ReadFile. Windows needs more: Go's
// os.Open shares a file for reading and writing but not for deletion (FILE_SHARE_DELETE), and
// a plain rename cannot replace a file that is open without it. There Rename replaces with
// POSIX semantics (as os.Root.Rename does) and Open shares for deletion (as os.Root.Open does),
// so a replace and a read never block each other. Both still retry briefly on a sharing
// violation or access denied, which a handle held by an antivirus scanner or another program
// can cause.
package fsx
