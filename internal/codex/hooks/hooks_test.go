package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/terek/merlin/internal/hookfile"
)

// forms are the two entry shapes: the sh wrapper, and the command line Windows gets. Both
// run on every OS, so the Windows form is tested everywhere.
var forms = []struct {
	name string
	form hookfile.Form
}{{"script", hookfile.FormScript}, {"commandline", hookfile.FormCommandLine}}

func eachForm(t *testing.T, run func(t *testing.T, form hookfile.Form)) {
	t.Helper()
	for _, f := range forms {
		t.Run(f.name, func(t *testing.T) { run(t, f.form) })
	}
}

func setup(t *testing.T, hooksJSON *string, form hookfile.Form) Config {
	t.Helper()
	root := t.TempDir()
	cfg := Config{
		CodexHome:    filepath.Join(root, "codex"),
		ExplorerHome: filepath.Join(root, "merlin"),
		Binary:       filepath.Join(root, "bin", "merlin.exe"),
		Form:         form,
	}
	if err := os.MkdirAll(cfg.CodexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if hooksJSON != nil {
		if err := os.WriteFile(cfg.HooksPath(), []byte(*hooksJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// bareLine matches a binary path that Codex's shells, PowerShell and cmd.exe, both run unquoted.
var bareLine = regexp.MustCompile(`^(?:[A-Za-z]:[\\/]|\\\\)[\p{L}0-9\\/._~-]*$`)

// commandLine is the line a command-line entry runs for a binary path: the path bare when
// both shells run it so, else in PowerShell's form, & 'path' with single quotes doubled.
func commandLine(bin string) string {
	if !bareLine.MatchString(bin) {
		q := strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019",
			"\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b")
		bin = "& '" + q.Replace(bin) + "'"
	}
	return bin + " hook codex"
}

// entryJSON is the handler Install writes for cfg, as compact JSON.
func entryJSON(cfg Config) string {
	if cfg.Form == hookfile.FormCommandLine {
		line := quote(commandLine(cfg.Binary))
		return `{"type":"command","command":` + line + `,"commandWindows":` + line + `,"timeout":2}`
	}
	return `{"type":"command","command":` + quote(cfg.ScriptPath()) + `,"timeout":2}`
}

type handler struct {
	Type           string   `json:"type"`
	Command        string   `json:"command"`
	CommandWindows string   `json:"commandWindows"`
	Args           []string `json:"args"`
	Timeout        int      `json:"timeout"`
}

type hooksDoc struct {
	Hooks map[string][]struct {
		Hooks []handler `json:"hooks"`
	} `json:"hooks"`
}

func parse(t *testing.T, doc string) hooksDoc {
	t.Helper()
	var d hooksDoc
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		t.Fatalf("%v:\n%s", err, doc)
	}
	return d
}

func isOurs(cfg Config, h handler) bool {
	if cfg.Form == hookfile.FormCommandLine {
		line := commandLine(cfg.Binary)
		return h.Command == line && h.CommandWindows == line && h.Args == nil
	}
	return h.Command == cfg.ScriptPath()
}

// ours counts the entries of cfg's shape in doc, over every event.
func ours(t *testing.T, cfg Config, doc string) int {
	t.Helper()
	n := 0
	for _, groups := range parse(t, doc).Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if isOurs(cfg, h) {
					n++
				}
			}
		}
	}
	return n
}

func TestInstallCreatesHooksJSON(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		cfg := setup(t, nil, form)
		res, err := Install(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Events) != len(Events) || res.BackupPath != "" {
			t.Fatalf("result %+v", res)
		}
		doc := parse(t, read(t, cfg.HooksPath()))
		for _, ev := range Events {
			g := doc.Hooks[ev]
			if len(g) != 1 || len(g[0].Hooks) != 1 || !isOurs(cfg, g[0].Hooks[0]) ||
				g[0].Hooks[0].Type != "command" || g[0].Hooks[0].Timeout != hookTimeoutSeconds {
				t.Errorf("%s: %+v", ev, g)
			}
		}
		if !strings.HasSuffix(cfg.ScriptPath(), filepath.FromSlash("/codex/hooks/notify.sh")) {
			t.Errorf("script outside MERLIN_HOME/codex: %s", cfg.ScriptPath())
		}
		_, err = os.Stat(cfg.ScriptPath())
		if (form == hookfile.FormCommandLine) == (err == nil) {
			t.Errorf("notify.sh for form %v: %v", form, err)
		}
	})
}

