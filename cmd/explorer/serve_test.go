package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	prepareStoppable(cmd)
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
	if err := requestStop(p.cmd.Process); err != nil {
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
		t.Fatal("serve did not exit after the stop request")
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
// With sh wrappers (macOS, Linux) the wrapper is written again; on Windows, where the entry
// names merlin.exe itself, an entry that names it at another place is updated in place.
func TestServeRefreshesInstalledHooks(t *testing.T) {
	home := t.TempDir()
	cfg := copyTree(t, fixtures.ClaudeDir())
	install := exec.Command(binary(t), "hooks", "install")
	install.Env = isolatedEnv(t, "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+cfg)
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("hooks install: %v\n%s", err, out)
	}
	settings := filepath.Join(cfg, "settings.json")
	script := filepath.Join(home, "claude", "hooks", "notify.sh")
	moved := displaceHooks(t, settings, script)
	p := startServe(t, home, cfg)
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	entries := hookEntries(t, settings)
	if len(entries) != 5 {
		t.Fatalf("settings.json has hooks for %d events, want 5:\n%s", len(entries), readFile(t, settings))
	}
	if runtime.GOOS == "windows" {
		for ev, hs := range entries {
			if len(hs) != 1 || !sameFile(hs[0].Command, binary(t)) || !slices.Equal(hs[0].Args, []string{"hook"}) {
				t.Errorf("%s: %+v does not run %s in exec form", ev, hs, binary(t))
			}
		}
		if b := readFile(t, settings); strings.Contains(b, "notify.sh") || strings.Contains(b, moved) ||
			strings.Contains(b, strings.ReplaceAll(moved, `\`, `\\`)) {
			t.Errorf("settings.json still names the old place:\n%s", b)
		}
		if _, err := os.Stat(script); !os.IsNotExist(err) {
			t.Errorf("serve wrote notify.sh: %v", err)
		}
		return
	}
	if b := readFile(t, settings); !strings.Contains(b, "/claude/hooks/notify.sh") || !strings.Contains(b, home) {
		t.Errorf("settings.json lacks the hook for this home:\n%s", b)
	}
	if _, err := os.Stat(script); err != nil {
		t.Errorf("notify.sh was not written again: %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// hookEntry is one command hook as a harness reads it from its hooks file.
type hookEntry struct {
	Command        string   `json:"command"`
	CommandWindows string   `json:"commandWindows"`
	Args           []string `json:"args"`
}

// hookEntries lists the command hooks of a hooks file by event.
func hookEntries(t *testing.T, path string) map[string][]hookEntry {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []hookEntry `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string][]hookEntry{}
	for ev, groups := range doc.Hooks {
		for _, g := range groups {
			out[ev] = append(out[ev], g.Hooks...)
		}
	}
	return out
}

// sameFile reports whether the two paths are one file.
func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// programOf is the program a Codex command line starts with: bare, or & 'path' in
// PowerShell's form (single quotes doubled inside).
func programOf(line string) string {
	line = strings.TrimSpace(line)
	if rest, ok := strings.CutPrefix(line, "& '"); ok {
		var b strings.Builder
		for i := 0; i < len(rest); i++ {
			if rest[i] == '\'' {
				if i+1 < len(rest) && rest[i+1] == '\'' {
					i++
				} else {
					break
				}
			}
			b.WriteByte(rest[i])
		}
		return b.String()
	}
	prog, _, _ := strings.Cut(line, " ")
	return prog
}

// displaceHooks breaks the installed hooks the way the platform's form can break: with sh
// wrappers by deleting the wrapper, and on Windows by pointing the entries at a merlin.exe
// in another folder, as after the binary moved. It returns that other path (unescaped).
func displaceHooks(t *testing.T, hooksFile, script string) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Remove(script); err != nil {
			t.Fatal(err)
		}
		return ""
	}
	moved := filepath.Join(t.TempDir(), "old-place", "merlin.exe")
	esc := func(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }
	doc := readFile(t, hooksFile)
	if !strings.Contains(doc, esc(binary(t))) {
		t.Fatalf("the entries do not name %s:\n%s", binary(t), doc)
	}
	doc = strings.ReplaceAll(doc, esc(binary(t)), esc(moved))
	if err := os.WriteFile(hooksFile, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return moved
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
	entries := hookEntries(t, hooksJSON)
	if len(entries) != 5 {
		t.Errorf("hooks.json has hooks for %d events, want 5:\n%s", len(entries), readFile(t, hooksJSON))
	}
	for ev, hs := range entries {
		if len(hs) != 1 {
			t.Errorf("%s: %+v", ev, hs)
			continue
		}
		if runtime.GOOS == "windows" {
			// The entry runs merlin.exe itself, in "command" and "commandWindows" alike.
			if hs[0].Command != hs[0].CommandWindows || !sameFile(programOf(hs[0].Command), binary(t)) ||
				!strings.HasSuffix(hs[0].Command, " hook codex") {
				t.Errorf("%s: %+v", ev, hs[0])
			}
		} else if filepath.ToSlash(hs[0].Command) != filepath.ToSlash(script) {
			t.Errorf("%s: %+v", ev, hs[0])
		}
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("installing for Codex touched settings.json: %v", err)
	}

	out = hooksCLI("status")
	if !strings.Contains(out, "claude (") || !strings.Contains(out, "codex ("+hooksJSON+")") ||
		strings.Count(out, "not trusted yet") != 5 {
		t.Errorf("status output:\n%s", out)
	}

	moved := displaceHooks(t, hooksJSON, script)
	p := startServeEnv(t, []string{"CODEX_HOME=" + codexHome}, home, cfg)
	if code := p.terminate(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if runtime.GOOS == "windows" {
		for ev, hs := range hookEntries(t, hooksJSON) {
			if len(hs) != 1 || !sameFile(programOf(hs[0].Command), binary(t)) || hs[0].Command != hs[0].CommandWindows {
				t.Errorf("serve did not bring the Codex entry for %s up to date: %+v (it was moved to %s)", ev, hs, moved)
			}
		}
	} else if _, err := os.Stat(script); err != nil {
		t.Errorf("serve did not write the Codex notify.sh again: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("serve added Claude Code hooks: %v", err)
	}

	out = hooksCLI("uninstall", "codex")
	if !strings.Contains(out, "codex: removed 5 hooks") {
		t.Errorf("uninstall output:\n%s", out)
	}
	if b := readFile(t, hooksJSON); strings.Contains(b, "notify.sh") || strings.Contains(b, "merlin") ||
		len(hookEntries(t, hooksJSON)) != 0 {
		t.Errorf("hooks.json still has entries:\n%s", b)
	}
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Errorf("notify.sh left: %v", err)
	}
}

// hookRuns lists the commands that run a hook entry the way its harness does. Claude Code
// spawns an entry with "args" directly and gives a plain command to a shell. Codex (rust-v0.179.0)
// runs the line in the session's shell, which on Windows is PowerShell:
// powershell -NoProfile -Command "<line>\nif ($?) { exit 0 }\nif ($LASTEXITCODE) { exit $LASTEXITCODE }\nexit 1",
// with cmd.exe /C "<line>" as the fallback, which can only run a line that is not in
// PowerShell's & 'path' form. Each command is returned with a name.
func hookRuns(t *testing.T, harness string, entry hookEntry) map[string]*exec.Cmd {
	t.Helper()
	runs := map[string]*exec.Cmd{}
	switch {
	case len(entry.Args) > 0:
		runs["exec"] = exec.Command(entry.Command, entry.Args...)
	case runtime.GOOS != "windows":
		runs["sh"] = exec.Command("/bin/sh", "-c", entry.Command)
	default:
		line := entry.CommandWindows
		if line == "" {
			line = entry.Command
		}
		script := line + "\nif ($?) { exit 0 }\nif ($LASTEXITCODE) { exit $LASTEXITCODE }\nexit 1"
		for _, ps := range []string{"powershell.exe", "pwsh.exe"} {
			if path, err := exec.LookPath(ps); err == nil {
				runs[ps] = exec.Command(path, "-NoProfile", "-Command", script)
			} else if ps == "powershell.exe" {
				t.Fatalf("no powershell.exe: %v", err)
			}
		}
		if !strings.HasPrefix(line, "&") {
			cmd := exec.Command("cmd.exe")
			setCmdLine(cmd, `cmd.exe /C "`+line+`"`)
			runs["cmd.exe"] = cmd
		}
	}
	return runs
}

// The installed hook command, run as the harness runs it from the file, delivers the event
// to the daemon, prints nothing and exits 0, from a merlin in a plain directory and from
// one whose directory has a space and an apostrophe in its name.
func TestInstalledHookCommandDeliversTheEvent(t *testing.T) {
	for _, harness := range []string{claudeHarness, "codex"} {
		for _, c := range []struct{ name, dirName string }{{"plain", "plain"}, {"quirky", "John O'Brien & Co"}} {
			dirName := c.dirName
			t.Run(harness+"/"+c.name, func(t *testing.T) {
				home := t.TempDir()
				cfg := copyTree(t, fixtures.ClaudeDir())
				codexHome := t.TempDir()
				env := []string{"MERLIN_HOME=" + home, "CLAUDE_CONFIG_DIR=" + cfg, "CODEX_HOME=" + codexHome}

				// The binary the hooks name is this copy, in a directory of that name.
				dir := filepath.Join(t.TempDir(), dirName)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				exe := filepath.Join(dir, "merlin"+exeSuffix())
				if err := os.WriteFile(exe, []byte(readFile(t, binary(t))), 0o755); err != nil {
					t.Fatal(err)
				}
				install := exec.Command(exe, "hooks", "install", harness)
				install.Env = isolatedEnv(t, env...)
				if out, err := install.CombinedOutput(); err != nil {
					t.Fatalf("hooks install: %v\n%s", err, out)
				}
				file := filepath.Join(cfg, "settings.json")
				if harness == "codex" {
					file = filepath.Join(codexHome, "hooks.json")
				}
				entries := hookEntries(t, file)["Stop"]
				if len(entries) != 1 {
					t.Fatalf("Stop entries: %+v\n%s", entries, readFile(t, file))
				}
				entry := entries[0]

				type delivery struct{ query, body string }
				got := make(chan delivery, 8)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, _ := io.ReadAll(r.Body)
					select {
					case got <- delivery{r.URL.Query().Get("harness"), string(b)}:
					default:
					}
				}))
				defer srv.Close()
				u, _ := url.Parse(srv.URL)
				port, _ := strconv.Atoi(u.Port())
				writePort(t, home, port)

				const event = `{"hook_event_name":"Stop","session_id":"s"}`
				want := delivery{"", event}
				if harness == "codex" {
					want.query = "codex"
				}
				runs := hookRuns(t, harness, entry)
				if len(runs) == 0 {
					t.Fatal("no way to run the entry")
				}
				for name, cmd := range runs {
					cmd.Env = isolatedEnv(t, env...)
					cmd.Stdin = strings.NewReader(event)
					var o, e bytes.Buffer
					cmd.Stdout, cmd.Stderr = &o, &e
					if err := cmd.Run(); err != nil || o.Len() != 0 || e.Len() != 0 {
						t.Errorf("%s running %+v: err=%v out=%q err=%q", name, entry, err, o.String(), e.String())
						continue
					}
					select {
					case d := <-got:
						if d != want {
							t.Errorf("%s: daemon got %+v, want %+v", name, d, want)
						}
					case <-time.After(5 * time.Second):
						t.Errorf("%s: the event did not reach the daemon (command %+v)", name, entry)
					}
				}
			})
		}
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
