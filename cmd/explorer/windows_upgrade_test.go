package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/terek/merlin/internal/config"
	"github.com/terek/merlin/internal/daemon"
)

// Tests of merlin upgrade where a running .exe cannot be overwritten or deleted. The ones that
// start a real process and replace its file run natively, on every OS: on Windows that is the
// thing being proved, elsewhere it shows the same outcome through the other swap. Those that
// call asWindows run the Windows logic on any OS, as far as it does not need Windows.

// waiter is a fake binary running as a process: `<path> wait` prints "ready" and stays until
// its stdin closes.
type waiter struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan error
}

// startWaiting starts the fake binary at path and returns once it runs. Start it after the
// test's directory exists: the cleanup that stops it must run before the directory is removed,
// and Windows cannot delete a running .exe.
func startWaiting(t *testing.T, path string) *waiter {
	t.Helper()
	cmd := exec.Command(path, "wait")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w := &waiter{cmd: cmd, stdin: in, done: make(chan error, 1)}
	go func() { w.done <- cmd.Wait() }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		in.Close()
		select {
		case <-w.done:
		case <-time.After(10 * time.Second):
		}
	})
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(out).ReadString('\n')
		line <- strings.TrimSpace(s)
	}()
	select {
	case s := <-line:
		if s != "ready" {
			t.Fatalf("waiter said %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the fake binary did not start")
	}
	return w
}

