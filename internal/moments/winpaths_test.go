package moments

import (
	"strings"
	"testing"

	"github.com/terek/merlin/internal/model"
)

// The files of a Windows session are matched by the form of their paths, whatever the host.
func TestWindowsSessionPaths(t *testing.T) {
	// A harness file edited by a Windows path names the file, not the whole path.
	edit := turn(0, 0, "write the skill")
	edit.ToolsByName = map[string]int64{"Write": 1}
	edit.FilesTouched = []string{`C:\Users\dev\app\.claude\skills\review\SKILL.md`}
	d := session("w", model.KindInteractive, edit)
	v := hitsOf("builds-harness", Input{Digest: d})
	if v.Hits != 1 || v.Examples[0].Note != "edited SKILL.md" {
		t.Errorf("builds-harness view = %+v", v)
	}

	// A prompt that names a file the agent then opened.
	named := turn(0, 0, `fix main.go please`)
	named.FilesTouched = []string{`C:\Users\dev\app\cmd\main.go`}
	v = hitsOf("grounded-prompt", Input{Digest: session("w2", model.KindInteractive, named)})
	if v.Hits != 1 || !strings.HasPrefix(v.Examples[0].Note, "named 1 file") {
		t.Errorf("grounded-prompt view = %+v", v)
	}

	// A persona's directory and a worktree checkout, spelled with backslashes.
	p := turn(0, 0, "work")
	p.FilesTouched = []string{`C:\Users\dev\.agents\personas\zed\memory.md`}
	if got := hitsOf("personas", Input{Digest: session("w3", model.KindInteractive, p)}).Hits; got != 1 {
		t.Errorf("personas: %d hits, want 1", got)
	}
	wt := session("w4", model.KindInteractive, turn(0, 0, "go"))
	wt.Cwd = `C:\Users\dev\app\.worktrees\feature`
	if got := hitsOf("worktrees", Input{Digest: wt}).Hits; got != 1 {
		t.Errorf("worktrees: %d hits, want 1", got)
	}
}

// PowerShell counts as a shell wherever Bash does.
func TestPowerShellIsAShell(t *testing.T) {
	if got := workCalls(map[string]int64{"PowerShell": 3, "Edit": 2, "Read": 9}); got != 5 {
		t.Errorf("workCalls = %d, want 5", got)
	}
}
