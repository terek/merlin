package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/terek/merlin/internal/fixtures"
)

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
)

// skipWindows skips a test that cannot run on Windows yet; why names the reason or the bead.
func skipWindows(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip(why)
	}
}

// exeSuffix is the extension of an executable on this OS.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// binary builds the explorer binary once for the tests that need a real process.
func binary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "explorer-bin")
		if err != nil {
			buildErr = err
			return
		}
		binPath = filepath.Join(dir, "merlin"+exeSuffix())
		out, err := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix()), "build", "-o", binPath, ".").CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binPath
}

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type serveProc struct {
	cmd    *exec.Cmd
	stderr *bytes.Buffer
	port   int
}

// startServe runs `merlin serve` with temp directories and waits for /healthz.
func startServe(t *testing.T, home, cfg string, extra ...string) *serveProc {
	t.Helper()
	return startServeEnv(t, nil, home, cfg, extra...)
}

// startServeEnv is startServe with more environment variables (KEY=value) for the daemon.
func startServeEnv(t *testing.T, env []string, home, cfg string, extra ...string) *serveProc {
	t.Helper()
	port := freePort(t)
	args := append([]string{"serve", "--port", fmt.Sprint(port)}, extra...)
	cmd := exec.Command(binary(t), args...)
	cmd.Env = isolatedEnv(t, append([]string{"MERLIN_HOME=" + home, "CLAUDE_CONFIG_DIR=" + cfg}, env...)...)
	p := &serveProc{cmd: cmd, stderr: &bytes.Buffer{}, port: port}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
		if err == nil {
			resp.Body.Close()
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("serve did not come up:\n%s", p.stderr)
	return nil
}

func (p *serveProc) terminate(t *testing.T) int {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Windows has no SIGTERM to send to another process. The process is killed, so
		// the clean-shutdown half of these tests is not covered there yet.
		t.Log("windows: no SIGTERM; killing serve instead of asking it to stop")
		p.cmd.Process.Kill()
		p.cmd.Wait()
		return 0
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			return 0
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		t.Fatal(err)
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not exit after SIGTERM")
	}
	return -1
}

func tmpFiles(root string) (out []string) {
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".tmp") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestServeProcess(t *testing.T) {
	home := t.TempDir()
	cfg := copyTree(t, fixtures.ClaudeDir())
	settings := filepath.Join(cfg, "settings.json")
	p := startServe(t, home, cfg, "--no-hooks")

	// --no-hooks leaves settings.json alone.
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Errorf("--no-hooks touched settings.json: %v", err)
	}

	// A second instance refuses and names the lock.
	second := exec.Command(binary(t), "serve", "--port", fmt.Sprint(freePort(t)), "--no-hooks")
	second.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg)
	out, err := second.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 {
		t.Errorf("second instance: err=%v", err)
	}
	if !strings.Contains(string(out), filepath.Join(home, "merlin.lock")) {
		t.Errorf("second instance did not name the lock:\n%s", out)
	}

	// It indexed the fixtures, and logs to the file.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if b, _ := os.ReadFile(filepath.Join(home, "merlin.log")); strings.Contains(string(b), "rescan:") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no rescan logged:\n%s", p.stderr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code after SIGTERM = %d\n%s", code, p.stderr)
	}
	if tmp := tmpFiles(home); len(tmp) > 0 {
		t.Errorf("temp files left: %v", tmp)
	}
}

// A new install gets no hooks: serve leaves settings.json alone until they are asked for.
func TestServeDoesNotAddHooks(t *testing.T) {
	home := t.TempDir()
	cfg := copyTree(t, fixtures.ClaudeDir())
	p := startServe(t, home, cfg)
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("serve wrote settings.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "claude", "hooks", "notify.sh")); !os.IsNotExist(err) {
		t.Errorf("serve wrote notify.sh: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "merlin.log")); !strings.Contains(string(b), "merlin hooks install") {
		t.Errorf("log does not say how to add the hooks:\n%s", b)
	}
}

// Once hooks are installed, serve keeps them, in the config dir only, pointing at itself.
func TestServeRefreshesInstalledHooks(t *testing.T) {
	skipWindows(t, "hooks are shell scripts (notify.sh): merlin-dsj.6")
	home := t.TempDir()
	cfg := copyTree(t, fixtures.ClaudeDir())
	install := exec.Command(binary(t), "hooks", "install")
	install.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg)
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("hooks install: %v\n%s", err, out)
	}
	script := filepath.Join(home, "claude", "hooks", "notify.sh")
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	p := startServe(t, home, cfg)
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	b, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatalf("settings.json: %v", err)
	}
	if !strings.Contains(string(b), "/claude/hooks/notify.sh") || !strings.Contains(string(b), home) {
		t.Errorf("settings.json lacks the hook for this home:\n%s", b)
	}
	if _, err := os.Stat(script); err != nil {
		t.Errorf("notify.sh was not written again: %v", err)
	}
}

