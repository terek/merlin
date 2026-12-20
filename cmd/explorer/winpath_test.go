package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/terek/merlin/internal/model"
)

func TestTildeIn(t *testing.T) {
	for _, c := range []struct {
		name, home, path string
		fold             bool
		want             string
	}{
		{"posix home", "/Users/x", "/Users/x/.merlin/merlin.log", false, "~/.merlin/merlin.log"},
		{"posix is the home", "/Users/x", "/Users/x", false, "~"},
		{"posix sibling prefix", "/Users/x", "/Users/xy/a", false, "/Users/xy/a"},
		{"posix root home", "/", "/a", false, "/a"},
		{"posix case matters", "/Users/x", "/users/x/a", true, "/users/x/a"},
		{"windows", `C:\Users\dev`, `C:\Users\dev\.merlin\merlin.log`, false, `~\.merlin\merlin.log`},
		{"windows slashes", `C:\Users\dev`, `C:/Users/dev/.merlin`, false, `~\.merlin`},
		{"windows home with slashes", `C:/Users/dev`, `C:\Users\dev\a b`, false, `~\a b`},
		{"windows is the home", `C:\Users\dev`, `C:\Users\dev\`, false, "~"},
		{"windows sibling prefix", `C:\Users\dev`, `C:\Users\dev2\a`, false, `C:\Users\dev2\a`},
		{"windows other drive", `C:\Users\dev`, `D:\Users\dev\a`, false, `D:\Users\dev\a`},
		{"windows case, not a Windows host", `C:\Users\dev`, `C:\users\DEV\a`, false, `C:\users\DEV\a`},
		{"windows case, Windows host", `C:\Users\dev`, `c:\users\DEV\a`, true, `~\a`},
		{"windows drive root home", `C:\`, `C:\a`, true, `C:\a`},
		{"windows path, posix text", `C:\Users\dev`, "/Users/dev/a", true, "/Users/dev/a"},
		{"windows UNC home", `\\host\share\dev`, `\\host\share\dev\x`, true, `~\x`},
	} {
		if got := tildeIn(c.home, c.path, c.fold); got != c.want {
			t.Errorf("%s: tildeIn(%q, %q, %v) = %q, want %q", c.name, c.home, c.path, c.fold, got, c.want)
		}
	}
}

func TestLastElemBothForms(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b": "b", "/a/b/": "b", "/": "/", "": "/", "app": "app", "/a b/it's": "it's", `/a\b`: `a\b`,
		`C:\Users\dev\app`: "app", `C:/Users/dev/app`: "app", `C:\Users\dev\my app`: "my app", `C:\a/b\c'd`: "c'd",
		`C:\`: `C:\`, `c:/`: `C:\`, `\\host\share\x\y`: "y", `\\host\share`: `\\host\share\`, `C:\a\`: "a",
	} {
		if got := lastElem(in); got != want {
			t.Errorf("lastElem(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectLabelsWindows(t *testing.T) {
	got := projectLabels([]string{
		`C:\w\acme\app`, `C:\w\beta\app`, `D:/w/web`, `C:\Users\dev\my app`, `\\host\share\x\tool`, `C:\`,
		"/a/x/app", "/a/z/web",
	})
	want := map[string]string{
		`C:\w\acme\app`: "acme/app", `C:\w\beta\app`: "beta/app", `D:/w/web`: "web", `C:\Users\dev\my app`: "my app",
		`\\host\share\x\tool`: "tool", `C:\`: `C:\`, "/a/x/app": "app", "/a/z/web": "web",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projectLabels = %v, want %v", got, want)
	}
	// Case and slash direction do not separate two Windows projects.
	got = projectLabels([]string{`C:\Work\App`, `d:/work/app`})
	if got[`C:\Work\App`] != `C:\Work\App` || got[`d:/work/app`] != `D:\work\app` {
		t.Errorf("same tail, case apart: %v", got)
	}
}

func TestResolveProjectWindows(t *testing.T) {
	w := &world{}
	for _, p := range []string{`C:\Users\dev\my app`, `C:\Users\dev\it's`, `C:\w\acme\app`, `D:/w/beta/app`, `\\host\share\x\tool`, "/srv/app", "/srv/web"} {
		w.sessions = append(w.sessions, &model.SessionDigest{Project: p, ProjectKey: "k-" + p})
	}
	for arg, want := range map[string]string{
		"tool": `\\host\share\x\tool`, "x/tool": `\\host\share\x\tool`, `x\tool`: `\\host\share\x\tool`,
		"my app": `C:\Users\dev\my app`, `dev\my app`: `C:\Users\dev\my app`, "DEV/MY APP": `C:\Users\dev\my app`, "it's": `C:\Users\dev\it's`,
		`C:\Users\dev\my app`: `C:\Users\dev\my app`, `c:/users/dev/my app\`: `C:\Users\dev\my app`, `C:/Users/dev/my app/`: `C:\Users\dev\my app`,
		`acme/app`: `C:\w\acme\app`, `acme\app`: `C:\w\acme\app`, `\acme\app`: `C:\w\acme\app`, `d:\w\beta\app`: `D:/w/beta/app`,
		"web": "/srv/web", "/srv/web": "/srv/web", "srv/app": "/srv/app", "": "",
	} {
		got, err := w.resolveProject(arg)
		if err != nil || got != want {
			t.Errorf("resolveProject(%q) = %q, %v; want %q", arg, got, err, want)
		}
	}
	_, err := w.resolveProject("app")
	if err == nil || !strings.Contains(err.Error(), "matches 3 projects") {
		t.Errorf("app: %v", err)
	}
	for _, arg := range []string{"nothing", `C:\Users\dev`, "dev", `E:\w\acme\app`} {
		got, err := w.resolveProject(arg)
		if arg == "dev" {
			// "dev" is the last element of nothing: it is only a middle one.
			if err == nil {
				t.Errorf("resolveProject(%q) = %q", arg, got)
			}
			continue
		}
		if err == nil {
			t.Errorf("resolveProject(%q) = %q, want an error", arg, got)
		}
	}
}

func TestPSQuoteAndWindowsResume(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\dev\app`: `'C:\Users\dev\app'`, `C:\Users\dev\my app`: `'C:\Users\dev\my app'`, `C:\it's`: `'C:\it''s'`,
		"C:\\a\u2018b": "'C:\\a\u2018\u2018b'", "C:\\a\u201bb\u2019": "'C:\\a\u201b\u201bb\u2019\u2019'", "C:\\a\u201cb": "'C:\\a\u201cb'",
		`C:\$x;y`: `'C:\$x;y'`,
	} {
		if got := psQuote(in); got != want {
			t.Errorf("psQuote(%q) = %q, want %q", in, got, want)
		}
	}
	if got, want := resumeCommand("claude", `C:\Users\dev\my app`, "id1"), `Set-Location -LiteralPath 'C:\Users\dev\my app'; claude --resume id1`; got != want {
		t.Errorf("claude resume = %q, want %q", got, want)
	}
	if got, want := resumeCommand("codex", `C:/Users/it's`, "id2"), `Set-Location -LiteralPath 'C:/Users/it''s'; codex resume id2`; got != want {
		t.Errorf("codex resume = %q, want %q", got, want)
	}
	if got, want := resumeCommand("claude", `\\host\share\x`, "id1"), `Set-Location -LiteralPath '\\host\share\x'; claude --resume id1`; got != want {
		t.Errorf("unc resume = %q, want %q", got, want)
	}
	if got := resumeCommand("claude", "/p/it's", "id1"); got != `cd '/p/it'\''s' && claude --resume id1` {
		t.Errorf("posix resume = %q", got)
	}
	if got := resumeCommand("zed", `C:\p`, "id3"); got != "" {
		t.Errorf("unlisted harness = %q", got)
	}
}
