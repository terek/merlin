//go:build windows

package main

// execBinary does not exist on Windows: a process cannot replace itself there, and merlin
// serve does not restart itself (merlin-dsj.11). restartSelf and rollback refuse before they
// get here; this only keeps the seam, and syscall.Exec out of the build.
var execBinary = func(string, []string, []string) error { return errNoRestart }