// Another tool's hooks, a description and odd layout survive install and uninstall byte
// for byte.
func TestUninstallRestoresBytes(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		orig := "{\n  \"description\": \"team hooks\",\n  \"hooks\": {\n" +
			"    \"PreToolUse\": [{\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"check.sh\"}]}],\n" +
			"    \"Stop\": [ {\"hooks\":[{\"type\":\"command\",\"command\":\"other.sh\"}]} ]\n  }\n}"
		cfg := setup(t, &orig, form)
		res, err := Install(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if res.BackupPath == "" || read(t, res.BackupPath) != orig {
			t.Error("no faithful backup")
		}
		if !json.Valid([]byte(read(t, cfg.HooksPath()))) {
			t.Fatalf("invalid JSON:\n%s", read(t, cfg.HooksPath()))
		}
		if _, err := Uninstall(cfg); err != nil {
			t.Fatal(err)
		}
		if got := read(t, cfg.HooksPath()); got != orig {
			t.Errorf("not restored:\n%s", got)
		}
		if _, err := os.Stat(cfg.ScriptPath()); !os.IsNotExist(err) {
			t.Error("notify.sh not removed")
		}
	})
}

// The Windows entry, written exactly: the binary and its arguments, in both "command" and
// "commandWindows", so that whichever of them Codex reads on Windows runs the same line.
// Codex runs it in PowerShell, where a double-quoted path is a parse error: a path that
// both PowerShell and cmd.exe run bare is written bare, any other as & 'path'.
func TestCommandLineEntryWithWindowsPaths(t *testing.T) {
	for _, tt := range []struct{ bin, entry string }{
		{`C:\Program Files\Merlin Tools\merlin.exe`,
			`{"type": "command", "command": "& 'C:\\Program Files\\Merlin Tools\\merlin.exe' hook codex", ` +
				`"commandWindows": "& 'C:\\Program Files\\Merlin Tools\\merlin.exe' hook codex", "timeout": 2}`},
		{`C:\Users\O'Brien & Co\merlin.exe`,
			`{"type": "command", "command": "& 'C:\\Users\\O''Brien & Co\\merlin.exe' hook codex", ` +
				`"commandWindows": "& 'C:\\Users\\O''Brien & Co\\merlin.exe' hook codex", "timeout": 2}`},
		{`C:\$x\merlin.exe`,
			`{"type": "command", "command": "& 'C:\\$x\\merlin.exe' hook codex", ` +
				`"commandWindows": "& 'C:\\$x\\merlin.exe' hook codex", "timeout": 2}`},
		{`C:\Users\me\.merlin\bin\merlin.exe`,
			`{"type": "command", "command": "C:\\Users\\me\\.merlin\\bin\\merlin.exe hook codex", ` +
				`"commandWindows": "C:\\Users\\me\\.merlin\\bin\\merlin.exe hook codex", "timeout": 2}`},
	} {
		cfg := setup(t, nil, hookfile.FormCommandLine)
		cfg.Binary = tt.bin
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
		doc := read(t, cfg.HooksPath())
		if n := strings.Count(doc, tt.entry); n != len(Events) {
			t.Errorf("%s: %d exact entries, want %d:\n%s", tt.bin, n, len(Events), doc)
		}
		h := parse(t, doc).Hooks["Stop"][0].Hooks[0]
		if want := commandLine(tt.bin); h.Command != want || h.CommandWindows != want {
			t.Errorf("%s: decoded %q / %q", tt.bin, h.Command, h.CommandWindows)
		}
		if _, err := os.Stat(filepath.Join(cfg.ExplorerHome, "codex")); !os.IsNotExist(err) {
			t.Errorf("the command-line form wrote under MERLIN_HOME: %v", err)
		}
		// Reinstalling, also from a rebuilt binary at the same path, writes nothing: Codex
		// keeps its trust per entry and would ask again for a changed one.
		if res, err := Install(cfg); err != nil || res.Changed() || read(t, cfg.HooksPath()) != doc {
			t.Errorf("reinstall: %+v %v", res, err)
		}
		if _, err := Uninstall(cfg); err != nil {
			t.Fatal(err)
		}
		if got := read(t, cfg.HooksPath()); strings.Contains(got, "merlin.exe") {
			t.Errorf("not removed:\n%s", got)
		}
	}
}

