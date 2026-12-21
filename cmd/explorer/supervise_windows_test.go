//go:build windows

package main

import (
	"testing"
	"unsafe"
)

func TestJobStructLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the layout is the 64-bit one")
	}
	if got := unsafe.Sizeof(jobBasicLimitInformation{}); got != 64 {
		t.Errorf("basic = %d, want 64", got)
	}
	if got := unsafe.Sizeof(ioCounters{}); got != 48 {
		t.Errorf("io counters = %d, want 48", got)
	}
	if got := unsafe.Sizeof(jobExtendedLimitInformation{}); got != 144 {
		t.Errorf("extended = %d, want 144", got)
	}
}

func TestChildJobAcceptsAProcess(t *testing.T) {
	j, err := newChildJob()
	if err != nil {
		t.Fatal(err)
	}
	_ = j // adding a live process is covered by scripts/install_test.ps1
}
