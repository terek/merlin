//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// childJob is a Windows job object that kills what is in it when its last handle closes.
// Windows does not end a process's children with it, so without this a supervisor that is
// killed leaves the daemon running, with the installed binary locked. The handle is never
// closed by the program: when the supervisor dies, however it dies, the system closes it.
type childJob struct{ h syscall.Handle }

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
)

// The 64-bit layouts (amd64 and arm64 alike), field by field as winnt.h has them.
type ioCounters struct {
	ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
	ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
}

type jobBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	_                       uint32 // padding: MinimumWorkingSetSize is 8-aligned
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	_                       uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobExtendedLimitInformation struct {
	BasicLimitInformation jobBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject    = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJob  = kernel32.NewProc("SetInformationJobObject")
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procAssignProcessToJob = kernel32.NewProc("AssignProcessToJobObject")
	procCloseHandle        = kernel32.NewProc("CloseHandle")
)

func newChildJob() (childJob, error) {
	h, _, err := procCreateJobObject.Call(0, 0)
	if h == 0 {
		return childJob{}, fmt.Errorf("CreateJobObject: %w", err)
	}
	var info jobExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r, _, err := procSetInformationJob.Call(h, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		procCloseHandle.Call(h)
		return childJob{}, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	return childJob{syscall.Handle(h)}, nil
}

// add puts a started child in the job. The job is left open on purpose.
func (j childJob) add(p *os.Process) error {
	if j.h == 0 {
		return fmt.Errorf("no job object")
	}
	ph, _, err := procOpenProcess.Call(processSetQuota|processTerminate, 0, uintptr(p.Pid))
	if ph == 0 {
		return fmt.Errorf("OpenProcess %d: %w", p.Pid, err)
	}
	defer procCloseHandle.Call(ph)
	r, _, err := procAssignProcessToJob.Call(uintptr(j.h), ph)
	if r == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}
