//go:build !windows

package main

import "syscall"

// execBinary replaces the process; a seam so tests can capture the call.
var execBinary = syscall.Exec
