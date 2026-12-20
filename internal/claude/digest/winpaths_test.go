package digest

import (
	"reflect"
	"testing"

	"github.com/terek/merlin/internal/model"
)

// A Windows session parses the same on every OS: the form of the path decides, not the host.
func TestWorkDirsWindowsSession(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	lines := []L{
		in(prompt("u1", "", 0, "build it"), cwd, "main"),
		in(assistant("a1", "u1", 1, "msg_m1", usage(10, 5),
			tool("t1", "Edit", L{"file_path": `C:\Users\dev\app\src\a.go`}),
			tool("t2", "Write", L{"file_path": "C:/Users/dev/app/src/b.go"}), // the same directory, spelled with /
			tool("t3", "Edit", L{"file_path": `c:\Users\dev\app\pkg\c.go`}),  // lower-case drive letter
			tool("t4", "Edit", L{"file_path": `relative\d.go`}),              // relative: not counted
			tool("t5", "Read", L{"file_path": `C:\Users\dev\other\r.go`}),    // a read is no work
		), cwd, "main"),
		in(assistant("a2", "a1", 2, "msg_m2", usage(10, 5),
			bash("t6", `cd "C:\Users\dev\app-w" && make test`),
			bash("t7", "cd /c/Users/dev/other && ls"), // Git Bash spelling of C:\Users\dev\other
			bash("t8", "git status"),
			bash("t9", "cd sub && ls"),
			bash("t10", "cd ~/notes && ls"),
			bash("t11", `cd 'C:\Users\dev\app\sub\..\lib' && ls`),
		), cwd, "main"),
	}
	asm := Assemble(reduce(t, lines...), nil)
	want := []model.WorkDir{
		{Dir: `C:\Users\dev\app`, Commands: 1},
		{Dir: `C:\Users\dev\app-w`, Commands: 1},
		{Dir: `C:\Users\dev\app\lib`, Commands: 1},
		{Dir: `C:\Users\dev\app\pkg`, Edits: 1},
		{Dir: `C:\Users\dev\app\src`, Edits: 2},
		{Dir: `C:\Users\dev\app\sub`, Commands: 1},
		{Dir: `C:\Users\dev\notes`, Commands: 1},
		{Dir: `C:\Users\dev\other`, Commands: 1},
	}
	if len(asm.Turns) != 1 || !reflect.DeepEqual(asm.Turns[0].WorkDirs, want) {
		t.Errorf("workDirs\n got %+v\nwant %+v", asm.Turns[0].WorkDirs, want)
	}
	wantFiles := []string{`C:\Users\dev\app\src\a.go`, "C:/Users/dev/app/src/b.go", `c:\Users\dev\app\pkg\c.go`, `relative\d.go`}
	if got := asm.Turns[0].FilesTouched; !reflect.DeepEqual(got, wantFiles) {
		t.Errorf("filesTouched\n got %q\nwant %q", got, wantFiles)
	}
}

// On a POSIX session /c/... is an ordinary directory.
func TestWorkDirsPosixSessionKeepsSlashC(t *testing.T) {
	const cwd = "/home/dev/app"
	lines := []L{
		in(prompt("u1", "", 0, "go"), cwd, "main"),
		in(assistant("a1", "u1", 1, "msg_m1", usage(10, 5),
			bash("t1", "cd /c/Users/dev && ls"),
			bash("t2", `cd 'C:\Users\dev' && ls`), // a Windows path still reads as one
		), cwd, "main"),
	}
	asm := Assemble(reduce(t, lines...), nil)
	want := []model.WorkDir{
		{Dir: "/c/Users/dev", Commands: 1},
		{Dir: `C:\Users\dev`, Commands: 1},
	}
	if got := asm.Turns[0].WorkDirs; !reflect.DeepEqual(got, want) {
		t.Errorf("workDirs\n got %+v\nwant %+v", got, want)
	}
}
