//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// prepareStoppable is what serve needs before it is started so that requestStop can reach it.
func prepareStoppable(cmd *exec.Cmd) {}

// requestStop asks a started serve to shut down the way a service manager would.
func requestStop(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
