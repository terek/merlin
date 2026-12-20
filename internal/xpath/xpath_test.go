package xpath

import (
	"path"
	"testing"
)

// posixPaths are POSIX-form inputs, some of them odd. Every function must give what package
// path gives for them.
var posixPaths = []string{
	"", ".", "..", "/", "//", "/a", "/a/", "/a/b", "/a//b", "/a/./b", "/a/b/..", "/a/../..", "/../a",
	"a", "a/b", "a/b/", "./a", "../a", "a/../b",
	"/Users/dev/app/x.go", "/home/dev", "/root", "/c/Users/dev", "/c",
	`a\b`, `/a\b/c`, `\foo`, `\foo\bar`, `/home/dev/we\ird.go`, "C:foo", "C:", `C:foo\bar`, "//host/share/x",
	`\`, `\\`, `\\host`, `\\host\`, `\\?\x`, `\\.\C:\x`, "C", "1:/x", "é/ü", " ", "/a b/c d",
}

func TestPosixFormMatchesPackagePath(t *testing.T) {
	for _, p := range posixPaths {
		if IsWindows(p) {
			t.Errorf("IsWindows(%q) = true", p)
		}
		if got, want := IsAbs(p), path.IsAbs(p); got != want {
			t.Errorf("IsAbs(%q) = %v, want %v", p, got, want)
		}
		if got, want := Clean(p), path.Clean(p); got != want {
			t.Errorf("Clean(%q) = %q, want %q", p, got, want)
		}
		if got, want := Dir(p), path.Dir(p); got != want {
			t.Errorf("Dir(%q) = %q, want %q", p, got, want)
		}
		if got, want := Base(p), path.Base(p); got != want {
			t.Errorf("Base(%q) = %q, want %q", p, got, want)
		}
		if got := Slash(p); got != p {
			t.Errorf("Slash(%q) = %q", p, got)
		}
		if got := FromGitBash(p, "/home/dev"); got != p {
			t.Errorf("FromGitBash(%q, posix cwd) = %q", p, got)
		}
		for _, q := range posixPaths {
			if got, want := Join(p, q), path.Join(p, q); got != want {
				t.Errorf("Join(%q, %q) = %q, want %q", p, q, got, want)
			}
		}
		if got, want := Join(p, "x", "", "y/z"), path.Join(p, "x", "", "y/z"); got != want {
			t.Errorf("Join(%q, x, ...) = %q, want %q", p, got, want)
		}
	}
	if got, want := Join(), path.Join(); got != want {
		t.Errorf("Join() = %q", got)
	}
	// A POSIX base joins whatever follows with path.Join, even a Windows-looking element.
	if got, want := Join("/a", `C:\x`), path.Join("/a", `C:\x`); got != want {
		t.Errorf("Join(/a, C:\\x) = %q, want %q", got, want)
	}
	if got, want := Join("", "a"), path.Join("", "a"); got != want {
		t.Errorf("Join(\"\", a) = %q, want %q", got, want)
	}
}

func TestWindowsForms(t *testing.T) {
	for _, tc := range []struct {
		in, clean, dir, base string
		abs                  bool
	}{
		{`C:\a\b`, `C:\a\b`, `C:\a`, "b", true},
		{`C:/a/b`, `C:\a\b`, `C:\a`, "b", true},
		{`c:\a\b`, `C:\a\b`, `C:\a`, "b", true},
		{`C:\a/b\c`, `C:\a\b\c`, `C:\a\b`, "c", true},
		{`C:/a//b/`, `C:\a\b`, `C:\a`, "b", true},
		{`C:\a\.\b\..\c`, `C:\a\c`, `C:\a`, "c", true},
		{`C:\..\a`, `C:\a`, `C:\`, "a", true},
		{`C:\`, `C:\`, `C:\`, `\`, true},
		{`C:/`, `C:\`, `C:\`, `\`, true},
		{`C:\a`, `C:\a`, `C:\`, "a", true},
		{`C:\Users\Dev\App\X.go`, `C:\Users\Dev\App\X.go`, `C:\Users\Dev\App`, "X.go", true}, // case kept
		{`\\host\share\x`, `\\host\share\x`, `\\host\share\`, "x", true},
		{`\\host\share`, `\\host\share\`, `\\host\share\`, `\`, true},
		{`\\host\share\`, `\\host\share\`, `\\host\share\`, `\`, true},
		{`\\host/share/a/b`, `\\host\share\a\b`, `\\host\share\a`, "b", true},
		{`\\host\share\a\..\..\b`, `\\host\share\b`, `\\host\share\`, "b", true},
		{`\\?\C:\a\b`, `C:\a\b`, `C:\a`, "b", true},
		{`\\?\UNC\host\share\x`, `\\host\share\x`, `\\host\share\`, "x", true},
	} {
		if !IsWindows(tc.in) {
			t.Errorf("IsWindows(%q) = false", tc.in)
		}
		if got := IsAbs(tc.in); got != tc.abs {
			t.Errorf("IsAbs(%q) = %v", tc.in, got)
		}
		if got := Clean(tc.in); got != tc.clean {
			t.Errorf("Clean(%q) = %q, want %q", tc.in, got, tc.clean)
		}
		if got := Dir(tc.in); got != tc.dir {
			t.Errorf("Dir(%q) = %q, want %q", tc.in, got, tc.dir)
		}
		if got := Base(tc.in); got != tc.base {
			t.Errorf("Base(%q) = %q, want %q", tc.in, got, tc.base)
		}
		if got := Clean(Clean(tc.in)); got != tc.clean {
			t.Errorf("Clean is not idempotent on %q: %q", tc.in, got)
		}
	}
}

func TestNotAbsolute(t *testing.T) {
	for _, p := range []string{`C:foo`, `C:`, `\foo`, `\foo\bar`, `foo\bar`, `src/x.go`, ``, `\\host`, `\\host\`} {
		if IsAbs(p) {
			t.Errorf("IsAbs(%q) = true", p)
		}
	}
	for _, p := range []string{"/a", "/c/Users", `C:\`, `c:/x`, `\\h\s`} {
		if !IsAbs(p) {
			t.Errorf("IsAbs(%q) = false", p)
		}
	}
}

func TestJoin(t *testing.T) {
	for _, tc := range []struct {
		el   []string
		want string
	}{
		{[]string{`C:\app`, "src/x.go"}, `C:\app\src\x.go`},
		{[]string{`C:\app`, `src\x.go`}, `C:\app\src\x.go`},
		{[]string{`C:/app/`, "..", "lib"}, `C:\lib`},
		{[]string{`c:\app`, "."}, `C:\app`},
		{[]string{`C:\app`, ""}, `C:\app`},
		{[]string{"", `C:\app`, "x"}, `C:\app\x`},
		{[]string{`C:\app`, "/x"}, `C:\app\x`},
		{[]string{`C:\app`, "a", "b/c"}, `C:\app\a\b\c`},
		{[]string{`\\host\share\d`, "x"}, `\\host\share\d\x`},
		{[]string{`C:\`, "x"}, `C:\x`},
		{[]string{`C:\app`, `..\..\..`}, `C:\`},
		{[]string{"app", `C:\x`}, `app/C:\x`},
	} {
		if got := Join(tc.el...); got != tc.want {
			t.Errorf("Join(%q) = %q, want %q", tc.el, got, tc.want)
		}
	}
}

func TestHome(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/Users/dev/app", "/Users/dev"},
		{"/Users/dev", "/Users/dev"},
		{"/Users/", ""},
		{"/Users", ""},
		{"/home/dev/x/y", "/home/dev"},
		{"/home//x", ""},
		{"/root", "/root"},
		{"/root/x", "/root"},
		{"/rootx", ""},
		{"/srv/x", ""},
		{"", ""},
		{`C:\Users\dev\app`, `C:\Users\dev`},
		{`C:\Users\dev`, `C:\Users\dev`},
		{`c:/Users/dev/app/x`, `C:\Users\dev`},
		{`D:\users\Dev`, `D:\users\Dev`},
		{`C:\Users`, ""},
		{`C:\Users\`, ""},
		{`C:\work\app`, ""},
		{`C:\`, ""},
		{`\\host\share\Users\dev`, ""},
		{`Users\dev`, ""},
	} {
		if got := Home(tc.in); got != tc.want {
			t.Errorf("Home(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFromGitBash(t *testing.T) {
	win, posix := `C:\Users\dev\app`, "/home/dev/app"
	for _, tc := range []struct{ p, cwd, want string }{
		{"/c/Users/dev", win, `C:\Users\dev`},
		{"/c/Users/dev/", win, `C:\Users\dev`},
		{"/d/work/../x", win, `D:\x`},
		{"/C/Users", win, `C:\Users`},
		{"/c", win, `C:\`},
		{"/c/", win, `C:\`},
		{"/c/Users/dev", `C:/Users/dev/app`, `C:\Users\dev`},
		{"/c/Users/dev", `\\host\share\app`, `C:\Users\dev`},
		{"/c/Users/dev", posix, "/c/Users/dev"}, // an ordinary directory on Linux
		{"/c/Users/dev", "", "/c/Users/dev"},    // no evidence
		{"/c/Users/dev", "C:foo", "/c/Users/dev"},
		{"/cache/x", win, "/cache/x"},
		{"/tmp/x", win, "/tmp/x"},
		{"/usr/bin", win, "/usr/bin"},
		{"/", win, "/"},
		{"c/Users", win, "c/Users"},
		{`C:\x`, win, `C:\x`},
		{"relative", win, "relative"},
		{"", win, ""},
	} {
		if got := FromGitBash(tc.p, tc.cwd); got != tc.want {
			t.Errorf("FromGitBash(%q, %q) = %q, want %q", tc.p, tc.cwd, got, tc.want)
		}
	}
}

func TestSlash(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`C:\Users\dev\.claude\skills\x\SKILL.md`, "C:/Users/dev/.claude/skills/x/SKILL.md"},
		{`c:/a//b`, "C:/a/b"},
		{`\\host\share\a`, "//host/share/a"},
		{"/home/dev/.claude/x", "/home/dev/.claude/x"},
		{`src\x.go`, `src\x.go`},
	} {
		if got := Slash(tc.in); got != tc.want {
			t.Errorf("Slash(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
