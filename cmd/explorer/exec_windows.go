//go:build windows

package main

import "errors"

// execBinary does not exist on Windows: a process cannot replace itself there. merlin serve
// restarts through a supervising parent instead (restartOnWindows), and never gets here.
var execBinary = func(string, []string, []string) error { return errors.New("there is no exec on Windows") }