// The home is ~/.merlin, which the earlier Merlin program also used. Its files may still
// be there: serve must leave every one of them as it is, and add nothing of its own beyond
// the per-harness directory, the lock and the log (and config.json, which it only reads).
func TestServeSharesTheHomeWithTheEarlierProgram(t *testing.T) {
	home := t.TempDir()
	earlier := map[string]string{
		"hooks/session-start.sh":   "#!/bin/sh\n# earlier program\n",
		"hooks/session-end.sh":     "#!/bin/sh\n# earlier program\n",
		"sessions/4242.json":       `{"pid":4242}`,
		"projects/demo/tasks.json": `[]`,
		"clerk/state.json":         `{}`,
		"pairings-main.json":       `[]`,
		"keypair-main.json":        `{"k":"placeholder"}`,
		"workspace.json":           `{}`,
		"daemon.lock":              "4242\n",
		".env":                     "PLACEHOLDER=1\n",
	}
	for rel, body := range earlier {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := copyTree(t, fixtures.ClaudeDir())
	// The earlier program's two hook entries, as its setup wrote them.
	earlierHooks := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"~/.merlin/hooks/session-start.sh"}]}],"SessionEnd":[{"hooks":[{"type":"command","command":"~/.merlin/hooks/session-end.sh"}]}]}}`
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(earlierHooks), 0o644); err != nil {
		t.Fatal(err)
	}
	p := startServe(t, home, cfg)
	deadline := time.Now().Add(15 * time.Second)
	for {
		if b, _ := os.ReadFile(filepath.Join(home, "merlin.log")); strings.Contains(string(b), "rescan:") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no rescan logged:\n%s", p.stderr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}

	// The earlier program's entries are not this program's: settings.json is untouched.
	settings, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(settings) != earlierHooks {
		t.Errorf("settings.json changed:\n%s", settings)
	}

	for rel, body := range earlier {
		got, err := os.ReadFile(filepath.Join(home, rel))
		if err != nil || string(got) != body {
			t.Errorf("%s was changed or removed: %q, %v", rel, got, err)
		}
	}
	own := map[string]bool{"claude": true, "merlin.lock": true, "merlin.log": true}
	theirs := map[string]bool{}
	for rel := range earlier {
		theirs[strings.SplitN(rel, "/", 2)[0]] = true
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !own[e.Name()] && !theirs[e.Name()] {
			t.Errorf("serve created %s in the home", e.Name())
		}
	}
	if names, _ := os.ReadDir(filepath.Join(home, "hooks")); len(names) != 2 {
		t.Errorf("the earlier program's hooks directory changed: %v", names)
	}
}

// merlin hooks install codex edits hooks.json in CODEX_HOME only; serve then keeps those
// hooks and adds none for Claude Code; uninstall removes them.
func TestHooksForCodex(t *testing.T) {
	skipWindows(t, "hooks are shell scripts (notify.sh): merlin-dsj.6")
	home := t.TempDir()
	cfg := copyTree(t, fixtures.ClaudeDir())
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	hooksCLI := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(binary(t), append([]string{"hooks"}, args...)...)
		cmd.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg, "CODEX_HOME="+codexHome)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("hooks %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	hooksJSON := filepath.Join(codexHome, "hooks.json")
	script := filepath.Join(home, "codex", "hooks", "notify.sh")

	out := hooksCLI("install", "codex")
	if !strings.Contains(out, "codex: installed 5 hooks in "+hooksJSON) || !strings.Contains(out, "/hooks") {
		t.Errorf("install output:\n%s", out)
	}
	if b, err := os.ReadFile(hooksJSON); err != nil || strings.Count(string(b), "/codex/hooks/notify.sh") != 5 {
		t.Errorf("hooks.json: %v\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("installing for Codex touched settings.json: %v", err)
	}

	out = hooksCLI("status")
	if !strings.Contains(out, "claude (") || !strings.Contains(out, "codex ("+hooksJSON+")") ||
		strings.Count(out, "not trusted yet") != 5 {
		t.Errorf("status output:\n%s", out)
	}

	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	p := startServeEnv(t, []string{"CODEX_HOME=" + codexHome}, home, cfg)
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if _, err := os.Stat(script); err != nil {
		t.Errorf("serve did not write the Codex notify.sh again: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("serve added Claude Code hooks: %v", err)
	}

	out = hooksCLI("uninstall", "codex")
	if !strings.Contains(out, "codex: removed 5 hooks") {
		t.Errorf("uninstall output:\n%s", out)
	}
	if b, _ := os.ReadFile(hooksJSON); strings.Contains(string(b), "notify.sh") {
		t.Errorf("hooks.json still has entries:\n%s", b)
	}
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Errorf("notify.sh left: %v", err)
	}
}

// isolatedEnv is the environment for a merlin subprocess in a test: the caller's variables
// (MERLIN_HOME, CLAUDE_CONFIG_DIR, ...) over a scratch HOME and empty Codex and Pi
// directories, so the subprocess never indexes the real ~/.codex or ~/.pi of the machine.
func isolatedEnv(t *testing.T, kv ...string) []string {
	t.Helper()
	empty := t.TempDir()
	env := withoutEnv(os.Environ(), "PORT")
	env = append(env, "HOME="+empty, "CODEX_HOME="+filepath.Join(empty, "codex"),
		"PI_CODING_AGENT_DIR="+filepath.Join(empty, "pi"), "PI_CODING_AGENT_SESSION_DIR=")
	return append(env, kv...)
}

// withoutEnv drops the named variable, so a developer's PORT never reaches a child.
func withoutEnv(env []string, name string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}
