// Package xpath handles the file paths that sessions record, whatever machine wrote them.
//
// A transcript names its files in the form of the machine that ran the session, so a digest
// cannot ask the host: package filepath would read a Windows session differently on macOS
// and on Windows. Package path knows only the POSIX form. This package decides by the form of
// the path itself, so a Windows session parses the same everywhere.
//
// There are two forms. A Windows form is a drive path (`C:\a\b`, `C:/a/b`, mixed separators)
// or a UNC path (`\\host\share\x`, also `\\?\C:\x` and `\\?\UNC\host\share\x`); either
// separator is accepted and the drive letter is case-insensitive. Everything else is the
// POSIX form, and every function treats it exactly as package path does: a backslash in a
// POSIX name stays an ordinary byte. `C:foo` (drive-relative), `\foo` and `//host/share` are
// POSIX-form relative or absolute paths by this rule, so `C:foo` and `\foo` are not absolute.
//
// Clean gives one canonical spelling of a Windows path: backslashes, an upper-case drive
// letter, no empty, "." or ".." elements, and the root kept as `C:\` or `\\host\share\`. The
// rest of the path keeps its case, although Windows ignores case: two spellings that differ
// only in case stay two directories. Folding them would be a guess about the file system, and
// a digest may not guess; the drive letter is folded because it is the one part that is
// case-insensitive everywhere.
//
// Git Bash writes `/c/Users/dev` for `C:\Users\dev`. That is a directory called c on Linux,
// so FromGitBash translates it only when the session's own recorded working directory is a
// Windows path, never from the path alone.
package xpath

import (
	"path"
	"strings"
)

func isSep(c byte) bool { return c == '/' || c == '\\' }

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// parse splits a Windows-form path into its canonical root (`C:\` or `\\host\share\`) and the
// rest, in the original spelling. ok is false for the POSIX form.
func parse(p string) (root, rest string, ok bool) {
	if len(p) >= 3 && isLetter(p[0]) && p[1] == ':' && isSep(p[2]) {
		return string(upper(p[0])) + `:\`, p[3:], true
	}
	if !strings.HasPrefix(p, `\\`) {
		return "", "", false
	}
	q := p[2:]
	if strings.HasPrefix(q, `?\`) { // \\?\C:\x and \\?\UNC\host\share\x
		q = q[2:]
		if len(q) >= 3 && isLetter(q[0]) && q[1] == ':' && isSep(q[2]) {
			return string(upper(q[0])) + `:\`, q[3:], true
		}
		after, found := strings.CutPrefix(q, `UNC\`)
		if !found {
			return "", "", false
		}
		q = after
	}
	host, q, found := cutSep(q)
	if !found || host == "" || host == "?" || host == "." {
		return "", "", false
	}
	share, rest, _ := cutSep(q)
	if share == "" {
		return "", "", false
	}
	return `\\` + host + `\` + share + `\`, rest, true
}

// cutSep cuts s at its first separator of either kind.
func cutSep(s string) (before, after string, found bool) {
	for i := 0; i < len(s); i++ {
		if isSep(s[i]) {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// elems splits the rest of a Windows path into its elements, resolving "." and "..": a ".."
// at the root stays at the root.
func elems(rest string) []string {
	var out []string
	for len(rest) > 0 {
		var e string
		e, rest, _ = cutSep(rest)
		switch e {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, e)
		}
	}
	return out
}

// IsWindows reports whether p is a Windows-form path: a drive path or a UNC path.
func IsWindows(p string) bool {
	_, _, ok := parse(p)
	return ok
}

// IsAbs reports whether p is absolute: a rooted POSIX path or a Windows drive or UNC path.
// `C:foo` and `\foo` are not absolute.
func IsAbs(p string) bool {
	return path.IsAbs(p) || IsWindows(p)
}

// Clean returns the shortest equivalent of p: path.Clean for the POSIX form, and for a
// Windows form its canonical spelling (see the package comment).
func Clean(p string) string {
	root, rest, ok := parse(p)
	if !ok {
		return path.Clean(p)
	}
	return root + strings.Join(elems(rest), `\`)
}

// Dir is the directory of p: path.Dir for the POSIX form; for a Windows form the cleaned
// path without its last element, the root for a path directly under it or at it.
func Dir(p string) string {
	root, rest, ok := parse(p)
	if !ok {
		return path.Dir(p)
	}
	es := elems(rest)
	if len(es) > 0 {
		es = es[:len(es)-1]
	}
	return root + strings.Join(es, `\`)
}

// Base is the last element of p: path.Base for the POSIX form; for a Windows form the last
// element of the cleaned path, or `\` for a root.
func Base(p string) string {
	_, rest, ok := parse(p)
	if !ok {
		return path.Base(p)
	}
	if es := elems(rest); len(es) > 0 {
		return es[len(es)-1]
	}
	return `\`
}

// Join joins path elements and cleans the result. The first non-empty element decides the
// form: with a Windows base the elements are joined with backslashes, and "/" in them is a
// separator too (`C:\app` and `src/x.go` give `C:\app\src\x.go`); otherwise it is path.Join,
// whatever the other elements look like. Like path.Join it does not treat a later absolute
// element as a new root.
func Join(el ...string) string {
	for i, e := range el {
		if e == "" {
			continue
		}
		if !IsWindows(e) {
			break
		}
		var nonEmpty []string
		for _, x := range el[i:] {
			if x != "" {
				nonEmpty = append(nonEmpty, x)
			}
		}
		return Clean(strings.Join(nonEmpty, `\`))
	}
	return path.Join(el...)
}

// Home is the home directory dir is under, "" when it is under none: /Users/<name>,
// /home/<name> and /root as they are spelled, and <drive>:\Users\<name> (spelled as Clean
// would, the name's case kept). It never reads the host.
func Home(dir string) string {
	if root, rest, ok := parse(dir); ok {
		if !strings.HasSuffix(root, `:\`) {
			return ""
		}
		es := elems(rest)
		if len(es) >= 2 && strings.EqualFold(es[0], "Users") {
			return root + es[0] + `\` + es[1]
		}
		return ""
	}
	for _, base := range []string{"/Users/", "/home/"} {
		if rest, ok := strings.CutPrefix(dir, base); ok {
			if name, _, _ := strings.Cut(rest, "/"); name != "" {
				return base + name
			}
		}
	}
	if dir == "/root" || strings.HasPrefix(dir, "/root/") {
		return "/root"
	}
	return ""
}

// FromGitBash turns a path a Git Bash script wrote (`/c/Users/dev`) into the Windows path it
// names (`C:\Users\dev`), when cwd, the session's own recorded working directory, is a Windows
// path. Without that evidence, and for any other path, p is returned as it is: on Linux
// /c/Users is an ordinary directory.
func FromGitBash(p, cwd string) string {
	if len(p) < 2 || p[0] != '/' || !isLetter(p[1]) || (len(p) > 2 && p[2] != '/') || !IsWindows(cwd) {
		return p
	}
	return Clean(string(p[1]) + ":" + `\` + p[min(3, len(p)):])
}

// Slash is p in a form where "/" separates and substrings such as "/.claude/skills/" can be
// searched: the cleaned path with forward slashes for a Windows form, p itself otherwise.
func Slash(p string) string {
	if !IsWindows(p) {
		return p
	}
	return strings.ReplaceAll(Clean(p), `\`, "/")
}
