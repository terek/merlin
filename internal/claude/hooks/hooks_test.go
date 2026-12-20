package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/terek/merlin/internal/hookfile"
	"github.com/tidwall/gjson"
)

// Unusual indentation (tabs and 3 spaces mixed), a matcher, timeouts, other
// top-level keys, other hooks on the same events, and no trailing newline.
const fixture = "{\n" +
	"\t\"model\":   \"x\",\n" +
	"   \"hooks\" : {\n" +
	"\t\"SessionStart\": [ {\"hooks\":[{\"type\":\"command\",\"command\":\"~/.merlin/a.sh\",\"timeout\":10}]} ,\n" +
	"\t\t{ \"matcher\": \"startup|resume\", \"hooks\": [ { \"type\": \"command\", \"command\": \"echo hi\" } ] }\n" +
	"\t],\n" +
	"\t\"Stop\": [{\"matcher\":\"\",\"hooks\":[{\"type\":\"command\",\"command\":\"b.sh\",\"timeout\":5}]}],\n" +
	"\t\"PreToolUse\": [\n\t\t{\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"c.sh\"}]}\n\t]\n" +
	"   },\n" +
	"\t\"permissions\": {\"allow\": [\"Bash(ls)\"]}\n" +
	"}"

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// forms are the two entry shapes: the sh wrapper, and the exec form Windows gets. Both run
// on every OS, so the Windows form is tested everywhere.
var forms = []struct {
	name string
	form hookfile.Form
}{{"script", hookfile.FormScript}, {"exec", hookfile.FormExec}}

func eachForm(t *testing.T, run func(t *testing.T, form hookfile.Form)) {
	t.Helper()
	for _, f := range forms {
		t.Run(f.name, func(t *testing.T) { run(t, f.form) })
	}
}

