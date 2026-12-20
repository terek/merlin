package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary act as `merlin` when re-executed.
func TestMain(m *testing.M) {
	if os.Getenv("EXPLORER_TEST_AS_CLI") == "1" {
		// Go on Windows takes the local zone from the registry and ignores TZ; the snapshot
		// tests name the zone they were written in. This is the test child only: the
		// program itself does not read TZ.
		if tz := os.Getenv("TZ"); tz != "" {
			if loc, err := time.LoadLocation(tz); err == nil {
				time.Local = loc
			}
		}
		os.Exit(dispatch(os.Args[1:]))
	}
	// Tests that pass on their own environment must never reach the real ~/.codex: every
	// child inherits an empty Codex home unless a test names one.
	dir, err := os.MkdirTemp("", "merlin-codex-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("CODEX_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func runCLI(t *testing.T, home, stdin string, args ...string) (stdout, stderr string, code int, took time.Duration) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = isolatedEnv(t, "EXPLORER_TEST_AS_CLI=1", "MERLIN_HOME="+home, "CLAUDE_CONFIG_DIR="+t.TempDir())
	cmd.Stdin = strings.NewReader(stdin)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	start := time.Now()
	err := cmd.Run()
	took = time.Since(start)
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return o.String(), e.String(), code, took
}

func writePort(t *testing.T, home string, port int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"port":`+strconv.Itoa(port)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHookCommand(t *testing.T) {
	home := t.TempDir()
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	writePort(t, home, port)

	out, errs, code, _ := runCLI(t, home, `{"hook_event_name":"SessionStart","session_id":"s"}`, "hook")
	if out != "" || errs != "" || code != 0 || got != `{"hook_event_name":"SessionStart","session_id":"s"}` {
		t.Errorf("deliver: out=%q err=%q code=%d got=%q", out, errs, code, got)
	}
	got = ""
	out, errs, code, _ = runCLI(t, home, "garbage", "hook")
	if out != "" || errs != "" || code != 0 || got != "" {
		t.Errorf("garbage: out=%q err=%q code=%d got=%q", out, errs, code, got)
	}
	srv.Close()

	out, errs, code, _ = runCLI(t, home, `{}`, "hook")
	if out != "" || errs != "" || code != 0 {
		t.Errorf("no daemon: out=%q err=%q code=%d", out, errs, code)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(time.Second) }))
	defer slow.Close()
	u, _ = url.Parse(slow.URL)
	port, _ = strconv.Atoi(u.Port())
	writePort(t, home, port)
	out, errs, code, took := runCLI(t, home, `{}`, "hook")
	if out != "" || errs != "" || code != 0 {
		t.Errorf("slow: out=%q err=%q code=%d", out, errs, code)
	}
	// Process start-up alone can take a second under -race, so compare against
	// a run that does no network I/O rather than against an absolute bound.
	_, _, _, startup := runCLI(t, home, "", "version")
	if took > startup+700*time.Millisecond {
		t.Errorf("slow daemon: took %v (start-up alone %v)", took, startup)
	}
}

// Run directly by the harness (no wrapper script on Windows), merlin hook and merlin hook
// codex print nothing and exit 0 on every path: odd arguments and flags, unreadable or
// absurd configuration, a missing home, no stdin, bad stdin, no daemon.
func TestHookCommandIsSilentAndExitsZeroOnEveryPath(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badConfig := t.TempDir()
	if err := os.WriteFile(filepath.Join(badConfig, "config.json"), []byte(`{"port": "nope", "prices": 3`), 0o600); err != nil {
		t.Fatal(err)
	}
	hugePort := t.TempDir()
	writePortValue := func(home, v string) {
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"port":`+v+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writePortValue(hugePort, "99999999")
	negPort := t.TempDir()
	writePortValue(negPort, "-5")

	events := []string{`{"hook_event_name":"Stop"}`, "", "not json", "\x00\xff\xfe", `{"a":` + strings.Repeat("[", 5000)}
	argv := [][]string{
		{"hook"}, {"hook", "codex"}, {"hook", "claude"}, {"hook", "--bogus"}, {"hook", "-h"}, {"hook", "--help"},
		{"hook", "codex", "extra", "--flag=1"}, {"hook", ""}, {"hook", "%00", "&", "'"},
	}
	homes := map[string]string{
		"empty": t.TempDir(), "not a directory": notADir, "missing": filepath.Join(t.TempDir(), "gone", "deeper"),
		"bad config": badConfig, "huge port": hugePort, "negative port": negPort,
	}
	for name, home := range homes {
		for i, args := range argv {
			stdin := events[i%len(events)]
			out, errs, code, _ := runCLI(t, home, stdin, args...)
			if out != "" || errs != "" || code != 0 {
				t.Errorf("home %s, args %q, stdin %q: out=%q err=%q code=%d", name, args, stdin, out, errs, code)
			}
		}
	}

	// No stdin at all (the null device), and a stdin that is closed.
	for _, closeStdin := range []bool{false, true} {
		cmd := exec.Command(os.Args[0], "hook", "codex")
		cmd.Env = isolatedEnv(t, "EXPLORER_TEST_AS_CLI=1", "MERLIN_HOME="+t.TempDir())
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		if closeStdin {
			pr, pw, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			pw.Close()
			cmd.Stdin = pr
			defer pr.Close()
		}
		if err := cmd.Run(); err != nil || o.Len() != 0 || e.Len() != 0 {
			t.Errorf("closeStdin=%v: err=%v out=%q err=%q", closeStdin, err, o.String(), e.String())
		}
	}
}

// merlin hook codex tells the daemon which harness the event is from.
func TestHookCodexNamesTheHarness(t *testing.T) {
	home := t.TempDir()
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- r.URL.Query().Get("harness") + "|" + string(b)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	writePort(t, home, port)
	out, errs, code, _ := runCLI(t, home, `{"hook_event_name":"Stop"}`, "hook", "codex")
	if out != "" || errs != "" || code != 0 {
		t.Fatalf("out=%q err=%q code=%d", out, errs, code)
	}
	if v := <-got; v != `codex|{"hook_event_name":"Stop"}` {
		t.Errorf("daemon got %q", v)
	}
}
