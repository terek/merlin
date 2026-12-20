package beads

import (
	"reflect"
	"strings"
	"testing"

	"github.com/terek/merlin/internal/model"
)

// cmdLines is each command as "<directory> | <words>".
func cmdLines(cmds []command) []string {
	var out []string
	for _, c := range cmds {
		line := c.cwd + " |"
		for _, w := range c.words {
			line += " " + w
		}
		out = append(out, line)
	}
	return out
}

func TestPowerShellLexer(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	tests := []struct {
		name, script string
		want         []string
	}{
		{"one command", `bd show acme-1`, []string{cwd + " | bd show acme-1"}},
		{"newline and semicolon", "bd show a\r\nbd close b; bd list", []string{
			cwd + " | bd show a", cwd + " | bd close b", cwd + " | bd list"}},
		{"pipe splits", `bd list --json | Select-String open`, []string{
			cwd + " | bd list --json", cwd + " | Select-String open"}},
		{"pwsh 7 chains", `bd show a && bd close a || bd list`, []string{
			cwd + " | bd show a", cwd + " | bd close a", cwd + " | bd list"}},
		{"backtick joins lines", "bd create `\n  --title x `\r\n  --type task", []string{cwd + " | bd create --title x --type task"}},
		{"backtick escapes a space", "bd create a` b", []string{cwd + " | bd create a b"}},
		{"line comment", "bd show a # bd close a\nbd list", []string{cwd + " | bd show a", cwd + " | bd list"}},
		{"hash inside a word is not a comment", "bd show a#1", []string{cwd + " | bd show a#1"}},
		{"block comment", "<# bd close a\nsecond line #> bd list <# x #> --json", []string{cwd + " | bd list --json"}},
		{"unterminated block comment", "bd list <# bd close a", []string{cwd + " | bd list"}},
		{"single quotes keep everything", `bd create 'it''s $x; # not a comment | really'`, []string{
			cwd + " | bd create it's $x; # not a comment | really"}},
		{"double quotes", "bd create \"say \"\"hi\"\" `\"there`\" now\"", []string{
			cwd + ` | bd create say "hi" "there" now`}},
		{"dollar in double quotes stays", `bd create "cost $5"`, []string{cwd + " | bd create cost $5"}},
		{"subexpression in a string", `bd create "a $(Get-Date) b"`, []string{
			cwd + " | Get-Date", cwd + " | bd create a $ b"}},
		{"backslash is ordinary", `bd create C:\Users\x\notes.md`, []string{cwd + ` | bd create C:\Users\x\notes.md`}},
		{"call operator", `& 'C:\Program Files\bd\bd.exe' show a`, []string{cwd + " | bd show a"}},
		{"call operator glued to a quote", `&"C:\tools\BD.EXE" show a`, []string{cwd + " | bd show a"}},
		{"path to a native", `.\bin\git.exe status`, []string{cwd + " | git status"}},
		{"dot source", `. .\setup.ps1; bd list`, []string{cwd + " | .\\setup.ps1", cwd + " | bd list"}},
		{"redirects are dropped", `bd list 2>&1 | Out-File out.txt; bd show a > $null; bd show b >> log.txt`, []string{
			cwd + " | bd list", cwd + " | Out-File out.txt", cwd + " | bd show a", cwd + " | bd show b"}},
		{"redirect glued to a word", `bd list>out.txt`, []string{cwd + " | bd list"}},
		{"merge all streams", `bd list *>&1`, []string{cwd + " | bd list"}},
		{"variable in an argument", `bd close $id --reason "done"`, []string{cwd + " | bd close $id --reason done"}},
		{"env variable", `bd show $env:BEAD`, []string{cwd + " | bd show $env:BEAD"}},
		{"braced variable", `bd show ${env:ProgramFiles(x86)}\x`, []string{cwd + ` | bd show $\x`}},
		{"splat", `bd update @args`, []string{cwd + " | bd update $@args"}},
		{"assignment", `$out = bd show a; $n = 3`, []string{cwd + " | bd show a", cwd + " | 3"}},
		{"typed assignment", `[string]$out = bd show a`, []string{cwd + " | bd show a"}},
		{"assignment of a group", `$out = (bd show a)`, []string{cwd + " | bd show a"}},
		{"here-string", "bd create --description @'\nline one; bd close x\n'@ --type task", []string{
			cwd + " | bd create --description line one; bd close x --type task"}},
		{"expandable here-string", "bd create --description @\"\nsee $x\r\n\"@", []string{cwd + " | bd create --description see $x"}},
		{"here-string needs a line break", `echo @'x'`, []string{cwd + " | echo @x"}},
		{"if block lists its commands", `if (Test-Path .beads) { bd ready } else { bd init }`, []string{
			cwd + " | Test-Path .beads", cwd + " | bd ready", cwd + " | bd init"}},
		{"foreach block", `foreach ($i in 1..3) { bd show acme-$i }`, []string{cwd + " | bd show acme-$i"}},
		{"ForEach-Object block", `bd list | ForEach-Object { bd show $_ }`, []string{
			cwd + " | bd list", cwd + " | ForEach-Object", cwd + " | bd show $_"}},
		{"function body is not a command", "function Show-Bead { param($id) bd show $id }\nShow-Bead x", []string{
			cwd + " | bd show $id", cwd + " | Show-Bead x"}},
		{"hashtable is one unknown word", `Invoke-RestMethod -Body @{a = 1; b = 'bd close x'}`, []string{cwd + " | Invoke-RestMethod -Body $"}},
		{"typographic quotes are unknown", "bd create \u2018x\u2019", []string{cwd + " | bd create $\u2018x$\u2019"}},
		{"byte order mark", "\ufeffbd list", []string{cwd + " | bd list"}},
		{"stray closers", `bd list } ) bd show a`, []string{cwd + " | bd list", cwd + " | bd show a"}},
		{"empty", ``, nil},
		{"only comments", "# nothing\n<# at all #>", nil},
	}
	for _, tc := range tests {
		got := cmdLines(commandsIn(PowerShell, tc.script, cwd))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q\n got %q\nwant %q", tc.name, tc.script, got, tc.want)
		}
	}
}