func setup(t *testing.T, settings *string, form hookfile.Form) Config {
	t.Helper()
	root := t.TempDir()
	cfg := Config{
		ClaudeConfigDir: filepath.Join(root, "claude"),
		ExplorerHome:    filepath.Join(root, "explorer"),
		Binary:          filepath.Join(root, "bin", "merlin.exe"),
		Form:            form,
	}
	if err := os.MkdirAll(cfg.ClaudeConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if settings != nil {
		if err := os.WriteFile(cfg.SettingsPath(), []byte(*settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

// entryJSON is the handler Install writes for cfg, as compact JSON.
func entryJSON(cfg Config) string {
	if cfg.Form == hookfile.FormExec {
		return `{"type":"command","command":` + quote(cfg.Binary) + `,"args":["hook"],"timeout":2}`
	}
	return `{"type":"command","command":` + quote(cfg.ScriptPath()) + `,"timeout":2}`
}

// isOurs reports whether handler h is the entry Install writes for cfg.
func isOurs(cfg Config, h gjson.Result) bool {
	if cfg.Form == hookfile.FormExec {
		var args []string
		for _, a := range h.Get("args").Array() {
			args = append(args, a.String())
		}
		return h.Get("command").String() == cfg.Binary && slices.Equal(args, []string{"hook"})
	}
	return h.Get("command").String() == cfg.ScriptPath()
}

// ours counts the entries of cfg's shape in doc, over every event.
func ours(cfg Config, doc string) int {
	n := 0
	gjson.Get(doc, "hooks").ForEach(func(_, groups gjson.Result) bool {
		for _, g := range groups.Array() {
			for _, h := range g.Get("hooks").Array() {
				if isOurs(cfg, h) {
					n++
				}
			}
		}
		return true
	})
	return n
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backups(t *testing.T, cfg Config) []string {
	m, _ := filepath.Glob(cfg.SettingsPath() + ".merlin-backup-*")
	return m
}

func writeBinary(t *testing.T, cfg Config, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(cfg.Binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.Binary, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInstallUninstallRestoresBytes(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		s := fixture
		cfg := setup(t, &s, form)
		res, err := Install(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Events) != len(Events) || res.BackupPath == "" {
			t.Fatalf("result %+v", res)
		}
		installed := read(t, cfg.SettingsPath())
		if !gjson.Valid(installed) {
			t.Fatalf("invalid JSON:\n%s", installed)
		}
		for _, ev := range Events {
			found := false
			for _, g := range gjson.Get(installed, "hooks."+ev).Array() {
				for _, h := range g.Get("hooks").Array() {
					if isOurs(cfg, h) {
						found = true
						if h.Get("type").String() != "command" || h.Get("timeout").Int() != hookTimeoutSeconds {
							t.Errorf("%s: %s", ev, h.Raw)
						}
					}
				}
			}
			if !found {
				t.Errorf("no entry for %s", ev)
			}
		}
		_, statErr := os.Stat(cfg.ScriptPath())
		if form == hookfile.FormExec && statErr == nil {
			t.Error("the exec form wrote notify.sh")
		}
		if form == hookfile.FormScript && statErr != nil {
			t.Errorf("notify.sh not written: %v", statErr)
		}
		if got := read(t, res.BackupPath); got != fixture {
			t.Error("backup differs from original")
		}
		// Everything of the original that is not an added entry is untouched:
		// removing the added entries is the only difference.
		if !strings.Contains(installed, "\t\"model\":   \"x\",\n   \"hooks\" : {\n\t\"SessionStart\": [ {\"hooks\":[{\"type\":\"command\",\"command\":\"~/.merlin/a.sh\",\"timeout\":10}]} ,\n") {
			t.Error("prefix reformatted")
		}
		if !strings.HasSuffix(installed, "\t\"permissions\": {\"allow\": [\"Bash(ls)\"]}\n}") {
			t.Error("suffix / missing trailing newline changed")
		}

		if _, err := Uninstall(cfg); err != nil {
			t.Fatal(err)
		}
		if got := read(t, cfg.SettingsPath()); got != fixture {
			t.Errorf("not restored:\n%q\nwant\n%q", got, fixture)
		}
		if _, err := os.Stat(cfg.ScriptPath()); !os.IsNotExist(err) {
			t.Error("notify.sh not removed")
		}
	})
}

func TestInstallTwiceEqualsOnce(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		s := fixture
		cfg := setup(t, &s, form)
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
		once := read(t, cfg.SettingsPath())
		// The binary is replaced at the same path, as an upgrade does: the entries stay as
		// they were byte for byte (Codex-style trust is kept per entry, and Claude Code
		// has no reason to see a change either).
		writeBinary(t, cfg, "new build")
		res, err := Install(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if res.Changed() || res.BackupPath != "" {
			t.Errorf("second install changed things: %+v", res)
		}
		if read(t, cfg.SettingsPath()) != once {
			t.Error("second install changed the file")
		}
		if n := len(backups(t, cfg)); n != 1 {
			t.Errorf("%d backups, want 1", n)
		}
	})
}

func TestPartialInstallAddsOnlyMissing(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		cfg := setup(t, nil, form)
		partial := `{"hooks":{"Stop":[{"hooks":[` + entryJSON(cfg) + `]}]}}`
		if err := os.WriteFile(cfg.SettingsPath(), []byte(partial), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := Install(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Events) != len(Events)-1 || slices.Contains(res.Events, "Stop") {
			t.Errorf("added %v", res.Events)
		}
		if n := ours(cfg, read(t, cfg.SettingsPath())); n != len(Events) {
			t.Errorf("%d entries, want %d", n, len(Events))
		}
	})
}

func TestMissingFileAndMissingHooksKey(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		cfg := setup(t, nil, form)
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
		if !gjson.Valid(read(t, cfg.SettingsPath())) || len(gjson.Get(read(t, cfg.SettingsPath()), "hooks").Map()) != len(Events) {
			t.Fatalf("bad created file:\n%s", read(t, cfg.SettingsPath()))
		}
		if len(backups(t, cfg)) != 0 {
			t.Error("backup made for a file that did not exist")
		}

		for _, orig := range []string{"{}", "{ }\n", "{\n  \"model\": \"x\"\n}\n", "{\"a\":1}", "{\n  \"hooks\": {\n    \"Stop\": []\n  }\n}"} {
			o := orig
			cfg := setup(t, &o, form)
			if _, err := Install(cfg); err != nil {
				t.Fatalf("%q: %v", orig, err)
			}
			if !gjson.Valid(read(t, cfg.SettingsPath())) {
				t.Fatalf("%q: invalid result", orig)
			}
			if _, err := Uninstall(cfg); err != nil {
				t.Fatal(err)
			}
			got := read(t, cfg.SettingsPath())
			// An already-empty Stop array is indistinguishable from one we created.
			if orig == "{\n  \"hooks\": {\n    \"Stop\": []\n  }\n}" {
				continue
			}
			if got != orig {
				t.Errorf("%q restored as %q", orig, got)
			}
		}
	})
}

func TestUninstallLeavesForeignAndMixedGroups(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		cfg := setup(t, nil, form)
		mixed := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"keep.sh"},` + entryJSON(cfg) + `]}]}}`
		if err := os.WriteFile(cfg.SettingsPath(), []byte(mixed), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Uninstall(cfg); err != nil {
			t.Fatal(err)
		}
		want := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"keep.sh"}]}]}}`
		if got := read(t, cfg.SettingsPath()); got != want {
			t.Errorf("got %s", got)
		}
	})
}

