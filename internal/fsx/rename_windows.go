//go:build windows

package fsx

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Rename is os.Rename with a bounded retry. Go opens files with FILE_SHARE_READ and
// FILE_SHARE_WRITE but not FILE_SHARE_DELETE, and os.Rename is MoveFileEx with
// MOVEFILE_REPLACE_EXISTING, which fails with ERROR_ACCESS_DENIED or
// ERROR_SHARING_VIOLATION while any handle (ours, another goroutine's or an antivirus
// scanner's) is open on the destination. Those handles are short lived, so the call is
// retried for about two seconds before the last error is returned.
func Rename(oldpath, newpath string) error {
	var err error
	delay := time.Millisecond
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err = os.Rename(oldpath, newpath); err == nil || !retryable(err) {
			return err
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
		if delay < 50*time.Millisecond {
			delay *= 2
		}
	}
}

func retryable(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, syscall.Errno(32)) || // ERROR_SHARING_VIOLATION
		errors.Is(err, syscall.Errno(33)) // ERROR_LOCK_VIOLATION
}
