package hookfile

import (
	"io/fs"
	"testing"
)

func TestIsExecutable(t *testing.T) {
	tests := []struct {
		goos string
		mode fs.FileMode
		path string
		want bool
	}{
		{"linux", 0o755, "/bin/merlin", true},
		{"linux", 0o644, "/bin/merlin", false},
		{"darwin", 0o755, "/bin/merlin.exe", true},
		{"linux", fs.ModeDir | 0o755, "/bin", false},
		// Windows never sets the execute bits: a regular file named *.exe counts.
		{"windows", 0o666, `C:\Program Files\Merlin\merlin.exe`, true},
		{"windows", 0o666, `C:\Merlin\MERLIN.EXE`, true},
		{"windows", 0o666, `C:\Merlin\merlin`, false},
		{"windows", 0o666, `C:\Merlin\merlin.cmd`, false},
		{"windows", 0o666, `C:\Merlin.exe\merlin`, false},
		{"windows", fs.ModeDir | 0o777, `C:\Merlin\merlin.exe`, false},
		{"windows", fs.ModeSymlink | 0o777, `C:\Merlin\merlin.exe`, false},
	}
	for _, tt := range tests {
		if got := isExecutable(tt.goos, tt.mode, tt.path); got != tt.want {
			t.Errorf("isExecutable(%s, %v, %q) = %v, want %v", tt.goos, tt.mode, tt.path, got, tt.want)
		}
	}
}

func TestIsExeName(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Program Files\Merlin\merlin.exe`: true,
		`C:/Merlin/merlin.exe`:               true,
		`C:\Merlin\MERLIN.EXE`:               true,
		`merlin.exe`:                         true,
		`C:\Merlin\other-merlin.exe`:         false,
		`C:\Merlin\merlin.exe.bak`:           false,
		`C:\merlin.exe\other.exe`:            false,
		`/usr/local/bin/merlin`:              false,
		``:                                   false,
	} {
		if got := isExeName(p); got != want {
			t.Errorf("isExeName(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestIsWindowsPath(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Program Files\merlin.exe`: true,
		`c:/x/merlin.exe`:             true,
		`\\server\share\merlin.exe`:   true,
		`/usr/bin/merlin`:             false,
		`bin/merlin.exe`:              false,
		`C:`:                          false,
		``:                            false,
	} {
		if got := isWindowsPath(p); got != want {
			t.Errorf("isWindowsPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestQuoteProgramAndSplit(t *testing.T) {
	for _, tt := range []struct{ path, quoted string }{
		// Bare: a drive or UNC start, then letters, digits and \ : . _ - ~ / only.
		{`C:\Users\me\.merlin\bin\merlin.exe`, `C:\Users\me\.merlin\bin\merlin.exe`},
		{`C:\Users\RUNNER~1\merlin.exe`, `C:\Users\RUNNER~1\merlin.exe`},
		{`c:/tools/merlin.exe`, `c:/tools/merlin.exe`},
		{`\\host\share\merlin.exe`, `\\host\share\merlin.exe`},
		{"C:\\Users\\J\u00fcrgen\\merlin.exe", "C:\\Users\\J\u00fcrgen\\merlin.exe"},
		// Quoted for PowerShell.
		{`C:\John Doe\merlin.exe`, `& 'C:\John Doe\merlin.exe'`},
		{`C:\Program Files\Merlin\merlin.exe`, `& 'C:\Program Files\Merlin\merlin.exe'`},
		{`C:\R&D\merlin.exe`, `& 'C:\R&D\merlin.exe'`},
		{`C:\O'Brien & Co\merlin.exe`, `& 'C:\O''Brien & Co\merlin.exe'`},
		{`C:\$x\merlin.exe`, `& 'C:\$x\merlin.exe'`},
		{"C:\\a`b\\merlin.exe", "& 'C:\\a`b\\merlin.exe'"},
		{`C:\@a\#b\merlin.exe`, `& 'C:\@a\#b\merlin.exe'`},
		{`C:\a;b\merlin.exe`, `& 'C:\a;b\merlin.exe'`},
		{`C:\a,b\(x)\{y}\merlin.exe`, `& 'C:\a,b\(x)\{y}\merlin.exe'`},
		{`C:\100%\merlin.exe`, `& 'C:\100%\merlin.exe'`},
		{"C:\\\u2018a\u2019\\\u201ab\u201b\\merlin.exe", "& 'C:\\\u2018\u2018a\u2019\u2019\\\u201a\u201ab\u201b\u201b\\merlin.exe'"},
		{`C:\a'`, `& 'C:\a'''`},
		{`/usr/local/bin/merlin.exe`, `& '/usr/local/bin/merlin.exe'`},
		{`C:\tab\there\ merlin.exe`, `& 'C:\tab\there\ merlin.exe'`},
	} {
		if got := quoteProgram(tt.path); got != tt.quoted {
			t.Errorf("quoteProgram(%q) = %s, want %s", tt.path, got, tt.quoted)
		}
		prog, rest := splitCommandLine(quoteProgram(tt.path) + " hook codex")
		if prog != tt.path || rest != "hook codex" {
			t.Errorf("splitCommandLine(%q) = %q, %q", tt.path, prog, rest)
		}
	}
	for _, tt := range []struct {
		line, prog, rest string
		dq               bool
	}{
		{`  merlin.exe  `, "merlin.exe", "", false},
		{`"unterminated hook`, "unterminated hook", "", true},
		{`"C:\Program Files\M\merlin.exe" hook codex`, `C:\Program Files\M\merlin.exe`, "hook codex", true},
		{`& 'C:\x\other.exe' hook codex`, `C:\x\other.exe`, "hook codex", false},
		{`&   'C:\a b\merlin.exe'   hook codex  `, `C:\a b\merlin.exe`, "hook codex", false},
		{`& 'C:\a''b\merlin.exe' hook`, `C:\a'b\merlin.exe`, "hook", false},
		{`& 'unterminated hook`, "unterminated hook", "", false},
		{`&'C:\x\merlin.exe' hook`, `&'C:\x\merlin.exe'`, "hook", false},
		{`& C:\x\merlin.exe hook`, "&", `C:\x\merlin.exe hook`, false},
		{`& 'C:\x\merlin.exe'hook codex`, `& 'C:\x\merlin.exe'hook codex`, "", false},
	} {
		prog, rest, dq := parseCommandLine(tt.line)
		if prog != tt.prog || rest != tt.rest || dq != tt.dq {
			t.Errorf("parseCommandLine(%q) = %q, %q, %v; want %q, %q, %v", tt.line, prog, rest, dq, tt.prog, tt.rest, tt.dq)
		}
	}
}
