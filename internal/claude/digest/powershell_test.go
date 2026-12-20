package digest

import (
	"reflect"
	"slices"
	"testing"

	"github.com/terek/merlin/internal/model"
)

func powershell(id, command string) L { return tool(id, "PowerShell", L{"command": command}) }

// A Windows session whose only shell is the PowerShell tool (format notes §5c): the input is
// the same as Bash's, and the tool is read as PowerShell, not as POSIX shell. The contents are
// made up.
func TestPowerShellToolSession(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	const other = `C:\Users\dev\acme-w`
	bg := tool("toolu_bg", "PowerShell", L{"command": "bun run dev; bd show acme-9", "description": "Dev server", "run_in_background": true})
	lines := []L{
		in(prompt("u1", "", 0, "ship it"), cwd, "main"),
		in(assistant("a1", "u1", 1, "msg_m1", usage(10, 5),
			powershell("toolu_p1", "Set-Location 'C:\\Users\\dev\\acme-w'\r\nbd show acme-x1y; bd close acme-x1y --reason \"shipped\""),
			powershell("toolu_p2", `cd ~\notes && ls`),
			powershell("toolu_p3", "Get-ChildItem `\n  -Recurse"),
			bg,
			powershell("toolu_p4", `Set-Location -Path $env:TEMP; bd show acme-z`),
			tool("toolu_s", "Bash", L{"command": `cd 'C:\Users\dev\app\sub' && ls`}),
		), cwd, "main"),
		in(bashResult("r1", "a1", 2, "toolu_p1", "acme-x1y: Title\n✓ Closed acme-x1y — Title: shipped\n", false), cwd, "main"),
		in(bashResult("r2", "r1", 2, "toolu_bg", "Command running in background with ID: bg1. Output is being written to: C:\\Temp\\bg1.output", false), cwd, "main"),
	}
	asm := Assemble(reduce(t, lines...), nil)
	if len(asm.Turns) != 1 {
		t.Fatalf("turns = %d", len(asm.Turns))
	}
	turn := asm.Turns[0]
	if turn.ToolsByName["PowerShell"] != 5 || turn.ToolsByName["Bash"] != 1 {
		t.Errorf("toolsByName = %v", turn.ToolsByName)
	}

	wantDirs := []model.WorkDir{
		{Dir: `C:\Users\dev\acme-w`, Commands: 1},
		{Dir: `C:\Users\dev\app`, Commands: 2}, // Get-ChildItem and the background call; the one that moves to an unknown place is not counted
		{Dir: `C:\Users\dev\app\sub`, Commands: 1},
		{Dir: `C:\Users\dev\notes`, Commands: 1},
	}
	if !reflect.DeepEqual(turn.WorkDirs, wantDirs) {
		t.Errorf("workDirs\n got %+v\nwant %+v", turn.WorkDirs, wantDirs)
	}

	// Both bead commands of the first call, in the directory Set-Location moved to; the one
	// after a Set-Location to an unknown directory has no directory.
	var got []string
	for _, ev := range asm.Beads {
		got = append(got, string(ev.Op)+" "+ev.IDs[0]+" @ "+ev.Cwd+" "+string(ev.Outcome))
	}
	slices.Sort(got) // calls with and without a result are ordered by the time of each
	want := []string{
		`close acme-x1y @ ` + other + ` ` + string(model.BeadOK),
		`show acme-9 @ ` + cwd + ` ` + string(model.BeadUnknown),
		`show acme-x1y @ ` + other + ` ` + string(model.BeadOK),
		`show acme-z @  ` + string(model.BeadUnknown),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("beads\n got %q\nwant %q", got, want)
	}

	// run_in_background makes a job exactly as it does for Bash; Start-Job would not.
	if len(asm.Jobs) != 1 || asm.Jobs[0].ID != "bg1" || asm.Jobs[0].Kind != model.JobCommand ||
		asm.Jobs[0].Command != "bun run dev; bd show acme-9" || asm.Jobs[0].ToolUseID != "toolu_bg" {
		t.Errorf("jobs = %+v", asm.Jobs)
	}
}

// Start-Job and Start-Process are not background jobs of the harness: only the flag is.
func TestPowerShellStartJobIsNoJob(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	lines := []L{
		in(prompt("u1", "", 0, "go"), cwd, "main"),
		in(assistant("a1", "u1", 1, "msg_m1", usage(10, 5),
			powershell("toolu_p1", "Start-Job { bun run dev }; Start-Process notepad")), cwd, "main"),
		in(bashResult("r1", "a1", 2, "toolu_p1", "Id Name State\n1 Job1 Running", false), cwd, "main"),
	}
	if asm := Assemble(reduce(t, lines...), nil); len(asm.Jobs) != 0 {
		t.Errorf("jobs = %+v", asm.Jobs)
	}
}
