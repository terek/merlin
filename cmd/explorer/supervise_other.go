//go:build !windows

package main

import "os"

// childJob is what ties a child's life to the supervisor's on Windows. Elsewhere there is
// nothing to do: a supervisor never runs there outside tests.
type childJob struct{}

func newChildJob() (childJob, error) { return childJob{}, nil }

func (childJob) add(*os.Process) error { return nil }
