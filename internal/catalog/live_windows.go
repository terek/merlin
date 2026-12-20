//go:build windows

package catalog

import (
	"errors"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000
	waitTimeout                    = 0x102
)

// ProcessAlive reports whether a process with this pid exists and has not exited. It opens
// the process for waiting and asks whether it is signaled (exited) right now; os.Process.Signal
// cannot do that on Windows. A process that cannot be opened for lack of rights is alive.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	ev, err := syscall.WaitForSingleObject(h, 0)
	if err != nil {
		return false
	}
	return ev == waitTimeout
}