func TestPowerShellRunDir(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	tests := []struct {
		name, script, cwd, want string
	}{
		{"no cd", `make test`, cwd, cwd},
		{"no cd, no cwd", `make test`, "", ""},
		{"cd, backslashes unquoted", `cd C:\Users\dev\other; bd list`, cwd, `C:\Users\dev\other`},
		{"cd quoted", `cd 'C:\Program Files\app' && bd list`, cwd, `C:\Program Files\app`},
		{"cd, forward slashes", `cd C:/work/x/; bd list`, cwd, `C:\work\x`},
		{"cd, upper and lower case letters", `CD c:\work\x; bd list`, cwd, `C:\work\x`},
		{"chdir", `chdir D:\work; ls`, cwd, `D:\work`},
		{"sl", `sl D:\work; ls`, cwd, `D:\work`},
		{"Set-Location", `Set-Location C:\work; ls`, cwd, `C:\work`},
		{"set-location lower case", `set-location C:\work; ls`, cwd, `C:\work`},
		{"module qualified", `Microsoft.PowerShell.Management\Set-Location C:\work; ls`, cwd, `C:\work`},
		{"-Path", `Set-Location -Path C:\work; ls`, cwd, `C:\work`},
		{"-Path quoted", `Set-Location -Path "C:\work dir"; ls`, cwd, `C:\work dir`},
		{"-Path with a colon", `Set-Location -Path:C:\work; ls`, cwd, `C:\work`},
		{"-LiteralPath", `Set-Location -LiteralPath 'C:\work[1]'; ls`, cwd, `C:\work[1]`},
		{"-literalpath lower case", `cd -literalpath C:\work; ls`, cwd, `C:\work`},
		{"-PassThru", `Set-Location -PassThru C:\work; ls`, cwd, `C:\work`},
		{"push-location", `Push-Location C:\work; ls`, cwd, `C:\work`},
		{"pushd", `pushd C:\work; ls`, cwd, `C:\work`},
		{"relative", `cd sub\dir; ls`, cwd, `C:\Users\dev\app\sub\dir`},
		{"relative, forward slash", `cd sub/dir; ls`, cwd, `C:\Users\dev\app\sub\dir`},
		{"dot-relative", `cd .\sub; ls`, cwd, `C:\Users\dev\app\sub`},
		{"up", `cd ..\other; ls`, cwd, `C:\Users\dev\other`},
		{"relative, unknown cwd", `cd sub; ls`, "", ""},
		{"absolute, unknown cwd", `cd C:\work; ls`, "", `C:\work`},
		{"home", `cd ~; ls`, cwd, `C:\Users\dev`},
		{"home subdirectory", `cd ~\acme; ls`, cwd, `C:\Users\dev\acme`},
		{"home, forward slash", `cd ~/acme; ls`, cwd, `C:\Users\dev\acme`},
		{"home, no home to be found", `cd ~\acme; ls`, `C:\work\app`, ""},
		{"~name is not a home", `cd ~acme; ls`, cwd, ""},
		{"root of the drive", `cd \; ls`, cwd, `C:\`},
		{"root-relative", `cd \work\x; ls`, cwd, `C:\work\x`},
		{"slash-rooted is root-relative on Windows", `cd /c/Users/x; ls`, cwd, `C:\c\Users\x`},
		{"slash-rooted, unknown cwd", `cd /work/x; ls`, "", ""},
		{"unc", `cd \\host\share\proj; ls`, cwd, `\\host\share\proj`},
		{"bare cd goes home or stays: unknown", `cd; ls`, cwd, ""},
		{"variable", `cd $dir; ls`, cwd, ""},
		{"env variable", `Set-Location $env:USERPROFILE; ls`, cwd, ""},
		{"-Path variable", `Set-Location -Path $dir; ls`, cwd, ""},
		{"string with a variable", `cd "C:\work\$name"; ls`, cwd, ""},
		{"cd -", `cd -; ls`, cwd, ""},
		{"wildcard with -Path", `cd C:\work\a*; ls`, cwd, ""},
		{"drive only", `cd D:; ls`, cwd, ""},
		{"drive-relative", `cd D:work; ls`, cwd, ""},
		{"provider path", `cd HKLM:\Software; ls`, cwd, ""},
		{"an option that is not known", `Set-Location -Confirm C:\work; ls`, cwd, ""},
		{"two paths", `cd C:\a C:\b; ls`, cwd, ""},
		{"-StackName", `Push-Location -StackName s C:\work; ls`, cwd, ""},
		{"en dash option", "cd \u2013Path C:\\work; ls", cwd, ""},
		{"cd is the whole script", `cd C:\work`, cwd, ""},
		{"a later cd does not move the first command", `ls; cd C:\work; ls`, cwd, cwd},
		{"two cds", `cd C:\a; cd b; ls`, cwd, `C:\a\b`},
		{"cd in a pipeline stage", `bd list | cd C:\work`, cwd, cwd},
		{"keyword before it", `if ($true) { cd C:\work }; ls`, cwd, ""},
		{"call operator before cd", `& cd C:\work; ls`, cwd, `C:\work`},
		{"posix cwd, posix path", `cd /tmp/x; ls`, "/home/dev/app", "/tmp/x"},
		{"posix cwd, relative", `cd sub; ls`, "/home/dev/app", "/home/dev/app/sub"},
		{"posix cwd, backslash is no separator: unknown", `cd sub\dir; ls`, "/home/dev/app", ""},
		{"posix cwd, home", `cd ~/x; ls`, "/Users/dev/app", "/Users/dev/x"},
	}
	for _, tc := range tests {
		if got := RunDirIn(PowerShell, tc.script, tc.cwd); got != tc.want {
			t.Errorf("%s: RunDirIn(%q, %q) = %q, want %q", tc.name, tc.script, tc.cwd, got, tc.want)
		}
	}
}

// TestPowerShellDirectoryTracking checks the directory each command runs in through the rest
// of a script.
func TestPowerShellDirectoryTracking(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	tests := []struct {
		name, script string
		want         []string
	}{
		{"cd then commands", `bd show a; cd C:\work; bd show b; cd sub; bd show c`, []string{
			cwd + " | bd show a", `C:\work | bd show b`, `C:\work\sub | bd show c`}},
		{"chain", `Set-Location C:\work && bd list`, []string{`C:\work | bd list`}},
		{"unknown cd, then absolute again", `cd $x; bd show a; cd C:\y; bd show b`, []string{
			" | bd show a", `C:\y | bd show b`}},
		{"relative after unknown stays unknown", `cd $x; cd sub; bd show a`, []string{" | bd show a"}},
		{"push and pop", `Push-Location C:\work; bd show a; Pop-Location; bd show b`, []string{
			`C:\work | bd show a`, cwd + " | bd show b"}},
		{"nested pushes", `pushd C:\a; pushd C:\b; popd; bd x; popd; bd y`, []string{
			`C:\a | bd x`, cwd + " | bd y"}},
		{"pop with nothing pushed", `Pop-Location; bd show a`, []string{" | bd show a"}},
		{"pop of a push to an unknown directory", `pushd $x; popd; bd show a`, []string{cwd + " | bd show a"}},
		{"pop with a stack name", `pushd C:\a; Pop-Location -StackName s; bd show a`, []string{" | bd show a"}},
		{"push inside a block stops following the stack", `pushd C:\a; if ($x) { pushd C:\b }; popd; bd show a`, []string{" | bd show a"}},
		{"block without cd keeps the directory", `cd C:\work; if ($x) { bd show a }; bd show b`, []string{
			`C:\work | bd show a`, `C:\work | bd show b`}},
		{"cd in a block is known inside it", `cd C:\work; if ($x) { cd sub; bd show a }; bd show b`, []string{
			`C:\work\sub | bd show a`, " | bd show b"}},
		{"cd in an else branch", `if ($x) { bd show a } else { cd C:\y }; bd show b`, []string{
			cwd + " | bd show a", " | bd show b"}},
		{"cd in a foreach", `foreach ($d in $dirs) { cd $d; bd list }; bd show a`, []string{
			" | bd list", " | bd show a"}},
		{"cd in a nested block", `if ($a) { if ($b) { cd C:\z } ; bd show a }; bd show b`, []string{
			" | bd show a", " | bd show b"}},
		{"cd to a group", `cd (Join-Path $HOME acme); bd show a`, []string{" | bd show a"}},
		{"cd in a group", `(cd C:\z); bd show a`, []string{" | bd show a"}},
		{"cd in a subexpression", `$x = $(cd C:\z); bd show a`, []string{" | bd show a"}},
		{"cd in a script block that is called", `& { cd C:\z; bd show a }; bd show b`, []string{
			`C:\z | bd show a`, " | bd show b"}},
		{"unknown stays unknown after an absolute cd in a block", `if ($a) { cd $q }; cd C:\w; bd show a`, []string{`C:\w | bd show a`}},
	}
	for _, tc := range tests {
		got := cmdLines(commandsIn(PowerShell, tc.script, cwd))
		var bd []string // only the commands under test: the others are scaffolding
		for _, l := range got {
			if strings.Contains(l, "| bd ") {
				bd = append(bd, l)
			}
		}
		if !reflect.DeepEqual(bd, tc.want) {
			t.Errorf("%s: %q\n got %q\nwant %q", tc.name, tc.script, bd, tc.want)
		}
	}
}

func TestPowerShellParse(t *testing.T) {
	ok := model.BeadOK
	const cwd = `C:\Users\dev\app`
	script := "Set-Location 'C:\\Users\\dev\\acme-w'\r\n" +
		"bd show acme-x1y; bd close acme-x1y --reason \"shipped\""
	got := ParseIn(PowerShell, script, cwd, &Result{Output: "acme-x1y: T\n✓ Closed acme-x1y — T: shipped\n"})
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(got), got)
	}
	for i, op := range []model.BeadOp{model.BeadShow, model.BeadClose} {
		if got[i].Op != op || got[i].IDs[0] != "acme-x1y" || got[i].Cwd != `C:\Users\dev\acme-w` {
			t.Errorf("event %d = %+v, want %s acme-x1y in C:\\Users\\dev\\acme-w", i, got[i], op)
		}
	}
	if got[1].Outcome != ok {
		t.Errorf("close outcome = %v, want ok", got[1].Outcome)
	}

	// `bd show x; bd close y` yields both, without a result too.
	got = ParseIn(PowerShell, "bd show acme-a; bd close acme-b", cwd, nil)
	if len(got) != 2 || got[0].IDs[0] != "acme-a" || got[1].IDs[0] != "acme-b" {
		t.Errorf("without a result: %+v", got)
	}

	// The same text read as POSIX loses the backslash path: Parse is unchanged.
	posix := Parse(`cd C:\work; bd show acme-a`, cwd, nil)
	if len(posix) != 1 || posix[0].Cwd == `C:\work` {
		t.Errorf("POSIX read of a PowerShell path: %+v", posix)
	}
	if got := ParseIn(Posix, "bd show acme-a", "/home/dev", nil); !reflect.DeepEqual(got, Parse("bd show acme-a", "/home/dev", nil)) {
		t.Errorf("ParseIn(Posix) differs from Parse: %+v", got)
	}
}
