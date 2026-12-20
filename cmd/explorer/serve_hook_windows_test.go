//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// setCmdLine makes cmd run with exactly this command line, with no escaping of Go's own.
func setCmdLine(cmd *exec.Cmd, line string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
}
