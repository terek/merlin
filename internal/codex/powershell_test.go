package codex

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/terek/merlin/internal/beads"
	"github.com/terek/merlin/internal/model"
)

// The argv of a PowerShell command follows codex-rs/core/src/shell.rs (docs/codex-format.md):
// <powershell|pwsh> [-NoProfile] -Command <script>. The contents are made up.
func TestShellScriptPowerShell(t *testing.T) {
	const prefix = "try { [Console]::OutputEncoding=[System.Text.Encoding]::UTF8 } catch {}\n"
	tests := []struct {
		name string
		argv any
		want string
		sh   beads.Shell
	}{
		{"pwsh login shell", []string{`C:\Program Files\PowerShell\7\pwsh.exe`, "-Command", "bd show a"}, "bd show a", beads.PowerShell},
		{"pwsh no profile", []string{`C:\Program Files\PowerShell\7\pwsh.exe`, "-NoProfile", "-Command", "bd show a"}, "bd show a", beads.PowerShell},
		{"windows powershell", []string{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, "-NoProfile", "-Command", "cd C:\\x; ls"}, "cd C:\\x; ls", beads.PowerShell},
		{"bare name", []string{"powershell", "-NoProfile", "-Command", "ls"}, "ls", beads.PowerShell},
		{"upper case", []string{`C:\PS\PWSH.EXE`, "-NOPROFILE", "-COMMAND", "ls"}, "ls", beads.PowerShell},
		{"-c", []string{"pwsh", "-c", "ls"}, "ls", beads.PowerShell},
		{"-NoLogo", []string{"pwsh", "-NoLogo", "-NoProfile", "-Command", "ls"}, "ls", beads.PowerShell},
		{"forward slashes", []string{"C:/Program Files/PowerShell/7/pwsh.exe", "-Command", "ls"}, "ls", beads.PowerShell},
		{"posix pwsh", []string{"/usr/local/bin/pwsh", "-NoProfile", "-Command", "ls"}, "ls", beads.PowerShell},
		{"utf-8 prefix is not the user's", []string{"pwsh", "-Command", prefix + "bd show a"}, "bd show a", beads.PowerShell},
		{"prefix after blank lines", []string{"pwsh", "-Command", "\n" + prefix + "bd show a"}, "bd show a", beads.PowerShell},
		{"another prefix stays", []string{"pwsh", "-Command", "Set-StrictMode -Version 2\nbd show a"}, "Set-StrictMode -Version 2\nbd show a", beads.PowerShell},
		{"no -Command: joined, read as posix", []string{"pwsh", "-File", "x.ps1"}, "pwsh -File x.ps1", beads.Posix},
		{"another flag: joined, read as posix", []string{"pwsh", "-ExecutionPolicy", "Bypass", "-Command", "ls"}, "pwsh -ExecutionPolicy Bypass -Command ls", beads.Posix},
		{"cmd is not parsed", []string{`C:\Windows\System32\cmd.exe`, "/c", "bd show a"}, `C:\Windows\System32\cmd.exe /c bd show a`, beads.Posix},
		{"bash is as before", []string{"/bin/bash", "-lc", "bd show a"}, "bd show a", beads.Posix},
		{"plain string", "bd show a", "bd show a", beads.Posix},
	}
	for _, tc := range tests {
		raw, _ := json.Marshal(tc.argv)
		got, sh := shellScript(raw)
		if got != tc.want || sh != tc.sh {
			t.Errorf("%s: shellScript = %q, %v; want %q, %v", tc.name, got, sh, tc.want, tc.sh)
		}
	}
}

// A Windows rollout that ran its commands through PowerShell: the bead commands are read, the
// directory a Set-Location moved to is kept, and a variable leaves it unknown.
func TestPowerShellRollout(t *testing.T) {
	home := t.TempDir()
	const pwsh = `C:\Program Files\PowerShell\7\pwsh.exe`
	const cwd = `file:///C:/Users/dev/acme`
	run := func(r *rollout, sec int, id string, argv []string, out string) *rollout {
		return r.event(sec, map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "CommandExecution", "id": id, "command": argv, "cwd": cwd,
			"status": "completed", "aggregated_output": out, "exit_code": 0}})
	}
	r := newRollout(t).meta("R", "R", "cli", map[string]any{"cwd": `C:\Users\dev\acme`}).
		start(1, "r1", "", "user").ctx(1, "r1", "m", nil).
		user(2, "Track the card work.", 0).
		usage(3, "resp-1", "r1", 100, 0, 10)
	r = run(r, 4, "e1", []string{pwsh, "-NoProfile", "-Command", "Set-Location -Path 'C:\\Users\\dev\\cards'; bd update cards-b2d --claim; bd close cards-b2d --reason \"done\""},
		"✓ Updated issue: cards-b2d — Render cards\n✓ Closed cards-b2d — Render cards: done\n")
	r = run(r, 5, "e2", []string{pwsh, "-Command", "cd $env:CARDS; bd show cards-x"}, "cards-x: T\n")
	r = run(r, 6, "e3", []string{pwsh, "-NoProfile", "-Command", "cd ~\\notes && ls"}, "")
	r.done(7, "r1").write(home, "rollout-2026-10-01T09-00-00-R.jsonl")

	d := build(t, home, "R")
	type row struct {
		tool string
		op   model.BeadOp
		cwd  string
	}
	var got []row
	for _, e := range d.Beads {
		got = append(got, row{e.ToolUseID, e.Op, e.Cwd})
	}
	want := []row{
		{"e1", model.BeadClaim, `C:\Users\dev\cards`},
		{"e1", model.BeadClose, `C:\Users\dev\cards`},
		{"e2", model.BeadShow, ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("beads\n got %+v\nwant %+v", got, want)
	}
	wantDirs := []model.WorkDir{
		{Dir: `C:\Users\dev\cards`, Commands: 1},
		{Dir: `C:\Users\dev\notes`, Commands: 1},
	}
	if len(d.Turns) != 1 || !reflect.DeepEqual(d.Turns[0].WorkDirs, wantDirs) {
		t.Errorf("workDirs: %+v", d.Turns)
	}
}