// stop lets the process end the way it was asked to and reports how it did.
func (w *waiter) stop(t *testing.T) {
	t.Helper()
	w.stdin.Close()
	select {
	case err := <-w.done:
		w.done <- err // the cleanup waits on it too
		if err != nil {
			t.Errorf("the old binary, still running during the upgrade, ended badly: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the old binary did not stop")
	}
}

// reports runs `<path> version` and returns what it prints.
func reports(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command(path, "version").Output()
	if err != nil {
		t.Fatalf("%s version: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

// prevFiles lists the previous binaries beside dest.
func prevFiles(dest string) []string {
	m, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), prevName+"*"))
	return m
}

// modes runs f natively and, off Windows, as Windows too.
func modes(t *testing.T, f func(t *testing.T, windows bool)) {
	t.Run("native", func(t *testing.T) { f(t, runtime.GOOS == "windows") })
	if runtime.GOOS != "windows" {
		t.Run("as windows", func(t *testing.T) { f(t, true) })
	}
}

func TestUpgradeReplacesARunningBinary(t *testing.T) {
	modes(t, func(t *testing.T, windows bool) {
		real := installed(t, "0.3.0")
		if windows {
			asWindows(t)
		}
		rel := &fakeRelease{latest: "0.9.0"}
		rel.start(t)
		old := startWaiting(t, real)

		var out bytes.Buffer
		if err := upgrade(&out, false, false, ""); err != nil {
			t.Fatal(err)
		}
		if got := reports(t, real); got != "merlin 0.9.0" {
			t.Errorf("installed binary says %q", got)
		}
		if prev := prevFiles(real); len(prev) != 1 || reports(t, prev[0]) != "merlin 0.3.0" {
			t.Errorf("previous binaries: %v", prev)
		}
		if strings.Contains(out.String(), "Ctrl+C") {
			t.Errorf("a restart instruction where serve restarts itself:\n%s", out.String())
		}
		if l := leftovers(t, filepath.Dir(real)); len(l) != 0 {
			t.Errorf("staged files left behind: %v", l)
		}
		old.stop(t) // it kept running on the old file, and exits normally
	})
}

func TestSecondUpgradeWhileTheFirstOldOneStillRuns(t *testing.T) {
	modes(t, func(t *testing.T, windows bool) {
		real := installed(t, "0.3.0")
		if windows {
			asWindows(t)
		}
		rel := &fakeRelease{latest: "0.9.0", extra: []string{"0.9.1", "0.9.2"}}
		rel.start(t)
		first := startWaiting(t, real)
		if err := upgrade(&bytes.Buffer{}, false, false, "0.9.1"); err != nil {
			t.Fatal(err)
		}
		// 0.3.0 still runs, from its previous name. Upgrade again without restarting it.
		if err := upgrade(&bytes.Buffer{}, false, false, "0.9.2"); err != nil {
			t.Fatalf("second upgrade: %v", err)
		}
		if got := reports(t, real); got != "merlin 0.9.2" {
			t.Errorf("installed binary says %q", got)
		}
		var kept []string
		for _, p := range prevFiles(real) {
			kept = append(kept, reports(t, p))
		}
		if !contains(kept, "merlin 0.9.1") {
			t.Errorf("the binary the second upgrade replaced is not kept: %v", kept)
		}
		if runtime.GOOS == "windows" && len(prevFiles(real)) != 2 {
			t.Errorf("the running one cannot be deleted, so two previous binaries are expected: %v", prevFiles(real))
		}
		first.stop(t)
		// Now nothing runs from the older names: the next upgrade sweeps them, and only ours.
		stranger := filepath.Join(filepath.Dir(real), ".merlin.prev-keep")
		os.WriteFile(stranger, []byte("not ours to delete"), 0o644)
		if err := upgrade(&bytes.Buffer{}, false, true, "0.9.0"); err != nil {
			t.Fatalf("third upgrade: %v", err)
		}
		if n := len(prevFiles(real)); n != 2 { // .merlin.prev, and the stranger
			t.Errorf("previous binaries after the sweep: %v", prevFiles(real))
		}
		if _, err := os.Stat(stranger); err != nil {
			t.Errorf("a file that is not ours was removed: %v", err)
		}
	})
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// A rename that fails, wherever it fails, leaves a merlin that works.
func TestFailedSwapLeavesTheOldBinaryWorking(t *testing.T) {
	cases := []struct {
		name    string
		failAt  func(call int, old, new string) error // returns the error to inject for the call (1-based)
		wantErr string
		wantOld bool // the old binary is back at dest
	}{
		{"moving the old one aside fails", func(call int, _, _ string) error {
			if call == 1 {
				return errors.New("sharing violation")
			}
			return nil
		}, "cannot move the current merlin aside", true},
		{"putting the new one in place fails", func(call int, _, _ string) error {
			if call == 2 {
				return errors.New("sharing violation")
			}
			return nil
		}, "the old one is still installed", true},
		{"permission is refused", func(call int, _, _ string) error {
			if call == 1 {
				return fmt.Errorf("rename: %w", os.ErrPermission)
			}
			return nil
		}, "Administrator PowerShell", true},
		{"even putting the old one back fails", func(call int, _, _ string) error {
			if call >= 2 {
				return errors.New("sharing violation")
			}
			return nil
		}, "there is no merlin at", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			real := installed(t, "0.3.0")
			asWindows(t)
			setVar(t, &renameAttempts, 1)
			old := startWaiting(t, real)
			staged := filepath.Join(filepath.Dir(real), ".merlin.upgrade.test.exe")
			writeFake(t, staged, "0.9.0")
			calls := 0
			setVar(t, &renameFile, func(a, b string) error {
				calls++
				if err := tc.failAt(calls, a, b); err != nil {
					return err
				}
				return os.Rename(a, b)
			})
			err := swapBinary(staged, real)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one with %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "sudo") {
				t.Errorf("sudo on Windows: %v", err)
			}
			if tc.wantOld {
				if got := reports(t, real); got != "merlin 0.3.0" {
					t.Errorf("the installed binary says %q", got)
				}
				if p := prevFiles(real); len(p) != 0 {
					t.Errorf("previous binaries left after a rollback: %v", p)
				}
			} else {
				prev := filepath.Join(filepath.Dir(real), prevName)
				if _, e := os.Stat(real); e == nil {
					t.Errorf("something is at %s", real)
				}
				for _, want := range []string{real, prev, installCommandWindows} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the error does not name %s:\n%v", want, err)
					}
				}
				if got := reports(t, prev); got != "merlin 0.3.0" {
					t.Errorf("the old binary at %s says %q", prev, got)
				}
			}
			old.stop(t)
		})
	}
}

// The failure the lead can see on Windows without any injection: the staged file is gone.
func TestSwapWithAMissingStagedFileRestoresTheRunningBinary(t *testing.T) {
	real := installed(t, "0.3.0")
	asWindows(t)
	old := startWaiting(t, real)
	err := swapBinary(filepath.Join(filepath.Dir(real), ".merlin.upgrade.missing.exe"), real)
	if err == nil || !strings.Contains(err.Error(), "the old one is still installed") {
		t.Fatalf("err = %v", err)
	}
	if got := reports(t, real); got != "merlin 0.3.0" {
		t.Errorf("installed binary says %q", got)
	}
	old.stop(t)
}