func TestInvalidSettingsRefused(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		for _, bad := range []string{"{not json", "[]", `{"hooks": []}`, `{"hooks": {"Stop": {}}}`} {
			b := bad
			cfg := setup(t, &b, form)
			if _, err := Install(cfg); err == nil {
				t.Errorf("%q: expected error", bad)
			}
			if read(t, cfg.SettingsPath()) != bad {
				t.Errorf("%q: file modified", bad)
			}
			if len(backups(t, cfg)) != 0 {
				t.Errorf("%q: backup written", bad)
			}
		}
	})
}

func TestStatus(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		s := fixture
		cfg := setup(t, &s, form)
		sts, err := Status(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range sts {
			if st.State != Missing {
				t.Errorf("%s: %s", st.Event, st.State)
			}
		}
		// Binary absent: installed entries point at a missing binary.
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
		sts, _ = Status(cfg)
		for _, st := range sts {
			if st.State != MissingBinary {
				t.Errorf("%s: %s", st.Event, st.State)
			}
			if form == hookfile.FormExec && st.Detail != cfg.Binary {
				t.Errorf("%s: detail %q, want the binary", st.Event, st.Detail)
			}
		}
		// A directory named merlin.exe is not a program.
		if err := os.MkdirAll(cfg.Binary, 0o755); err != nil {
			t.Fatal(err)
		}
		if sts, _ = Status(cfg); sts[0].State != MissingBinary {
			t.Errorf("directory: %s", sts[0].State)
		}
		if err := os.Remove(cfg.Binary); err != nil {
			t.Fatal(err)
		}
		writeBinary(t, cfg, "#!/bin/sh\n")
		sts, _ = Status(cfg)
		for _, st := range sts {
			if st.State != Installed {
				t.Errorf("%s: %s %s", st.Event, st.State, st.Detail)
			}
		}
	})
}

// Entries in the exec form hold a Windows path: backslashes and spaces, escaped in the
// file and compared decoded. The entry is exactly what the harness needs: the .exe and an
// argument vector, no shell, and no wrapper script.
func TestExecFormEntryWithWindowsPath(t *testing.T) {
	cfg := setup(t, nil, hookfile.FormExec)
	cfg.Binary = `C:\Program Files\Merlin Tools\merlin.exe`
	if _, err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	doc := read(t, cfg.SettingsPath())
	const entry = `{"type": "command", "command": "C:\\Program Files\\Merlin Tools\\merlin.exe", "args": ["hook"], "timeout": 2}`
	if n := strings.Count(doc, entry); n != len(Events) {
		t.Errorf("%d exact entries, want %d:\n%s", n, len(Events), doc)
	}
	if got := gjson.Get(doc, "hooks.Stop.0.hooks.0.command").String(); got != cfg.Binary {
		t.Errorf("decoded command %q", got)
	}
	if got := gjson.Get(doc, "hooks.Stop.0.hooks.0.args").Raw; got != `["hook"]` {
		t.Errorf("args %s", got)
	}
	if _, err := os.Stat(filepath.Join(cfg.ExplorerHome, "claude")); !os.IsNotExist(err) {
		t.Errorf("the exec form wrote under MERLIN_HOME: %v", err)
	}
	// Reinstalling leaves the file as it is.
	if res, err := Install(cfg); err != nil || res.Changed() || read(t, cfg.SettingsPath()) != doc {
		t.Errorf("reinstall: %+v %v", res, err)
	}
	if _, err := Uninstall(cfg); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cfg.SettingsPath()); strings.Contains(got, "merlin.exe") {
		t.Errorf("not removed:\n%s", got)
	}
}

