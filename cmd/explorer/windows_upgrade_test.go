package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	"github.com/terek/merlin/internal/server"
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
		if windows && !strings.Contains(out.String(), "once merlin serve is restarted: press Ctrl+C") {
			t.Errorf("no word on restarting serve:\n%s", out.String())
		}
		if !windows && strings.Contains(out.String(), "Ctrl+C") {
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

// Where merlin serve cannot restart itself: no install, no prefetch, no watch for a new
// binary, no restart, and a UI that is told what to run.
func TestServeOnWindowsNeverUpgradesOrRestarts(t *testing.T) {
	home := quietEnv(t) // auto-upgrade is on in config.json
	t.Setenv("MERLIN_AUTO_UPGRADE", "1")
	real := installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	calls := captureExec(t)
	au := newAutoUpgrader(home, false)
	var l logs
	for range 3 {
		if au.run(context.Background(), l.logf) {
			t.Fatal("run installed a release")
		}
	}
	prefetches.Wait()
	if rel.downloads != 0 || au.wasInstalled() || reports(t, real) != "merlin 0.6.2" {
		t.Errorf("downloads %d, installed %v", rel.downloads, au.wasInstalled())
	}
	if len(prevFiles(real)) != 0 || len(nextFiles(t, real)) != 0 {
		t.Errorf("files appeared: %v %v", prevFiles(real), nextFiles(t, real))
	}
	if l.count("not available on Windows yet") != 1 || l.count("auto-upgrade: off") != 1 {
		t.Errorf("want the reason once, log:\n%s", l.text())
	}
	if l.count("update: merlin 0.6.3 is available") != 1 || !strings.Contains(l.text(), "then restart merlin serve") {
		t.Errorf("the release is not reported, log:\n%s", l.text())
	}
	u := au.update()
	if u.Version != "0.6.3" || u.State != stateManual || !strings.Contains(u.Reason, "merlin upgrade") || !strings.Contains(u.Reason, "Ctrl+C") {
		t.Errorf("update = %+v", u)
	}
	if err := au.installNow(context.Background(), "0.6.3"); !errors.Is(err, server.ErrConflict) {
		t.Errorf("installNow = %v, want a conflict", err)
	}
	// A different binary on disk is not a reason to restart.
	writeFake(t, real, "0.7.0")
	if au.binaryChanged() {
		t.Error("binaryChanged on Windows")
	}
	if err := restartSelf(home, true); !errors.Is(err, errNoRestart) {
		t.Errorf("restartSelf = %v", err)
	}
	if err := rollback(home, errors.New("x")); !errors.Is(err, errNoRestart) {
		t.Errorf("rollback = %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("exec was called: %v", *calls)
	}

	// The daemon is wired without the binary watch, and the API has no install route.
	var opts daemon.Options
	wireUpgrades(&opts, au, time.Hour)
	if opts.Upgrade == nil || opts.BinaryChanged != nil {
		t.Errorf("Upgrade set %v, BinaryChanged set %v", opts.Upgrade != nil, opts.BinaryChanged != nil)
	}
	if installHook(au, func() { t.Error("restart") }) != nil {
		t.Error("an install hook on Windows")
	}
}

// Where it can restart itself, nothing of that changes.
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
	if u := au.update(); u.State == stateManual {
		t.Errorf("update = %+v", u)
	}
}

func TestAutoupgradeOnWindows(t *testing.T) {
	for _, pol := range []config.UpgradePolicy{config.UpgradeOn, config.UpgradePatch} {
		t.Run(string(pol), func(t *testing.T) {
			home := cleanEnv(t)
			installed(t, "0.6.2")
			asWindows(t)
			rel := &fakeRelease{latest: "0.6.3"}
			rel.start(t)
			code, out, errw := runSet(t, home, pol)
			if code == 0 || out != "" || !strings.Contains(errw, "not available on Windows yet") {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errw)
			}
			if _, err := os.Stat(filepath.Join(home, config.FileName)); err == nil {
				t.Error("the config was written")
			}
			if rel.downloads != 0 || rel.checks != 0 {
				t.Errorf("looked at the release server: %d checks, %d downloads", rel.checks, rel.downloads)
			}
		})
	}
	// off works, and status says what is so.
	home := cleanEnv(t)
	installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	if code, out, _ := runSet(t, home, config.UpgradeOff); code != 0 || !strings.Contains(out, "Auto-upgrade is off") {
		t.Errorf("off: code %d, %q", code, out)
	}
	os.WriteFile(filepath.Join(home, config.FileName), []byte(`{"autoUpgrade": true}`), 0o644)
	var st bytes.Buffer
	autoupgradeStatus(&st, home)
	if !strings.Contains(st.String(), "auto-upgrade: off (not available on Windows yet") || !strings.Contains(st.String(), "latest:       0.6.3") {
		t.Errorf("status:\n%s", st.String())
	}
}