func TestSwapPicksAnotherPreviousNameWhenTheUsualOneIsTaken(t *testing.T) {
	real := installed(t, "0.3.0")
	asWindows(t)
	dir := filepath.Dir(real)
	// A directory stands in for a previous binary that cannot be removed: sweeping skips it.
	if err := os.Mkdir(filepath.Join(dir, prevName), 0o755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(dir, ".merlin.upgrade.test.exe")
	writeFake(t, staged, "0.9.0")
	if err := swapBinary(staged, real); err != nil {
		t.Fatal(err)
	}
	if got := reports(t, filepath.Join(dir, prevName+".1")); got != "merlin 0.3.0" {
		t.Errorf("%s.1 says %q", prevName, got)
	}
	if got := reports(t, real); got != "merlin 0.9.0" {
		t.Errorf("installed binary says %q", got)
	}
}

func TestPrevPattern(t *testing.T) {
	for name, want := range map[string]bool{
		".merlin.prev": true, ".merlin.prev.1": true, ".merlin.prev.42": true,
		".merlin.prev.": false, ".merlin.prev-1": false, ".merlin.prev.1.exe": false, ".merlin.prevx": false,
		"merlin.prev": false, ".merlin.next-0.6.3": false, "merlin.exe": false, ".merlin.prev.a": false,
		"merlin.exe.old-6832": true, "merlin.exe.old-": false, "merlin.exe.old-1.txt": false, "merlin.exe.old": false,
	} {
		if got := prevPattern.MatchString(name); got != want {
			t.Errorf("prevPattern(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestReleaseTargetsAndAssets(t *testing.T) {
	for _, c := range []struct {
		os, arch, target, asset string
	}{
		{"windows", "amd64", "windows-x64", "merlin-windows-x64.exe"},
		{"windows", "arm64", "windows-arm64", "merlin-windows-arm64.exe"},
		{"darwin", "arm64", "darwin-arm64", "merlin-darwin-arm64"},
		{"linux", "amd64", "linux-x64", "merlin-linux-x64"},
	} {
		setVar(t, &hostOS, c.os)
		setVar(t, &hostArch, c.arch)
		got, err := releaseTarget()
		if err != nil || got != c.target || assetName(got) != c.asset {
			t.Errorf("%s/%s: target %q (%v), asset %q; want %q, %q", c.os, c.arch, got, err, assetName(got), c.target, c.asset)
		}
	}
	for _, c := range [][2]string{{"windows", "386"}, {"plan9", "amd64"}, {"freebsd", "amd64"}} {
		setVar(t, &hostOS, c[0])
		setVar(t, &hostArch, c[1])
		if _, err := releaseTarget(); err == nil || !strings.Contains(err.Error(), "no release for "+c[0]+"/"+c[1]) {
			t.Errorf("%v: err = %v", c, err)
		}
	}
}

// A staged file must be named .exe on Windows, and is run to check its version first.
func TestUpgradeOnWindowsStagesAnExe(t *testing.T) {
	real := installed(t, "0.3.0")
	asWindows(t)
	rel := &fakeRelease{latest: "0.9.0"}
	rel.start(t) // serves merlin-windows-<arch>.exe
	ctx := context.Background()
	staged, err := stageRelease(ctx, real, "0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(staged, ".exe") || reports(t, staged) != "merlin 0.9.0" {
		t.Errorf("staged %s", staged)
	}
}

func TestWindowsHints(t *testing.T) {
	setVar(t, &hostOS, "windows")
	msg := cannotWrite(`C:\Program Files\merlin`, `C:\Program Files\merlin\merlin.exe`)
	for _, want := range []string{`cannot write to C:\Program Files\merlin`, "Administrator", "irm https://merlin.dev/install.ps1 | iex"} {
		if !strings.Contains(msg, want) {
			t.Errorf("hint lacks %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "sudo") || strings.Contains(msg, "install.sh") {
		t.Errorf("hint for Windows names sudo or the bash installer: %s", msg)
	}
	if got := installerCommand("0.6.1"); !strings.Contains(got, `$env:MERLIN_VERSION = "0.6.1"`) || !strings.Contains(got, "install.ps1") {
		t.Errorf("pinned installer = %s", got)
	}
	setVar(t, &hostOS, "linux")
	if got := cannotWrite("/opt/m", "/opt/m/merlin"); got != "cannot write to /opt/m; run: sudo /opt/m/merlin upgrade" {
		t.Errorf("posix hint changed: %s", got)
	}
	if got := installerCommand("0.6.1"); got != "MERLIN_VERSION=0.6.1 "+installCommand {
		t.Errorf("posix pinned installer = %s", got)
	}
}

// On Windows merlin serve installs releases and restarts like anywhere else: the periodic
// check installs, the binary watch and the install button exist, and a supervised child
// restarts by exit code.
func TestServeOnWindowsUpgradesAndRestarts(t *testing.T) {
	home := quietEnv(t) // auto-upgrade is on in config.json
	real := installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	calls := captureExec(t)
	au := newAutoUpgrader(home, false)
	var l logs
	old := startWaiting(t, real) // the running merlin serve: its file is moved aside, not replaced
	if !au.run(context.Background(), l.logf) || !au.wasInstalled() {
		t.Fatalf("run did not install, log:\n%s", l.text())
	}
	if got := reports(t, real); got != "merlin 0.6.3" {
		t.Errorf("installed binary says %q", got)
	}
	if prev := prevFiles(real); len(prev) != 1 || reports(t, prev[0]) != "merlin 0.6.2" {
		t.Errorf("previous binaries: %v", prev)
	}
	if strings.Contains(l.text(), "not available") || l.count("auto-upgrade: installed 0.6.3") != 1 {
		t.Errorf("log:\n%s", l.text())
	}
	old.stop(t)

	// A binary replaced from another terminal restarts serve.
	if !au.binaryChanged() {
		t.Error("binaryChanged is false for a new binary on Windows")
	}
	writeFake(t, real, "0.7.0")
	if !au.binaryChanged() {
		t.Error("binaryChanged is false for another new binary")
	}

	// The daemon is wired with the binary watch, and the API has the install route.
	var opts daemon.Options
	wireUpgrades(&opts, au, time.Hour)
	if opts.Upgrade == nil || opts.BinaryChanged == nil {
		t.Errorf("Upgrade set %v, BinaryChanged set %v", opts.Upgrade != nil, opts.BinaryChanged != nil)
	}
	if installHook(au, func() {}) == nil {
		t.Error("no install hook on Windows")
	}
	if u := au.update(); u.State != "" {
		t.Errorf("update = %+v", u)
	}

	// Restarting is the supervisor's business, not an exec.
	t.Setenv(supervisedEnv, "1")
	var st exitStatus
	if err := restartSelf(home, au.wasInstalled()); !errors.As(err, &st) || st != exitRestartUpgraded {
		t.Errorf("restartSelf = %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("exec was called: %v", *calls)
	}
}

// A release found on Windows is downloaded ahead of time and the install button installs it.
func TestWebInstallOnWindows(t *testing.T) {
	home := cleanEnv(t) // auto-upgrade off: the release is reported
	real := installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	au := newAutoUpgrader(home, false)
	var l logs
	au.run(context.Background(), l.logf)
	prefetches.Wait()
	if u := au.update(); u.Version != "0.6.3" || u.State != stateReady {
		t.Fatalf("update = %+v, log:\n%s", u, l.text())
	}
	if err := au.installNow(context.Background(), "0.6.3"); err != nil {
		t.Fatal(err)
	}
	if got := reports(t, real); got != "merlin 0.6.3" || !au.wasInstalled() {
		t.Errorf("installed binary says %q", got)
	}
}

// Where it can restart itself on another system, nothing of that changes.
func TestServeElsewhereStillWiresUpgrades(t *testing.T) {
	home := quietEnv(t)
	installed(t, "0.6.2")
	setVar(t, &hostOS, "linux")
	au := newAutoUpgrader(home, false)
	var opts daemon.Options
	wireUpgrades(&opts, au, time.Hour)
	if opts.Upgrade == nil || opts.BinaryChanged == nil {
		t.Error("upgrade hooks are missing")
	}
	if installHook(au, func() {}) == nil {
		t.Error("no install hook")
	}
}

func TestAutoupgradeOnWindows(t *testing.T) {
	for _, pol := range []config.UpgradePolicy{config.UpgradeOn, config.UpgradePatch} {
		t.Run(string(pol), func(t *testing.T) {
			home := cleanEnv(t)
			real := installed(t, "0.6.2")
			asWindows(t)
			rel := &fakeRelease{latest: "0.6.3"}
			rel.start(t)
			code, out, errw := runSet(t, home, pol)
			if code != 0 || errw != "" || strings.Contains(out, "not available") {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errw)
			}
			if c, _ := config.Load(home); c.AutoUpgrade != pol {
				t.Errorf("config = %+v", c)
			}
			if got := reports(t, real); got != "merlin 0.6.3" {
				t.Errorf("installed binary says %q", got)
			}
			if !strings.Contains(out, "A running merlin serve switches to a new binary within a minute") {
				t.Errorf("stdout %q", out)
			}
		})
	}
	// status says what is so.
	home := cleanEnv(t)
	installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	os.WriteFile(filepath.Join(home, config.FileName), []byte(`{"autoUpgrade": true}`), 0o644)
	var st bytes.Buffer
	autoupgradeStatus(&st, home)
	if !strings.Contains(st.String(), "auto-upgrade: on (autoUpgrade in config.json)") || !strings.Contains(st.String(), "latest:       0.6.3") {
		t.Errorf("status:\n%s", st.String())
	}
}

func TestUpgradeCheckOnWindowsReportsAutoUpgrade(t *testing.T) {
	home := quietEnv(t)
	os.WriteFile(filepath.Join(home, config.FileName), []byte(`{"autoUpgrade": "patch"}`), 0o644)
	installed(t, "0.6.2")
	t.Setenv("MERLIN_HOME", home)
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	var out bytes.Buffer
	if err := upgrade(&out, true, false, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "auto-upgrade is set to patch releases of 0.6") || !strings.Contains(out.String(), "0.6.3 is available") {
		t.Errorf("output: %s", out.String())
	}
	if msg := undoWarning(home, "0.6.2"); !strings.Contains(msg, "merlin serve will replace it with") {
		t.Errorf("undoWarning = %q", msg)
	}
}

// versionedBinary builds merlin itself, with a version, once: serve checks for releases only
// when it has one.
var (
	versionedOnce sync.Once
	versionedPath string
	versionedErr  error
)

func versionedBinary(t *testing.T) string {
	t.Helper()
	versionedOnce.Do(func() {
		dir, err := os.MkdirTemp("", "merlin-versioned")
		if err != nil {
			versionedErr = err
			return
		}
		versionedPath = filepath.Join(dir, "merlin"+exeSuffix())
		goTool := filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix())
		if out, err := exec.Command(goTool, "build", "-ldflags", "-X main.version=0.1.0", "-o", versionedPath, ".").CombinedOutput(); err != nil {
			versionedErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if versionedErr != nil {
		t.Fatal(versionedErr)
	}
	return versionedPath
}

// The real merlin serve as the child of a supervisor, started with the marker an upgrade leaves,
// and failing to start (its port is taken): it puts the previous binary back, over its own
// running file, and on Windows exits with the code that makes the supervisor start that one.
func TestServeProcessRollsBackAfterAFailedStart(t *testing.T) {
	src := versionedBinary(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "merlin"+exeSuffix())
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, b, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFake(t, filepath.Join(dir, prevName), "0.0.9 exit=0")
	home := t.TempDir()
	cfg := t.TempDir()
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	fakeLog := filepath.Join(t.TempDir(), "children.log")
	cmd := exec.Command(bin, "serve", "--port", fmt.Sprint(taken.Addr().(*net.TCPAddr).Port), "--no-hooks")
	cmd.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg, "MERLIN_AUTO_UPGRADE=0",
		upgradedFromEnv+"=0.0.9", supervisedEnv+"=1", "FAKE_LOG="+fakeLog)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	// Windows: the supervisor is to start the restored binary, so this process exits with the
	// code that says so. Elsewhere it execs it, and the fake serves and ends.
	want := 0
	if runtime.GOOS == "windows" {
		want = exitRestartPlain
	}
	if code != want {
		t.Errorf("exit code %d, want %d\n%s", code, want, stderr.String())
	}
	if got := reports(t, bin); got != "merlin 0.0.9" {
		t.Errorf("the installed binary says %q\n%s", got, stderr.String())
	}
	if bad := loadBad(home); len(bad) != 1 || bad[0] != "0.1.0" {
		t.Errorf("upgrade.json lists %v", bad)
	}
	if runtime.GOOS != "windows" {
		if got := launches(t, fakeLog); len(got) != 1 || !strings.Contains(got[0], "from= ") {
			t.Errorf("the restored binary ran as %v", got)
		}
	}
}