// Another program's entry is never taken for ours: only a program named merlin.exe run
// with exactly the arguments "hook" is.
func TestExecFormRecognisesOnlyItsOwn(t *testing.T) {
	foreign := `{"hooks":{"Stop":[{"hooks":[` +
		`{"type":"command","command":"C:\\tools\\other.exe","args":["hook"]},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe","args":["other"]},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe hook"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe","args":["hook","extra"]},` +
		`{"type":"command","command":"C:\\tools\\not-merlin.exe","args":["hook"]},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe.bak","args":["hook"]},` +
		`{"type":"command","command":"C:\\merlin.exe\\run.exe","args":["hook"]}]}]}}`
	cfg := setup(t, &foreign, hookfile.FormExec)
	cfg.Binary = `C:\Program Files\Merlin\merlin.exe`
	sts, err := Status(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		if st.State != Missing {
			t.Errorf("%s: %s", st.Event, st.State)
		}
	}
	res, err := Install(cfg)
	if err != nil || len(res.Events) != len(Events) {
		t.Fatalf("install: %+v %v", res, err)
	}
	if n := ours(cfg, read(t, cfg.SettingsPath())); n != len(Events) {
		t.Errorf("%d entries, want %d", n, len(Events))
	}
	if n := len(gjson.Get(read(t, cfg.SettingsPath()), "hooks.Stop.0.hooks").Array()); n != 8 {
		t.Errorf("the other programs' group has %d entries, want 8", n)
	}
	if _, err := Uninstall(cfg); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cfg.SettingsPath()); got != foreign {
		t.Errorf("not restored:\n%s", got)
	}
}

// After merlin.exe moved, a reinstall updates the entries in place: no duplicates, nothing
// else in the file touched, and uninstall finds them wherever they point.
func TestExecFormMovedBinaryIsUpdatedInPlace(t *testing.T) {
	s := fixture
	cfg := setup(t, &s, hookfile.FormExec)
	cfg.Binary = `C:\Old Place\merlin.exe`
	if _, err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	old := cfg
	cfg.Binary = `D:\New Place\bin\merlin.exe`
	res, err := Install(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != len(Events) || res.BackupPath == "" {
		t.Errorf("result %+v", res)
	}
	doc := read(t, cfg.SettingsPath())
	if ours(cfg, doc) != len(Events) || ours(old, doc) != 0 {
		t.Errorf("new %d old %d:\n%s", ours(cfg, doc), ours(old, doc), doc)
	}
	if strings.Contains(doc, "Old Place") {
		t.Errorf("old path left:\n%s", doc)
	}
	if res, err := Install(cfg); err != nil || res.Changed() {
		t.Errorf("third install: %+v %v", res, err)
	}
	// Status names the binary an entry runs.
	sts, _ := Status(cfg)
	for _, st := range sts {
		if st.State != MissingBinary || st.Detail != cfg.Binary {
			t.Errorf("%s: %s %q", st.Event, st.State, st.Detail)
		}
	}
	// Uninstall from yet another place.
	cfg.Binary = `E:\Elsewhere\merlin.exe`
	if res, err := Uninstall(cfg); err != nil || len(res.Events) != len(Events) {
		t.Fatalf("uninstall: %+v %v", res, err)
	}
	if got := read(t, cfg.SettingsPath()); got != fixture {
		t.Errorf("not restored:\n%q", got)
	}
}

// A renamed binary is still found again by the install that wrote it.
func TestExecFormRenamedBinaryIsNotDoubled(t *testing.T) {
	cfg := setup(t, nil, hookfile.FormExec)
	cfg.Binary = `C:\Tools\merlin-0.12.exe`
	for range 2 {
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
	}
	if n := ours(cfg, read(t, cfg.SettingsPath())); n != len(Events) {
		t.Errorf("%d entries, want %d", n, len(Events))
	}
}

// An entry that runs the old shell script is ours: the exec form replaces it, in its place
// and beside the other hooks of its group, and reports it until then.
func TestExecFormReplacesOldScriptEntry(t *testing.T) {
	old := `{"hooks":{` +
		`"SessionStart":[{"hooks":[{"type":"command","command":"/home/x/.merlin/claude/hooks/notify.sh","timeout":2}]}],` +
		`"Stop":[{"hooks":[{"type":"command","command":"keep.sh"},` +
		`{"type":"command","command":"C:\\Users\\me\\.merlin\\claude\\hooks\\notify.sh","timeout":2}]}]}}`
	cfg := setup(t, &old, hookfile.FormExec)
	sts, err := Status(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		switch st.Event {
		case "SessionStart", "Stop":
			if st.State != MissingBinary || !strings.Contains(st.Detail, "shell script") {
				t.Errorf("%s: %s %q", st.Event, st.State, st.Detail)
			}
		default:
			if st.State != Missing {
				t.Errorf("%s: %s", st.Event, st.State)
			}
		}
	}
	res, err := Install(cfg)
	if err != nil || len(res.Events) != len(Events) {
		t.Fatalf("install: %+v %v", res, err)
	}
	doc := read(t, cfg.SettingsPath())
	if strings.Contains(doc, "notify.sh") {
		t.Errorf("old entry left:\n%s", doc)
	}
	if n := ours(cfg, doc); n != len(Events) {
		t.Errorf("%d entries, want %d", n, len(Events))
	}
	if got := gjson.Get(doc, "hooks.Stop.0.hooks.0.command").String(); got != "keep.sh" {
		t.Errorf("foreign hook moved: %q", got)
	}
	if !isOurs(cfg, gjson.Get(doc, "hooks.Stop.0.hooks.1")) || !isOurs(cfg, gjson.Get(doc, "hooks.SessionStart.0.hooks.0")) {
		t.Errorf("entries not replaced in place:\n%s", doc)
	}
}

// The script form still replaces nothing it did not write: an entry of the other shape in a
// file on a POSIX machine stays, and the script is installed as before.
func TestScriptFormLeavesNativeEntriesAlone(t *testing.T) {
	cfg := setup(t, nil, hookfile.FormScript)
	native := cfg
	native.Form = hookfile.FormExec
	body := `{"hooks":{"Stop":[{"hooks":[` + entryJSON(native) + `]}]}}`
	if err := os.WriteFile(cfg.SettingsPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Install(cfg)
	if err != nil || slices.Contains(res.Events, "Stop") {
		t.Fatalf("install: %+v %v", res, err)
	}
}

func TestScriptIsSilentAndExitsZero(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sh wrapper is not used on Windows")
	}
	s := "{}"
	cfg := setup(t, &s, hookfile.FormScript)
	if _, err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	// Binary missing.
	out, err := runScript(cfg, "{}")
	if err != nil || out != "" {
		t.Fatalf("missing binary: err=%v out=%q", err, out)
	}
	// Binary noisy and failing: output is discarded; we cannot hide its exit
	// code (exec), but explorer hook itself always exits 0.
	if err := os.MkdirAll(filepath.Dir(cfg.Binary), 0o755); err != nil {
		t.Fatal(err)
	}
	stdinCopy := filepath.Join(t.TempDir(), "in")
	script := "#!/bin/sh\necho noise\necho err >&2\ncat > " + shellQuote(stdinCopy) + "\nexit 0\n"
	if err := os.WriteFile(cfg.Binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err = runScript(cfg, `{"x":1}`)
	if err != nil || out != "" {
		t.Fatalf("err=%v out=%q", err, out)
	}
	if got := read(t, stdinCopy); got != `{"x":1}` {
		t.Errorf("stdin not forwarded: %q", got)
	}
}

func runScript(cfg Config, stdin string) (string, error) {
	cmd := execCommand(cfg.ScriptPath())
	cmd.Stdin = strings.NewReader(stdin)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

func TestNotifyDelivers(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.URL.Path + " " + string(b)
	}))
	defer srv.Close()
	if err := Notify(strings.NewReader(`{"hook_event_name":"Stop"}`), portOf(srv), Timeout); err != nil {
		t.Fatal(err)
	}
	if got != `/hook {"hook_event_name":"Stop"}` {
		t.Errorf("got %q", got)
	}
}

