package pi

import (
	"reflect"
	"testing"

	"github.com/terek/merlin/internal/model"
)

// A Windows session parses the same on every OS: the form of the path decides, not the host.
func TestWorkDirsWindowsSession(t *testing.T) {
	dir := t.TempDir()
	const cwd = `C:\Users\dev\app`
	f := newFile(t, "win-1", cwd, nil)
	f.entry("model_change", "r1", "", 1, map[string]any{"provider": "acme", "modelId": "m"})
	f.user("u1", "r1", 2, "Work.")
	f.asst("a1", "u1", 3, "m", "Working.", "toolUse", use(100, 20, 0, 0, 0.1),
		call("c1", "edit", map[string]any{"path": `C:\Users\dev\app\src\a.go`}),
		call("c2", "write", map[string]any{"path": "C:/Users/dev/app/src/b.go"}), // the same directory
		call("c3", "edit", map[string]any{"path": `lib\c.go`}),                   // relative: resolved against cwd
		call("c4", "edit", map[string]any{"path": "pkg/d.go"}),
		call("c5", "bash", map[string]any{"command": `cd "C:\Users\dev\app-w" && make`}),
		call("c6", "bash", map[string]any{"command": "cd /c/Users/dev/other && ls"}), // Git Bash spelling
		call("c7", "bash", map[string]any{"command": "cd sub && ls"}),
		call("c8", "bash", map[string]any{"command": "go test ./..."}))
	f.write(dir, "--C--Users-dev-app--/2026-10-01T09-00-00-000Z_win-1.jsonl")

	d := build(t, dir, "win-1")
	want := []model.WorkDir{
		{Dir: `C:\Users\dev\app`, Commands: 1},
		{Dir: `C:\Users\dev\app-w`, Commands: 1},
		{Dir: `C:\Users\dev\app\lib`, Edits: 1},
		{Dir: `C:\Users\dev\app\pkg`, Edits: 1},
		{Dir: `C:\Users\dev\app\src`, Edits: 2},
		{Dir: `C:\Users\dev\app\sub`, Commands: 1},
		{Dir: `C:\Users\dev\other`, Commands: 1},
	}
	if len(d.Turns) != 1 || !reflect.DeepEqual(d.Turns[0].WorkDirs, want) {
		t.Fatalf("workDirs\n got %+v\nwant %+v", d.Turns[0].WorkDirs, want)
	}
	wantFiles := []string{`C:\Users\dev\app\lib\c.go`, `C:\Users\dev\app\pkg\d.go`, `C:\Users\dev\app\src\a.go`, `C:\Users\dev\app\src\b.go`}
	if got := d.Turns[0].FilesTouched; !reflect.DeepEqual(got, wantFiles) {
		t.Errorf("filesTouched\n got %q\nwant %q", got, wantFiles)
	}
}
