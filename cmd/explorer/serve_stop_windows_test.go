//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	ctrlBreakEvent        = 1
)

// prepareStoppable puts serve in a process group of its own. Only a process started that way
// can be sent CTRL_BREAK_EVENT without the test binary itself receiving it too.
func prepareStoppable(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// requestStop sends CTRL_BREAK_EVENT to serve's process group; Go delivers it to the program
// as os.Interrupt, the signal serve shuts down on. It needs the test process to have a
// console, which a developer's terminal and a CI step both give it.
func requestStop(p *os.Process) error {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")
	r, _, err := proc.Call(ctrlBreakEvent, uintptr(p.Pid))
	if r == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent(CTRL_BREAK_EVENT, %d): %w", p.Pid, err)
	}
	return nil
}
