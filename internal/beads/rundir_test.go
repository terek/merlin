package beads

import "testing"

func TestRunDir(t *testing.T) {
	for _, tc := range []struct {
		name, script, cwd, want string
	}{
		{"no cd", "make test", "/home/dev/acme", "/home/dev/acme"},
		{"no cd, no cwd", "make test", "", ""},
		{"leading absolute cd", "cd /home/dev/acme-w && bd show x-1", "/home/dev/acme", "/home/dev/acme-w"},
		{"absolute cd is cleaned", "cd /home/dev/acme-w/ && ls", "", "/home/dev/acme-w"},
		{"relative cd from a known cwd", "cd sub/dir && go test ./...", "/home/dev/acme", "/home/dev/acme/sub/dir"},
		{"relative cd, unknown cwd", "cd sub && ls", "", ""},
		{"tilde", "cd ~/acme && ls", "/home/dev/other", "/home/dev/acme"},
		{"tilde, unknown home", "cd ~/acme && ls", "/srv/x", ""},
		{"cd with nothing after it", "cd /home/dev/acme", "/srv/x", ""},
		{"cd to a variable", "cd $DIR && ls", "/srv/x", ""},
		{"substitution after cd", "cd /home/dev/acme && echo $(date)", "/srv/x", "/home/dev/acme"},
		{"substitution without cd", "echo $(date)", "/srv/x", "/srv/x"},
		{"cd inside a later command does not move the first", "ls && cd /home/dev/acme && ls", "/srv/x", "/srv/x"},
		{"assignment and wrapper first", "FOO=1 env go test", "/srv/x", "/srv/x"},
		{"empty script", "", "/srv/x", ""},
	} {
		if got := RunDir(tc.script, tc.cwd); got != tc.want {
			t.Errorf("%s: RunDir(%q, %q) = %q, want %q", tc.name, tc.script, tc.cwd, got, tc.want)
		}
	}
}

func TestRunDirWindows(t *testing.T) {
	const cwd = `C:\Users\dev\app`
	for _, tc := range []struct {
		name, script, cwd, want string
	}{
		{"no cd", "make test", cwd, cwd},
		{"no cd keeps cwd as it is", "make test", "C:/Users/dev/app/", "C:/Users/dev/app/"},
		{"absolute cd, quoted backslashes", `cd "C:\Users\dev\app-w" && bd show x-1`, cwd, `C:\Users\dev\app-w`},
		{"absolute cd, forward slashes", "cd C:/Users/dev/app-w/ && ls", cwd, `C:\Users\dev\app-w`},
		{"absolute cd, unknown cwd", `cd 'D:\work' && ls`, "", `D:\work`},
		{"Git Bash drive path", "cd /c/Users/dev/other && ls", cwd, `C:\Users\dev\other`},
		{"Git Bash drive path, other drive", "cd /d/work/x && ls", cwd, `D:\work\x`},
		{"Git Bash drive path, no Windows cwd", "cd /c/Users/dev/other && ls", "", "/c/Users/dev/other"},
		{"Git Bash drive path, posix cwd", "cd /c/Users/dev/other && ls", "/home/dev/app", "/c/Users/dev/other"},
		{"other posix path stays", "cd /tmp/x && ls", cwd, "/tmp/x"},
		{"relative cd", "cd sub/dir && go test ./...", cwd, `C:\Users\dev\app\sub\dir`},
		{"relative cd up", "cd ../other && ls", cwd, `C:\Users\dev\other`},
		{"relative cd, unknown cwd", "cd sub && ls", "", ""},
		{"tilde", "cd ~/acme && ls", cwd, `C:\Users\dev\acme`},
		{"bare tilde", "cd ~ && ls", cwd, `C:\Users\dev`},
		{"bare cd goes home", "cd && ls", cwd, `C:\Users\dev`},
		{"tilde, unknown home", "cd ~/acme && ls", `C:\work\app`, ""},
		{"unc", `cd '\\host\share\proj' && ls`, cwd, `\\host\share\proj`},
		{"cd to a variable", "cd $DIR && ls", cwd, ""},
	} {
		if got := RunDir(tc.script, tc.cwd); got != tc.want {
			t.Errorf("%s: RunDir(%q, %q) = %q, want %q", tc.name, tc.script, tc.cwd, got, tc.want)
		}
	}
}
