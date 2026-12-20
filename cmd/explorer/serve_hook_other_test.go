//go:build !windows

package main

import "os/exec"

// setCmdLine is only called on Windows.
func setCmdLine(cmd *exec.Cmd, line string) { panic("setCmdLine: Windows only") }