func TestUpgradeCheckOnWindowsSaysNothingOfAutoUpgrade(t *testing.T) {
	home := quietEnv(t)
	os.WriteFile(filepath.Join(home, config.FileName), []byte(`{"autoUpgrade": "patch"}`), 0o644)
	installed(t, "0.6.2")
	asWindows(t)
	rel := &fakeRelease{latest: "0.6.3"}
	rel.start(t)
	var out bytes.Buffer
	if err := upgrade(&out, true, false, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "auto-upgrade") || !strings.Contains(out.String(), "0.6.3 is available") {
		t.Errorf("output: %s", out.String())
	}
	if msg := undoWarning(home, "0.6.1"); msg != "" {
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

// The real merlin serve on Windows, with auto-upgrade turned on and a newer release waiting:
// it reports the release, downloads nothing, and does not restart.
func TestServeProcessOnWindowsDoesNotUpgrade(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("runs the real serve on Windows only; the logic is covered by TestServeOnWindowsNeverUpgradesOrRestarts")
	}
	bin := versionedBinary(t)
	home := t.TempDir()
	rel := &fakeRelease{latest: "9.9.9"}
	rel.start(t)
	cfg := t.TempDir()
	port := freePort(t)
	cmd := exec.Command(bin, "serve", "--port", fmt.Sprint(port), "--no-hooks")
	cmd.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg, "MERLIN_AUTO_UPGRADE=1", "MERLIN_RELEASES_URL="+releasesURL)
	prepareStoppable(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })

	// The stream tells the UI what to do instead of offering a button.
	var update string
	deadline := time.Now().Add(20 * time.Second)
	for update == "" && time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/events", port))
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		sc := bufio.NewScanner(resp.Body)
		go func() { time.Sleep(3 * time.Second); resp.Body.Close() }()
		next := false
		for sc.Scan() {
			line := sc.Text()
			if next && strings.HasPrefix(line, "data:") {
				update = line
				break
			}
			next = line == "event: update"
		}
		resp.Body.Close()
	}
	if !strings.Contains(update, `"version":"9.9.9"`) || !strings.Contains(update, `"state":"manual"`) {
		t.Fatalf("update event = %q\n%s", update, stderr.String())
	}
	b, _ := os.ReadFile(filepath.Join(home, "merlin.log"))
	if !strings.Contains(string(b), "not available on Windows yet") {
		t.Errorf("no word in the log:\n%s", b)
	}
	if rel.downloads != 0 {
		t.Errorf("downloaded %d times", rel.downloads)
	}
	if p := prevFiles(bin); len(p) != 0 {
		t.Errorf("the binary was swapped: %v", p)
	}
	// A POST to the install route finds none.
	resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/api/upgrade", port), "application/json", strings.NewReader(`{"version":"9.9.9"}`))
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("POST /api/upgrade = %d", resp.StatusCode)
		}
	}
	if code := (&serveProc{cmd: cmd, stderr: &stderr, port: port}).terminate(t); code != 0 {
		t.Errorf("exit code %d\n%s", code, stderr.String())
	}
}
