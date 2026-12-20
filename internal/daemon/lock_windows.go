//go:build windows

package daemon

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

var procLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileFailImmediately = 0x1
	lockfileExclusiveLock   = 0x2
	errorLockViolation      = syscall.Errno(33)
	errorIOPending          = syscall.Errno(997)

	// Byte-range locks on Windows are mandatory: another handle cannot read the locked
	// range. The lock file holds a few bytes of text that RecordedPort and LockedError
	// read, so the locked byte lies at offset 1<<40, far past any content. Locking beyond
	// the end of a file is allowed.
	lockOffsetHigh = 1 << 8 // 1<<40 as the high dword of the offset
)

// tryLock takes an exclusive, fail-immediately LockFileEx lock on one byte of f far past
// its content. held is true when another process holds it. The lock goes when the handle
// is closed or the process exits.
func tryLock(f *os.File) (held bool, err error) {
	ov := syscall.Overlapped{OffsetHigh: lockOffsetHigh}
	r, _, e := procLockFileEx.Call(
		f.Fd(),
		lockfileExclusiveLock|lockfileFailImmediately,
		0, 1, 0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r != 0 {
		return false, nil
	}
	var errno syscall.Errno
	if errors.As(e, &errno) && (errno == errorLockViolation || errno == errorIOPending) {
		return true, nil
	}
	return false, e
}
