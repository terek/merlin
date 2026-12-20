package codex

import (
	"reflect"
	"slices"
	"testing"

	"github.com/terek/merlin/internal/model"
)

// A Windows session parses the same on every OS: the form of the path decides, not the host.
func TestWorkDirsWindowsSession(t *testing.T) {
	home := t.TempDir()
	const cwd = `C:\Users\dev\app`
	run := func(r *rollout, sec int, id, dir, script string) *rollout {
		return r.event(sec, map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "CommandExecution", "id": id, "command": []string{"bash", "-lc", script}, "cwd": dir,
			"status": "completed", "aggregated_output": "", "exit_code": 0}})
	}
	r := newRollout(t).meta("R", "R", "cli", map[string]any{"cwd": cwd}).
		start(1, "r1", "", "user").ctx(1, "r1", "m", nil).
		user(2, "Work.", 0).
		usage(3, "resp-1", "r1", 100, 0, 10).
		event(4, map[string]any{"type": "item_completed", "item": map[string]any{"type": "FileChange", "status": "completed", "changes": map[string]any{
			`C:\Users\dev\app\src\a.go`: map[string]any{"type": "add", "content": "package a\n"},
			"C:/Users/dev/app/src/b.go": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-x\n+y\n",
				"move_path": `C:\Users\dev\app\pkg\b.go`},
			`relative\c.go`: map[string]any{"type": "add", "content": "x\n"}, // relative: not counted
		}}})
	r = run(r, 5, "e1", cwd, "go test ./...")
	r = run(r, 6, "e2", cwd, `cd "C:\Users\dev\app-w" && make`)
	r = run(r, 7, "e3", cwd, "cd /c/Users/dev/other && ls") // Git Bash spelling of C:\Users\dev\other
	r = run(r, 8, "e4", cwd, "cd sub && ls")
	r = run(r, 9, "e5", "file:///C:/Users/dev/app/tools", "make") // a file URL, as the posix tests use
	r.done(10, "r1").write(home, "rollout-2026-10-01T09-00-00-R.jsonl")

	d := build(t, home, "R")
	want := []model.WorkDir{
		{Dir: `C:\Users\dev\app`, Commands: 1},
		{Dir: `C:\Users\dev\app-w`, Commands: 1},
		{Dir: `C:\Users\dev\app\pkg`, Edits: 1},
		{Dir: `C:\Users\dev\app\src`, Edits: 2},
		{Dir: `C:\Users\dev\app\sub`, Commands: 1},
		{Dir: `C:\Users\dev\app\tools`, Commands: 1},
		{Dir: `C:\Users\dev\other`, Commands: 1},
	}
	if len(d.Turns) != 1 || !reflect.DeepEqual(d.Turns[0].WorkDirs, want) {
		t.Errorf("workDirs\n got %+v\nwant %+v", d.Turns[0].WorkDirs, want)
	}
	wantFiles := []string{"C:/Users/dev/app/src/b.go", `C:\Users\dev\app\pkg\b.go`, `C:\Users\dev\app\src\a.go`, `relative\c.go`}
	got := append([]string(nil), d.Turns[0].FilesTouched...)
	slices.Sort(got)
	if !reflect.DeepEqual(got, wantFiles) {
		t.Errorf("filesTouched\n got %q\nwant %q", got, wantFiles)
	}
}
