package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// How merlin serve restarts into a new version on Windows. Elsewhere it execs the installed
// binary and keeps its PID. Windows has no exec, so after its first upgrade the running
// merlin serve becomes a small supervisor that does nothing but run the daemon as a child, in
// the same console window, and run it again when it asks to be restarted:
//
//   - the first process (not supervised) that needs to restart starts the installed binary as
//     its child, with supervisedEnv set, and waits;
//   - a supervised child never supervises: to restart it exits with exitRestartUpgraded (it
//     installed a new binary) or exitRestartPlain, and the supervisor starts whatever is at
//     the installed path now. So there is never more than a parent and one child;
//   - any other exit of the child is the supervisor's: it exits with the same code.
//
// Nothing here needs a Windows API, so it runs, and is tested, everywhere.

const (
	supervisedEnv = "MERLIN_SUPERVISED" // set for a child of the supervisor

	// The exit codes of a supervised child that wants to be started again. Neither is returned
	// by anything else in merlin (fail is 1, a usage error is 2).
	exitRestartUpgraded = 75 // restart: this process installed a new binary
	exitRestartPlain    = 76 // restart: plain (a binary somebody else installed, or a rollback)
)

// exitStatus is what restartSelf and rollback return on Windows instead of an error: the
// code the process must exit with.
type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }

// errNotSupervised is what rollback returns on Windows in a process that has no supervisor to
// start the restored binary.
var errNotSupervised = errors.New("this process is not supervised, so it cannot restart into the previous binary")

// supervised reports that this process is the child of a supervisor.
func supervised() bool { return os.Getenv(supervisedEnv) != "" }

// restartOnWindows is restartSelf where there is no exec: a supervised child exits with a
// restart code (returned as an exitStatus), and any other process supervises a child itself.
func restartOnWindows(home string, upgraded bool) error {
	if supervised() {
		code := exitRestartPlain
		if upgraded {
			code = exitRestartUpgraded
		}
		logLine(home, "auto-upgrade: restarting: this process exits with %d, its supervisor starts the installed binary (was %s)", code, version)
		return exitStatus(code)
	}
	s := &supervisor{
		home: home, args: os.Args[1:], ownVersion: version, upgraded: upgraded,
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
	}
	return exitStatus(s.run())
}

// supervisor runs merlin serve as a child process and starts it again whenever it asks to be.
type supervisor struct {
	home       string
	args       []string // the arguments of the child: this process's, without the program name
	ownVersion string   // the version of this process, the "from" of the first child
	upgraded   bool     // this process installed the binary the first child runs
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer

	// signals delivers the Ctrl+C and termination requests that the console sends to this
	// process and its child alike. Nil: it catches os.Interrupt and SIGTERM itself.
	signals chan os.Signal
	// beforeLaunch, when set, is called before each launch (n counts from 1), after the
	// previous child has exited; a seam for tests.
	beforeLaunch func(n int)
}

// run supervises until the child exits for any reason but a restart request, and returns the
// code this process must exit with: the child's own.
func (s *supervisor) run() int {
	if s.signals == nil {
		s.signals = make(chan os.Signal, 4)
		signal.Notify(s.signals, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(s.signals)
	}
	from := ""
	if s.upgraded {
		from = s.ownVersion
	}
	was := s.ownVersion // the version of what ran before this launch
	// On Windows the child is put in a job that dies with this process, so killing the
	// supervisor does not leave the daemon running. A safety net: failing is only logged.
	job, jobErr := newChildJob()
	jobWarned := jobErr != nil
	if jobErr != nil {
		logLine(s.home, "auto-upgrade: cannot make a job object, a killed supervisor will leave its child running: %v", jobErr)
	}
	for n := 1; ; n++ {
		dest, err := resolveDest()
		if err != nil {
			logLine(s.home, "auto-upgrade: cannot restart: %v", err)
			return 1
		}
		if s.beforeLaunch != nil {
			s.beforeLaunch(n)
		}
		// Ask the file about to run what version it is: it is what the next restart reports as
		// the version it came from, and nothing is stored in MERLIN_HOME for that.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		launched, err := binaryVersion(ctx, dest)
		cancel()
		if err != nil {
			launched = "unknown" // it is launched all the same; if it cannot start, it rolls back
		}
		cmd := exec.Command(dest, s.args...)
		cmd.Env = envWith(envWith(os.Environ(), upgradedFromEnv, from), supervisedEnv, "1")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = s.stdin, s.stdout, s.stderr
		logLine(s.home, "auto-upgrade: starting %s %s as a child of this process (was %s)", dest, launched, was)
		if err := cmd.Start(); err != nil {
			logLine(s.home, "auto-upgrade: cannot start %s: %v", dest, err)
			return 1
		}
		if jobErr == nil {
			if jerr := job.add(cmd.Process); jerr != nil && !jobWarned {
				jobWarned = true
				logLine(s.home, "auto-upgrade: cannot put the child in the job object, a killed supervisor will leave it running: %v", jerr)
			}
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		interrupted := false
		var waitErr error
	wait:
		for {
			select {
			case waitErr = <-done:
				break wait
			case <-s.signals:
				interrupted = true // the console sent it to the child too; this process waits for it
			}
		}
		code := 0
		if waitErr != nil {
			var ee *exec.ExitError
			if !errors.As(waitErr, &ee) {
				logLine(s.home, "auto-upgrade: waiting for %s: %v", dest, waitErr)
				return 1
			}
			if code = ee.ExitCode(); code < 0 {
				code = 1 // ended by a signal
			}
		}
		switch {
		case code != exitRestartUpgraded && code != exitRestartPlain:
			return code
		case interrupted:
			return 0 // asked to stop while it was restarting: stop, do not start it again
		case code == exitRestartUpgraded:
			from = launched
		default:
			from = ""
		}
		was = launched
	}
}