func TestNotifyFailuresAreErrorsNotHangs(t *testing.T) {
	// Nothing listening.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if Notify(strings.NewReader(`{}`), port, Timeout) == nil {
		t.Error("expected error with no daemon")
	}
	// Garbage stdin never reaches the server.
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	if Notify(strings.NewReader("garbage"), portOf(srv), Timeout) == nil || hit {
		t.Error("garbage should be dropped")
	}
	// Slow server.
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(time.Second) }))
	defer slow.Close()
	start := time.Now()
	if Notify(strings.NewReader(`{}`), portOf(slow), Timeout) == nil {
		t.Error("expected timeout")
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Errorf("took %v", d)
	}
	// Stdin that never closes.
	pr, pw := io.Pipe()
	defer pw.Close()
	start = time.Now()
	if Notify(pr, port, Timeout) == nil || time.Since(start) > 400*time.Millisecond {
		t.Error("blocked stdin not bounded")
	}
}

func portOf(srv *httptest.Server) int {
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

func TestConfigPort(t *testing.T) {
	d := t.TempDir()
	if Port(d) != DefaultPort {
		t.Error("default")
	}
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`{"port": 9000, "other": 1}`), 0o600)
	if Port(d) != 9000 {
		t.Error("configured")
	}
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`nonsense`), 0o600)
	if Port(d) != DefaultPort {
		t.Error("garbage config")
	}
}