// An entry in the double-quoted form that older builds wrote is ours, and is replaced in
// place by the PowerShell form, once.
func TestCommandLineReplacesDoubleQuotedForm(t *testing.T) {
	orig := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"keep.sh"},` +
		`{"type":"command","command":"\"C:\\John Doe\\merlin.exe\" hook codex","commandWindows":"\"C:\\John Doe\\merlin.exe\" hook codex","timeout":2}]}]}}`
	cfg := setup(t, &orig, hookfile.FormCommandLine)
	cfg.Binary = `C:\John Doe\merlin.exe`
	res, err := Install(cfg)
	if err != nil || !slices.Contains(res.Events, "Stop") {
		t.Fatalf("install: %+v %v", res, err)
	}
	doc := read(t, cfg.HooksPath())
	hs := parse(t, doc).Hooks["Stop"][0].Hooks
	if len(hs) != 2 || hs[0].Command != "keep.sh" || !isOurs(cfg, hs[1]) ||
		hs[1].Command != `& 'C:\John Doe\merlin.exe' hook codex` {
		t.Errorf("not replaced in place:\n%s", doc)
	}
	if res, err := Install(cfg); err != nil || res.Changed() {
		t.Errorf("second install: %+v %v", res, err)
	}
}

// Another program's entry is never taken for ours: only a program named merlin.exe run
// with exactly "hook codex" is.
func TestCommandLineRecognisesOnlyItsOwn(t *testing.T) {
	foreign := `{"hooks":{"Stop":[{"hooks":[` +
		`{"type":"command","command":"C:\\tools\\other.exe hook codex"},` +
		`{"type":"command","command":"\"C:\\tools\\other tool\\other.exe\" hook codex"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe hook"},` +
		`{"type":"command","command":"\"C:\\my tools\\merlin.exe\" hook"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe hook claude"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe hook codex extra"},` +
		`{"type":"command","command":"C:\\tools\\not-merlin.exe hook codex"},` +
		`{"type":"command","command":"C:\\tools\\merlin.exe","args":["hook","codex"]},` +
		`{"type":"command","command":"& 'C:\\x\\other.exe' hook codex"},` +
		`{"type":"command","command":"& 'C:\\my tools\\merlin.exe' hook"},` +
		`{"type":"command","command":"& 'C:\\my tools\\merlin.exe' hook codex extra"},` +
		`{"type":"command","command":"& 'C:\\my tools\\merlin.exe'hook codex"},` +
		`{"type":"command","command":"echo C:\\tools\\merlin.exe hook codex"}]}]}}`
	cfg := setup(t, &foreign, hookfile.FormCommandLine)
	cfg.Binary = `C:\Program Files\Merlin\merlin.exe`
	sts, err := Status(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		if st.State != hookfile.Missing {
			t.Errorf("%s: %s", st.Event, st.State)
		}
	}
	res, err := Install(cfg)
	if err != nil || len(res.Events) != len(Events) {
		t.Fatalf("install: %+v %v", res, err)
	}
	doc := read(t, cfg.HooksPath())
	if n := ours(t, cfg, doc); n != len(Events) {
		t.Errorf("%d entries, want %d", n, len(Events))
	}
	if n := len(parse(t, doc).Hooks["Stop"][0].Hooks); n != 13 {
		t.Errorf("the other programs' group has %d entries, want 13", n)
	}
	if _, err := Uninstall(cfg); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cfg.HooksPath()); got != foreign {
		t.Errorf("not restored:\n%s", got)
	}
}

// After merlin.exe moved, a reinstall updates the entries in place, with no duplicates, and
// uninstall finds them wherever they point. An entry that is an older script entry, or has
// no "commandWindows" beside its "command", is ours too and is brought up to date.
func TestCommandLineMovedBinaryAndOldEntriesAreUpdatedInPlace(t *testing.T) {
	cfg := setup(t, nil, hookfile.FormCommandLine)
	cfg.Binary = `C:\Old Place\merlin.exe`
	orig := `{"hooks":{` +
		`"SessionStart":[{"hooks":[{"type":"command","command":"C:\\Users\\me\\.merlin\\codex\\hooks\\notify.sh","timeout":2}]}],` +
		`"Stop":[{"hooks":[{"type":"command","command":"keep.sh"},` +
		`{"type":"command","command":"\"C:\\Old Place\\merlin.exe\" hook codex","timeout":2}]}],` +
		`"SessionEnd":[{"hooks":[{"type":"command","command":"/home/x/.merlin/codex/hooks/notify.sh","timeout":2}]}]}}`
	if err := os.WriteFile(cfg.HooksPath(), []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	old := cfg
	cfg.Binary = `D:\New Place\bin\merlin.exe`
	res, err := Install(cfg)
	if err != nil || len(res.Events) != len(Events) || res.BackupPath == "" {
		t.Fatalf("install: %+v %v", res, err)
	}
	doc := read(t, cfg.HooksPath())
	if ours(t, cfg, doc) != len(Events) || ours(t, old, doc) != 0 || strings.Contains(doc, "notify.sh") ||
		strings.Contains(doc, "Old Place") {
		t.Errorf("not updated in place:\n%s", doc)
	}
	d := parse(t, doc)
	if d.Hooks["Stop"][0].Hooks[0].Command != "keep.sh" || !isOurs(cfg, d.Hooks["Stop"][0].Hooks[1]) ||
		!isOurs(cfg, d.Hooks["SessionStart"][0].Hooks[0]) {
		t.Errorf("entries moved:\n%s", doc)
	}
	if res, err := Install(cfg); err != nil || res.Changed() {
		t.Errorf("second install: %+v %v", res, err)
	}
	// Uninstall from yet another place leaves what was not ours.
	cfg.Binary = `E:\Elsewhere\merlin.exe`
	if res, err := Uninstall(cfg); err != nil || len(res.Events) != len(Events) {
		t.Fatalf("uninstall: %+v %v", res, err)
	}
	if got := read(t, cfg.HooksPath()); got != `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"keep.sh"}]}]}}` {
		t.Errorf("after uninstall:\n%s", got)
	}
}

// An entry that runs the old shell script is reported until it is replaced.
func TestCommandLineStatusOfOldScriptEntry(t *testing.T) {
	orig := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"C:\\h\\.merlin\\codex\\hooks\\notify.sh"}]}]}}`
	cfg := setup(t, &orig, hookfile.FormCommandLine)
	sts, err := Status(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		if st.Event == "Stop" && (st.State != hookfile.MissingBinary || !strings.Contains(st.Detail, "shell script")) {
			t.Errorf("Stop: %s %q", st.State, st.Detail)
		}
	}
}

// tomlKey writes a path the way Codex writes it in a basic string key of config.toml.
func tomlKey(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }

func TestStatusReadsCodexTrust(t *testing.T) {
	eachForm(t, func(t *testing.T, form hookfile.Form) {
		// Our Stop entry goes after another tool's group: group 1, handler 0.
		orig := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"other.sh"}]}]}}`
		cfg := setup(t, &orig, form)
		sts, err := Status(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range sts {
			if st.State != hookfile.Missing {
				t.Errorf("before install %s: %s", st.Event, st.State)
			}
		}
		if _, err := Install(cfg); err != nil {
			t.Fatal(err)
		}
		writeBinary(t, cfg, "#!/bin/sh\n")
		byEvent := func() map[string]hookfile.State {
			sts, err := Status(cfg)
			if err != nil {
				t.Fatal(err)
			}
			m := map[string]hookfile.State{}
			for _, st := range sts {
				m[st.Event] = st.State
			}
			return m
		}
		for ev, st := range byEvent() {
			if st != Untrusted {
				t.Errorf("no config.toml %s: %s", ev, st)
			}
		}

		p := tomlKey(cfg.HooksPath())
		toml := "model = \"m\"\n\n[hooks.state]\n\n" +
			"[hooks.state.\"" + p + ":session_start:0:0\"]\ntrusted_hash = \"sha256:aa\"\n\n" +
			"[hooks.state.\"" + p + ":stop:1:0\"]\ntrusted_hash = \"sha256:bb\"\nenabled = true\n\n" +
			"[hooks.state.\"" + p + ":stop:0:0\"]\ntrusted_hash = \"sha256:other\"\n\n" +
			"[hooks.state.\"" + p + ":session_end:0:0\"]\ntrusted_hash = \"sha256:cc\"\nenabled = false\n\n" +
			"[hooks.state.\"/elsewhere/hooks.json:user_prompt_submit:0:0\"]\ntrusted_hash = \"sha256:dd\"\n\n" +
			"[profiles.x]\ntrusted_hash = \"not a hook\"\n"
		if err := os.WriteFile(filepath.Join(cfg.CodexHome, "config.toml"), []byte(toml), 0o600); err != nil {
			t.Fatal(err)
		}
		want := map[string]hookfile.State{
			"SessionStart":     hookfile.Installed,
			"Stop":             hookfile.Installed,
			"SessionEnd":       Disabled,
			"UserPromptSubmit": Untrusted,
			"SubagentStop":     Untrusted,
		}
		if got := byEvent(); len(got) != len(want) {
			t.Errorf("got %v", got)
		} else {
			for ev, st := range want {
				if got[ev] != st {
					t.Errorf("%s: %s, want %s", ev, got[ev], st)
				}
			}
		}

		// Trust is kept per entry position, so a binary that moved keeps its trust: the entry
		// changes (Codex hashes it and asks again), the key does not.
		if form == hookfile.FormCommandLine {
			moved := cfg
			moved.Binary = filepath.Join(filepath.Dir(cfg.Binary), "moved", "merlin.exe")
			writeBinary(t, moved, "#!/bin/sh\n")
			if _, err := Install(moved); err != nil {
				t.Fatal(err)
			}
			cfg = moved
			if got := byEvent()["SessionStart"]; got != hookfile.Installed {
				t.Errorf("after a move: %s", got)
			}
		}

		// The inline form under [hooks.state] counts too.
		inline := "[hooks.state]\n\"" + p + ":subagent_stop:0:0\" = { trusted_hash = \"sha256:ee\" }\n"
		if err := os.WriteFile(filepath.Join(cfg.CodexHome, "config.toml"), []byte(inline), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := byEvent()["SubagentStop"]; got != hookfile.Installed {
			t.Errorf("inline trust: %s", got)
		}
	})
}

// The script runs `merlin hook codex`, prints nothing and forwards stdin.
func TestScriptRunsHookCodex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sh wrapper is not used on Windows")
	}
	cfg := setup(t, nil, hookfile.FormScript)
	if _, err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	writeBinary(t, cfg, "#!/bin/sh\necho noise\necho \"$@\" > '"+out+".args'\ncat > '"+out+".in'\n")
	cmd := exec.Command(cfg.ScriptPath())
	cmd.Stdin = strings.NewReader(`{"x":1}`)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil || buf.Len() != 0 {
		t.Fatalf("err=%v out=%q", err, buf.String())
	}
	if got := read(t, out+".args"); got != "hook codex\n" {
		t.Errorf("args %q", got)
	}
	if got := read(t, out+".in"); got != `{"x":1}` {
		t.Errorf("stdin %q", got)
	}
}
