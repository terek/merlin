package daemon_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/terek/merlin/internal/daemon"
)

func TestLockHomeSecondHolderRefused(t *testing.T) {
	home := t.TempDir()
	f, err := daemon.LockHome(home)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Another handle in the same process is a different open file description, so it is
	// refused the way a second process would be.
	_, err = daemon.LockHome(home)
	var le *daemon.LockedError
	if !errors.As(err, &le) {
		t.Fatalf("second LockHome = %v, want *LockedError", err)
	}
	if le.PID != os.Getpid() {
		t.Errorf("LockedError.PID = %d, want %d", le.PID, os.Getpid())
	}
	if le.Path != filepath.Join(home, "merlin.lock") {
		t.Errorf("LockedError.Path = %q", le.Path)
	}
}

func TestRecordedPortWhileLocked(t *testing.T) {
	home := t.TempDir()
	f, err := daemon.LockHome(home)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, ok := daemon.RecordedPort(home); ok {
		t.Error("RecordedPort has a port before the daemon bound one")
	}
	// What the daemon writes once it is bound: "<pid>\n<port>\n".
	if _, err := f.WriteAt([]byte("1234\n4567\n"), 0); err != nil {
		t.Fatal(err)
	}
	if p, ok := daemon.RecordedPort(home); !ok || p != 4567 {
		t.Errorf("RecordedPort = %d, %v, want 4567, true", p, ok)
	}
	// The pid in a refusal is read while the lock is held too.
	if _, err := daemon.LockHome(home); err == nil {
		t.Error("LockHome succeeded while held")
	} else if le := (*daemon.LockedError)(nil); !errors.As(err, &le) || le.PID != 1234 {
		t.Errorf("LockHome = %v, want a LockedError naming pid 1234", err)
	}
}

func TestLockReleased(t *testing.T) {
	home := t.TempDir()
	f, err := daemon.LockHome(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	g, err := daemon.LockHome(home)
	if err != nil {
		t.Fatalf("LockHome after release: %v", err)
	}
	g.Close()
}
