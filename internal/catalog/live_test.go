package catalog

import (
	"io"
	"os"
	"os/exec"
	"testing"
)

// TestProcessAliveHelper is the child of TestProcessAliveChild: it runs only when re-executed
// by it, and lives until its stdin closes.
func TestProcessAliveHelper(t *testing.T) {
	if os.Getenv("MERLIN_TEST_ALIVE_HELPER") != "1" {
		t.Skip("child process of TestProcessAliveChild")
	}
	io.Copy(io.Discard, os.Stdin)
}

func TestProcessAliveChild(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessAliveHelper$")
	cmd.Env = append(os.Environ(), "MERLIN_TEST_ALIVE_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if !ProcessAlive(pid) {
		t.Errorf("ProcessAlive(%d) = false for a running child", pid)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if ProcessAlive(pid) {
		t.Errorf("ProcessAlive(%d) = true for a child that has exited", pid)
	}
	if !ProcessAlive(os.Getpid()) {
		t.Error("ProcessAlive(self) = false")
	}
}
