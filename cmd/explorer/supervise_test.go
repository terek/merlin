package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The supervisor of merlin serve on Windows (supervise.go) runs on every OS, so these run
// natively: the children are fake binaries (see testdata/fakemerlin) whose `serve` appends a
// line to $FAKE_LOG and exits with the code their spec asks for.

// newTestSupervisor sets up a supervisor whose installed binary is spec and whose own version
// is 0.6.2, and returns it with the file at dest and the log the children write.
func newTestSupervisor(t *testing.T, spec string, upgraded bool) (s *supervisor, dest, fakeLog string) {
	t.Helper()
	home := cleanEnv(t) // the supervisor's merlin.log goes here
	dest = installed(t, "0.6.2")
	writeFake(t, dest, spec)
	fakeLog = filepath.Join(t.TempDir(), "children.log")
	t.Setenv("FAKE_LOG", fakeLog)
	t.Setenv(upgradedFromEnv, "stale") // must never reach a child as it is
	s = &supervisor{
		home: home, args: []string{"serve", "--port", "7433", "--no-hooks"}, ownVersion: "0.6.2", upgraded: upgraded,
		signals: make(chan os.Signal, 4),
	}
	return s, dest, fakeLog
}

// launches reads what the children logged, one line each.
func launches(t *testing.T, fakeLog string) []string {
	t.Helper()
	b, err := os.ReadFile(fakeLog)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

const serveArgs = "serve --port 7433 --no-hooks"

func TestSupervisorRestartsAfterEachInstall(t *testing.T) {
	s, dest, fakeLog := newTestSupervisor(t, "0.6.3 exit=75", true)
	// Each child "installs" the next release (the test replaces the file after it has exited, as an
	// install does) and asks to be restarted; the last one just ends.
	next := map[int]string{2: "0.6.4 exit=75", 3: "0.6.5 exit=0"}
	s.beforeLaunch = func(n int) {
		if spec, ok := next[n]; ok {
			writeFake(t, dest, spec)
		}
	}
	if code := s.run(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	want := []string{
		"spec=0.6.3 args=" + serveArgs + " from=0.6.2 supervised=1", // the version this process was
		"spec=0.6.4 args=" + serveArgs + " from=0.6.3 supervised=1", // what the first child reported
		"spec=0.6.5 args=" + serveArgs + " from=0.6.4 supervised=1",
	}
	if got := launches(t, fakeLog); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("launches:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b := contents(t, filepath.Join(s.home, "merlin.log")); !strings.Contains(b, "starting "+dest+" 0.6.4") {
		t.Errorf("merlin.log:\n%s", b)
	}
}

func TestSupervisorPlainRestartClearsTheMarker(t *testing.T) {
	// The binary was not installed by this process: no marker for the first child. A child
	// that restarts without having installed passes none on either, whatever the environment
	// of the supervisor holds.
	s, dest, fakeLog := newTestSupervisor(t, "0.6.3 exit=76", false)
	s.beforeLaunch = func(n int) {
		if n == 2 {
			writeFake(t, dest, "0.6.3 exit=75 more") // the same version, a different file
		}
		if n == 3 {
			writeFake(t, dest, "0.6.3 exit=76 more")
		}
		if n == 4 {
			writeFake(t, dest, "0.6.3 exit=0")
		}
	}
	if code := s.run(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	want := []string{
		"spec=0.6.3 args=" + serveArgs + " from= supervised=1",
		"spec=0.6.3 args=" + serveArgs + " from= supervised=1",      // plain restart: the marker is cleared
		"spec=0.6.3 args=" + serveArgs + " from=0.6.3 supervised=1", // an install by that child: its version
		"spec=0.6.3 args=" + serveArgs + " from= supervised=1",      // and plain again
	}
	if got := launches(t, fakeLog); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("launches:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestSupervisorExitsWithTheChildsCode(t *testing.T) {
	for _, code := range []int{1, 3, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			s, _, fakeLog := newTestSupervisor(t, fmt.Sprintf("0.6.3 exit=%d", code), true)
			if got := s.run(); got != code {
				t.Errorf("exit code %d, want %d", got, code)
			}
			if got := launches(t, fakeLog); len(got) != 1 {
				t.Errorf("launches: %v", got)
			}
		})
	}
}

func TestSupervisorWhenTheChildCannotStart(t *testing.T) {
	s, dest, fakeLog := newTestSupervisor(t, "0.6.3", true)
	if err := os.WriteFile(dest+".tmp", []byte("not a program"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dest+".tmp", dest); err != nil {
		t.Fatal(err)
	}
	if code := s.run(); code != 1 {
		t.Errorf("exit code %d", code)
	}
	if got := launches(t, fakeLog); len(got) != 0 {
		t.Errorf("launches: %v", got)
	}
	if b := contents(t, filepath.Join(s.home, "merlin.log")); !strings.Contains(b, "cannot start "+dest) {
		t.Errorf("merlin.log:\n%s", b)
	}
}

// syncBuffer is a bytes.Buffer a test can read while a child writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// waitLaunches waits until n children have logged.
func waitLaunches(t *testing.T, fakeLog string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(launches(t, fakeLog)) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d children logged, want %d", len(launches(t, fakeLog)), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Ctrl+C and closing the window reach the supervisor and the child alike: the supervisor
// outlives the signal and ends only when the child has, with its code.
func TestSupervisorOutlivesAnInterruptAndExitsWithTheChild(t *testing.T) {
	for _, tc := range []struct {
		spec string
		want int
	}{
		{"0.6.3 hold exit=0", 0},
		{"0.6.3 hold exit=3", 3},
		{"0.6.3 hold exit=76", 0}, // asked to restart as it was interrupted: stops
		{"0.6.3 hold exit=75", 0},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			s, _, fakeLog := newTestSupervisor(t, tc.spec, true)
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			s.stdin = r
			done := make(chan int, 1)
			go func() { done <- s.run() }()
			waitLaunches(t, fakeLog, 1)
			s.signals <- os.Interrupt
			s.signals <- os.Interrupt
			select {
			case code := <-done:
				t.Fatalf("the supervisor exited (%d) while its child ran", code)
			case <-time.After(300 * time.Millisecond):
			}
			w.Close() // the child ends
			select {
			case code := <-done:
				if code != tc.want {
					t.Errorf("exit code %d, want %d", code, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the supervisor did not exit after its child")
			}
			if got := launches(t, fakeLog); len(got) != 1 {
				t.Errorf("launches: %v", got)
			}
		})
	}
}

// restartSelf on Windows: a supervised child exits with a restart code; anything else supervises.
func TestRestartSelfOnWindows(t *testing.T) {
	home := cleanEnv(t)
	real := installed(t, "0.6.2")
	asWindows(t)
	calls := captureExec(t)

	t.Setenv(supervisedEnv, "1")
	for upgraded, want := range map[bool]exitStatus{true: exitRestartUpgraded, false: exitRestartPlain} {
		var st exitStatus
		if err := restartSelf(home, upgraded); !errors.As(err, &st) || st != want {
			t.Errorf("restartSelf(%v) = %v, want exit status %d", upgraded, err, want)
		}
	}

	// Not supervised: this process becomes the supervisor of the installed binary.
	os.Unsetenv(supervisedEnv)
	fakeLog := filepath.Join(t.TempDir(), "children.log")
	t.Setenv("FAKE_LOG", fakeLog)
	setVar(t, &os.Args, []string{"merlin", "serve", "--port", "7433"})
	writeFake(t, real, "0.6.3 exit=3")
	var st exitStatus
	if err := restartSelf(home, true); !errors.As(err, &st) || st != 3 {
		t.Fatalf("restartSelf = %v, want the child's exit status 3", err)
	}
	if got := launches(t, fakeLog); len(got) != 1 || got[0] != "spec=0.6.3 args=serve --port 7433 from=0.6.2 supervised=1" {
		t.Errorf("launches: %v", got)
	}
	if len(*calls) != 0 {
		t.Errorf("exec was called: %v", *calls)
	}
}

// rollbackOnWindows sets up a failing 0.6.3 that follows an upgrade from 0.6.2, and the
// previous binaries named by prevs (file name -> version); the failing one is running.
func rollbackOnWindows(t *testing.T, prevs map[string]string) (home, real string, running *waiter) {
	t.Helper()
	home = cleanEnv(t)
	real = installed(t, "0.6.3")
	asWindows(t)
	for name, v := range prevs {
		writeFake(t, filepath.Join(filepath.Dir(real), name), v)
	}
	t.Setenv(upgradedFromEnv, "0.6.2")
	t.Setenv(supervisedEnv, "1")
	running = startWaiting(t, real)
	return home, real, running
}

func TestRollbackOnWindowsMovesTheRunningBinaryAside(t *testing.T) {
	home, real, running := rollbackOnWindows(t, map[string]string{prevName: "0.6.2"})
	calls := captureExec(t)

	err := rollback(home, errors.New("cannot listen"))
	var st exitStatus
	if !errors.As(err, &st) || st != exitRestartPlain {
		t.Fatalf("rollback = %v, want exit status %d", err, exitRestartPlain)
	}
	if got := reports(t, real); got != "merlin 0.6.2" {
		t.Errorf("the installed binary says %q", got)
	}
	var kept []string
	for _, p := range prevFiles(real) {
		kept = append(kept, reports(t, p))
	}
	if len(kept) != 1 || kept[0] != "merlin 0.6.3" {
		t.Errorf("the failed binary is not kept aside, previous binaries: %v", kept)
	}
	if bad := loadBad(home); len(bad) != 1 || bad[0] != "0.6.3" {
		t.Errorf("upgrade.json lists %v", bad)
	}
	if b := contents(t, filepath.Join(home, "merlin.log")); !strings.Contains(b, "rolled back 0.6.3 (cannot listen)") {
		t.Errorf("merlin.log:\n%s", b)
	}
	if len(*calls) != 0 {
		t.Errorf("exec was called: %v", *calls)
	}
	running.stop(t)
}

// While the old supervisor still runs from .merlin.prev, the binary to go back to is the one
// that reports the version this one was upgraded from, wherever it was put.
func TestRollbackOnWindowsFindsThePreviousBinaryByVersion(t *testing.T) {
	home, real, running := rollbackOnWindows(t, map[string]string{prevName: "0.6.0", prevName + ".1": "0.6.2", prevName + ".2": "0.6.1"})
	if err := rollback(home, errors.New("x")); !errors.Is(err, exitStatus(exitRestartPlain)) {
		t.Fatalf("rollback = %v", err)
	}
	if got := reports(t, real); got != "merlin 0.6.2" {
		t.Errorf("the installed binary says %q", got)
	}
	var kept []string
	for _, p := range prevFiles(real) {
		kept = append(kept, reports(t, p))
	}
	for _, want := range []string{"merlin 0.6.0", "merlin 0.6.1", "merlin 0.6.3"} {
		if !contains(kept, want) {
			t.Errorf("%s is gone, previous binaries: %v", want, kept)
		}
	}
	if len(kept) != 3 {
		t.Errorf("previous binaries: %v", kept)
	}
	running.stop(t)
}

func TestRollbackOnWindowsNeedsASupervisor(t *testing.T) {
	home, real, running := rollbackOnWindows(t, map[string]string{prevName: "0.6.2"})
	os.Unsetenv(supervisedEnv)
	if err := rollback(home, errors.New("x")); !errors.Is(err, errNotSupervised) {
		t.Errorf("rollback = %v", err)
	}
	if got := reports(t, real); got != "merlin 0.6.3" {
		t.Errorf("the installed binary was touched: %q", got)
	}
	if bad := loadBad(home); len(bad) != 0 {
		t.Errorf("upgrade.json lists %v", bad)
	}
	running.stop(t)
}
