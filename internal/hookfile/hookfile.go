// Package hookfile adds and removes Merlin's command hooks in a JSON hooks file, the shape
// Claude Code's settings.json and Codex's hooks.json share:
//
//	{"hooks": {"<Event>": [{"matcher": "…", "hooks": [{"type": "command", "command": "…", "timeout": 2}]}]}}
//
// Edits are spliced into the text, so every other byte of the file stays as it was. Each
// entry runs a wrapper script that execs the merlin binary if it still exists, except on
// Windows, where there may be no sh: there the entry runs the merlin binary itself (see
// Form). The harness packages say where the file and the script are.
package hookfile

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/terek/merlin/internal/fsx"
)

// Form is the shape of the entries Merlin writes.
type Form int

const (
	// FormDefault is the platform's form: FormScript, except on Windows, where it is the
	// File's Native form.
	FormDefault Form = iota
	// FormScript runs the /bin/sh wrapper: {"command": "<script>"}.
	FormScript
	// FormExec runs the merlin binary with no shell (Claude Code's exec form):
	// {"command": "<merlin.exe>", "args": ["hook"]}.
	FormExec
	// FormCommandLine runs a command line, the binary (bare, or & 'path' when it needs
	// quoting) and its arguments, in both "command" and "commandWindows" (Codex, which runs
	// it in PowerShell on Windows): {"command": "<line>", "commandWindows": "<line>"}.
	FormCommandLine
)

// ExeName is the base name, compared without regard to case, by which a native-form entry
// is recognised as Merlin's.
const ExeName = "merlin.exe"

// File describes one harness's hooks file and the entries Merlin keeps in it.
type File struct {
	Path    string   // the JSON file edited
	Script  string   // wrapper script the entries run (FormScript)
	Suffix  string   // a script command ending in it is Merlin's, whatever MERLIN_HOME it was installed under
	Events  []string // events subscribed to, in file order
	Timeout int      // seconds, written into each entry; it only bounds a wedged shell
	Args    string   // what the binary runs with, e.g. "hook"
	Binary  string   // merlin binary recorded in the script or entry; default os.Executable
	// Form is the entry shape; FormDefault means FormScript, or Native on Windows.
	Form Form
	// Native is the harness's form without a shell script (FormExec or FormCommandLine).
	// Entries of this form are recognised whatever Form is; zero recognises only scripts.
	Native Form
}

// withBinary fills in the running binary when none is named, for recognising entries.
func (f File) withBinary() File {
	if f.Binary == "" {
		f.Binary, _ = os.Executable()
	}
	return f
}

// form is the entry shape this File writes.
func (f File) form() Form {
	switch {
	case f.Form != FormDefault:
		return f.Form
	case runtime.GOOS == "windows" && f.Native != FormDefault:
		return f.Native
	}
	return FormScript
}

// Result describes what Install or Uninstall did.
type Result struct {
	Events     []string // events whose entries were added or removed
	BackupPath string   // set when Install backed up an existing file
}

// Changed reports whether the file was modified.
func (r Result) Changed() bool { return len(r.Events) > 0 }

// State of one event's hook.
type State string

const (
	Installed     State = "installed"
	Missing       State = "missing"
	MissingBinary State = "points at a missing binary"
)

// EventStatus is the status of one event.
type EventStatus struct {
	Event  string
	State  State
	Detail string
	// Group and Handler locate the entry when there is one: its matcher group in the
	// event's array and its place in that group's hooks.
	Group, Handler int
}

// Install writes the script (FormScript only) and adds one entry per event to the file,
// leaving every other byte of it alone. It is idempotent. An entry of ours that is not what
// a native form would write now (an old script entry, or the binary moved) is replaced in
// place, so a reinstall never doubles it and Codex's trust is asked for only when the
// entry really changes.
func Install(f File) (Result, error) {
	var res Result
	bin := f.Binary
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return res, fmt.Errorf("locate the merlin binary: %w", err)
		}
		bin = exe
	}
	if !isWindowsPath(bin) || runtime.GOOS == "windows" {
		if abs, err := filepath.Abs(bin); err == nil {
			bin = abs
		}
	}
	f.Binary = bin

	path, err := resolveLink(f.Path)
	if err != nil {
		return res, err
	}
	orig, mode, exists, err := readFile(path)
	if err != nil {
		return res, err
	}
	doc := string(orig)
	if !exists {
		doc = "{\n}\n"
	}
	newDoc, added, err := f.addEntries(doc)
	if err != nil {
		return res, fmt.Errorf("%s: %w", path, err)
	}
	if f.form() == FormScript {
		if err := writeScript(f.Script, bin, f.Args); err != nil {
			return res, err
		}
	}
	if len(added) == 0 {
		return res, nil
	}
	if !exists {
		newDoc = f.createdDocument()
	}
	if exists {
		res.BackupPath = path + ".merlin-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		if err := writeAtomic(res.BackupPath, orig, mode); err != nil {
			return Result{}, fmt.Errorf("backup %s: %w", filepath.Base(path), err)
		}
	}
	if err := writeAtomic(path, []byte(newDoc), mode); err != nil {
		return Result{}, err
	}
	res.Events = added
	return res, nil
}

// Uninstall removes exactly the entries Install added, and the script.
func Uninstall(f File) (Result, error) {
	var res Result
	f = f.withBinary()
	path, err := resolveLink(f.Path)
	if err != nil {
		return res, err
	}
	orig, mode, exists, err := readFile(path)
	if err != nil {
		return res, err
	}
	if exists {
		newDoc, removed, err := f.removeEntries(string(orig))
		if err != nil {
			return res, fmt.Errorf("%s: %w", path, err)
		}
		if len(removed) > 0 {
			if err := writeAtomic(path, []byte(newDoc), mode); err != nil {
				return res, err
			}
			res.Events = removed
		}
	}
	if err := os.Remove(f.Script); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	return res, nil
}

// Status reports, per event, whether a Merlin entry is present and usable.
func Status(f File) ([]EventStatus, error) {
	f = f.withBinary()
	path, err := resolveLink(f.Path)
	if err != nil {
		return nil, err
	}
	orig, _, exists, err := readFile(path)
	if err != nil {
		return nil, err
	}
	doc := string(orig)
	if exists && !json.Valid(orig) {
		return nil, fmt.Errorf("%s: not valid JSON", path)
	}
	out := make([]EventStatus, 0, len(f.Events))
	for _, ev := range f.Events {
		st := EventStatus{Event: ev, State: Missing}
		if exists {
			if m, ok, _ := f.findOwn(doc, ev); ok {
				st.State, st.Group, st.Handler = Installed, m.groupIdx, m.innerIdx
				switch script := strings.TrimSpace(m.command); {
				case m.kind == FormScript && f.form() != FormScript:
					st.State, st.Detail = MissingBinary, "runs the shell script "+script+"; merlin hooks install replaces it"
				case m.kind == FormScript:
					if bin, err := scriptBinary(script); err != nil {
						st.State, st.Detail = MissingBinary, "script unreadable: "+script
					} else if !executable(bin) {
						st.State, st.Detail = MissingBinary, bin
					}
				case !executable(m.program):
					st.State, st.Detail = MissingBinary, m.program
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// --- editing ---

// commandLine is the command a FormCommandLine entry runs: the binary, bare or in
// PowerShell's quoted form (see quoteProgram), then the arguments.
func (f File) commandLine() string { return quoteProgram(f.Binary) + " " + f.Args }

// handler is the text of one entry of ours.
func (f File) handler() string {
	timeout := fmt.Sprintf(`, "timeout": %d}`, f.Timeout)
	switch f.form() {
	case FormExec:
		args := strings.Fields(f.Args)
		for i, a := range args {
			args[i] = quote(a)
		}
		return `{"type": "command", "command": ` + quote(f.Binary) + `, "args": [` + strings.Join(args, ", ") + `]` + timeout
	case FormCommandLine:
		line := quote(f.commandLine())
		return `{"type": "command", "command": ` + line + `, "commandWindows": ` + line + timeout
	}
	return `{"type": "command", "command": ` + quote(f.Script) + timeout
}

func (f File) ownGroup() string { return `{"hooks": [` + f.handler() + `]}` }

func (f File) createdDocument() string {
	var b strings.Builder
	b.WriteString("{\n  \"hooks\": {\n")
	for i, ev := range f.Events {
		b.WriteString("    " + quote(ev) + ": [\n      ")
		b.WriteString(f.ownGroup())
		b.WriteString("\n    ]")
		if i < len(f.Events)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

func (f File) addEntries(doc string) (string, []string, error) {
	root, err := rootOpen(doc)
	if err != nil {
		return "", nil, err
	}
	group := f.ownGroup()
	var added []string
	for _, ev := range f.Events {
		if m, ok, err := f.findOwn(doc, ev); err != nil {
			return "", nil, err
		} else if ok {
			if f.form() != FormScript && !f.current(m) {
				doc = doc[:m.handStart] + f.handler() + doc[m.handEnd:]
				added = append(added, ev)
			}
			continue
		}
		hooks, ok, err := member(doc, root, "hooks")
		switch {
		case err != nil:
			return "", nil, err
		case !ok:
			doc, err = appendItem(doc, root, `"hooks": {`+quote(ev)+`: [`+group+`]}`)
		case doc[hooks] != '{':
			return "", nil, errors.New(`"hooks" is not an object`)
		default:
			arr, ok, err2 := member(doc, hooks, ev)
			switch {
			case err2 != nil:
				return "", nil, err2
			case !ok:
				doc, err = appendItem(doc, hooks, quote(ev)+`: [`+group+`]`)
			case doc[arr] != '[':
				return "", nil, fmt.Errorf("hooks.%s is not an array", ev)
			default:
				doc, err = appendItem(doc, arr, group)
			}
		}
		if err != nil {
			return "", nil, err
		}
		added = append(added, ev)
	}
	return doc, added, nil
}

type ownMatch struct {
	command   string // the "command" as written
	kind      Form   // FormScript, FormExec or FormCommandLine: what the entry is
	program   string // the binary a native entry runs
	winCmd    string // "commandWindows" of a FormCommandLine entry
	handStart int    // offset of the handler object
	handEnd   int
	arrOpen   int // offset of the event array
	groupIdx  int
	innerOpen int // offset of group.hooks array
	innerIdx  int
	ours      int // own hooks in this group
	total     int // all hooks in this group
}

// eventArray returns the offset of the array hooks.<ev>; ok is false when there is none.
func eventArray(doc, ev string) (int, bool, error) {
	root, err := rootOpen(doc)
	if err != nil {
		return 0, false, err
	}
	hooks, ok, err := member(doc, root, "hooks")
	if err != nil || !ok {
		return 0, false, err
	}
	arr, ok, err := member(doc, hooks, ev)
	if err != nil || !ok || doc[arr] != '[' {
		return 0, false, err
	}
	return arr, true, nil
}

// findOwn locates the first Merlin hook under hooks.<ev>.
func (f File) findOwn(doc, ev string) (ownMatch, bool, error) {
	arr, ok, err := eventArray(doc, ev)
	if err != nil || !ok {
		return ownMatch{}, false, err
	}
	groups, err := scan(doc, arr)
	if err != nil {
		return ownMatch{}, false, err
	}
	for gi, g := range groups {
		hk, ok, err := member(doc, g.val, "hooks")
		if err != nil {
			return ownMatch{}, false, err
		}
		if !ok || doc[hk] != '[' {
			continue
		}
		list, err := scan(doc, hk)
		if err != nil {
			return ownMatch{}, false, err
		}
		m := ownMatch{arrOpen: arr, groupIdx: gi, innerOpen: hk, innerIdx: -1, total: len(list)}
		for hi, h := range list {
			c, ok, err := member(doc, h.val, "command")
			if err != nil {
				return ownMatch{}, false, err
			}
			if !ok {
				continue
			}
			cmd, ok := stringAt(doc, c)
			if !ok {
				continue
			}
			own, kind, program := f.recognise(doc, h.val, cmd)
			if !own {
				continue
			}
			m.ours++
			if m.innerIdx < 0 {
				m.innerIdx, m.command, m.kind, m.program = hi, cmd, kind, program
				m.handStart, m.handEnd = h.val, h.end
				if w, ok, _ := member(doc, h.val, "commandWindows"); ok {
					m.winCmd, _ = stringAt(doc, w)
				}
			}
		}
		if m.innerIdx >= 0 {
			return m, true, nil
		}
	}
	return ownMatch{}, false, nil
}

// recognise reports whether the handler object at doc[h] with this command is Merlin's,
// and of which kind. A script entry is recognised by the end of its command, whatever
// MERLIN_HOME it was installed under. A native entry runs a program named merlin.exe,
// wherever it lies, with exactly our arguments: nothing else counts, so another program's
// entry is never taken, and a moved binary is still found.
func (f File) recognise(doc string, h int, cmd string) (own bool, kind Form, program string) {
	if strings.HasSuffix(strings.ReplaceAll(strings.TrimSpace(cmd), `\`, "/"), f.Suffix) {
		return true, FormScript, ""
	}
	want := strings.Fields(f.Args)
	switch f.Native {
	case FormExec:
		a, ok, _ := member(doc, h, "args")
		if !ok || doc[a] != '[' {
			return false, 0, ""
		}
		var args []string
		if json.Unmarshal([]byte(doc[a:valueEnd(doc, a)]), &args) != nil || !slices.Equal(args, want) {
			return false, 0, ""
		}
		if isExeName(cmd) || f.isBinary(cmd) {
			return true, FormExec, cmd
		}
	case FormCommandLine:
		if _, ok, _ := member(doc, h, "args"); ok {
			return false, 0, ""
		}
		prog, rest := splitCommandLine(cmd)
		if (isExeName(prog) || f.isBinary(prog)) && slices.Equal(strings.Fields(rest), want) {
			return true, FormCommandLine, prog
		}
	}
	return false, 0, ""
}

// isBinary reports whether program is the binary being installed, whatever it is named,
// so that a renamed merlin.exe is still found again on a reinstall.
func (f File) isBinary(program string) bool {
	return f.Binary != "" && strings.EqualFold(strings.ReplaceAll(strings.TrimSpace(program), "/", `\`),
		strings.ReplaceAll(f.Binary, "/", `\`))
}

// current reports whether an entry of ours is already what Install would write for
// f.Binary, so that nothing in it changes.
func (f File) current(m ownMatch) bool {
	switch f.form() {
	case FormExec:
		return m.kind == FormExec && m.program == f.Binary
	case FormCommandLine:
		line := f.commandLine()
		return m.kind == FormCommandLine && m.command == line && m.winCmd == line
	}
	return true
}

func (f File) removeEntries(doc string) (string, []string, error) {
	if _, err := rootOpen(doc); err != nil {
		return "", nil, err
	}
	var removed []string
	for _, ev := range f.Events {
		hit := false
		for {
			m, ok, err := f.findOwn(doc, ev)
			if err != nil {
				return "", nil, err
			}
			if !ok {
				break
			}
			hit = true
			if m.ours == m.total {
				doc, err = removeItem(doc, m.arrOpen, m.groupIdx)
			} else {
				doc, err = removeItem(doc, m.innerOpen, m.innerIdx)
			}
			if err != nil {
				return "", nil, err
			}
		}
		if !hit {
			continue
		}
		removed = append(removed, ev)
		var err error
		if doc, err = pruneEmpty(doc, ev); err != nil {
			return "", nil, err
		}
	}
	return doc, removed, nil
}

// pruneEmpty drops hooks.<ev> if it is now an empty array, then hooks if empty.
func pruneEmpty(doc, ev string) (string, error) {
	arr, ok, err := eventArray(doc, ev)
	if err != nil || !ok {
		return doc, err
	}
	if items, err := scan(doc, arr); err != nil || len(items) > 0 {
		return doc, err
	}
	root, err := rootOpen(doc)
	if err != nil {
		return "", err
	}
	hooks, _, err := member(doc, root, "hooks")
	if err != nil {
		return "", err
	}
	if doc, err = removeKey(doc, hooks, ev); err != nil {
		return "", err
	}
	if hooks, _, err = member(doc, root, "hooks"); err != nil {
		return "", err
	}
	if items, err := scan(doc, hooks); err != nil || len(items) > 0 {
		return doc, err
	}
	return removeKey(doc, root, "hooks")
}

func removeKey(doc string, open int, key string) (string, error) {
	items, err := scan(doc, open)
	if err != nil {
		return "", err
	}
	for i, it := range items {
		if it.key == key {
			return removeItem(doc, open, i)
		}
	}
	return doc, nil
}

// --- files ---

func resolveLink(path string) (string, error) {
	p, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	return p, err
}

func readFile(path string) (data []byte, mode fs.FileMode, exists bool, err error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0o600, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	data, err = fsx.ReadFile(path)
	if err != nil {
		return nil, 0, false, err
	}
	return data, st.Mode().Perm(), true, nil
}

// writeAtomic replaces path by writing a temp file beside it and renaming.
func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return fsx.Rename(tmp, path)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func shellUnquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
	}
	return strings.ReplaceAll(s, `'\''`, "'")
}

const binPrefix = "BIN="

func writeScript(path, bin, args string) error {
	body := "#!/bin/sh\n" +
		"# Written by `merlin hooks install`. Silent, always exits 0.\n" +
		binPrefix + shellQuote(bin) + "\n" +
		"if [ -x \"$BIN\" ]; then\n" +
		"  exec \"$BIN\" " + args + " >/dev/null 2>&1\n" +
		"fi\n" +
		"exit 0\n"
	if cur, err := os.ReadFile(path); err == nil && string(cur) == body {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm() == 0o755 {
			return nil
		}
	}
	return writeAtomic(path, []byte(body), 0o755)
}

// scriptBinary returns the merlin binary recorded in a script.
func scriptBinary(script string) (string, error) {
	f, err := os.Open(script)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := sc.Text(); strings.HasPrefix(line, binPrefix) {
			return shellUnquote(strings.TrimPrefix(line, binPrefix)), nil
		}
	}
	return "", errors.New("no binary recorded")
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && isExecutable(runtime.GOOS, st.Mode(), path)
}

// isExecutable says whether a file of this mode can be run as a program on goos: Windows
// never sets the execute bits, so a regular file named *.exe counts there.
func isExecutable(goos string, mode fs.FileMode, path string) bool {
	if !mode.IsRegular() {
		return false
	}
	if goos == "windows" {
		return strings.EqualFold(winExt(path), ".exe")
	}
	return mode.Perm()&0o111 != 0
}

// winBase is the last element of a path written with / or \ separators.
func winBase(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func winExt(p string) string {
	b := winBase(p)
	if i := strings.LastIndexByte(b, '.'); i >= 0 {
		return b[i:]
	}
	return ""
}

// isExeName reports whether the program path is a file named merlin.exe.
func isExeName(program string) bool {
	return strings.EqualFold(winBase(strings.TrimSpace(program)), ExeName)
}

// isWindowsPath reports whether p is written as an absolute Windows path (C:\x, C:/x or \\host\x).
func isWindowsPath(p string) bool {
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
		return true
	}
	return strings.HasPrefix(p, `\\`)
}

// quoteProgram writes a program path at the start of a Codex command line.
//
// Codex (rust-v0.179.0 and main) runs a hook through the session's shell, which on Windows
// defaults to PowerShell: powershell -NoProfile -Command "<line>\nif ($?) { exit 0 }...".
// cmd.exe (cmd.exe /C "<line>") is only the fallback. In PowerShell a line that starts with
// a double-quoted path followed by arguments is a parse error, and a path in single quotes
// needs a leading &, which cmd.exe does not understand. So a path is written bare when it
// is safe unquoted in both shells, which is decided by an allowlist: a drive letter or UNC
// start, then only letters, digits and \ : . _ - ~ /. Any other path is written in
// PowerShell's form, & 'path', with each single quote doubled (PowerShell also takes the
// curly quotes U+2018 to U+201B as single quotes, so those are doubled too).
func quoteProgram(p string) string {
	if bareSafe(p) {
		return p
	}
	var b strings.Builder
	b.WriteString("& '")
	for _, r := range p {
		b.WriteRune(r)
		if isSingleQuote(r) {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// isSingleQuote reports whether PowerShell reads r as a single quote.
func isSingleQuote(r rune) bool {
	return r == '\'' || r == '\u2018' || r == '\u2019' || r == '\u201a' || r == '\u201b'
}

// bareSafe reports whether a program path runs unquoted, and unchanged, in PowerShell and
// cmd.exe alike.
func bareSafe(p string) bool {
	if !isWindowsPath(p) {
		return false
	}
	for i, r := range p {
		switch {
		case r == ':' && i == 1:
		case r == ':':
			return false
		case r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'):
		case r == '\\' || r == '.' || r == '_' || r == '-' || r == '~' || r == '/':
		case r >= 0x80 && unicode.IsLetter(r):
		default:
			return false
		}
	}
	return true
}

// splitCommandLine splits a command line into its program and the rest. The program is
// written bare, in PowerShell's form (& 'path', quotes doubled; undone here) or in double
// quotes (what older versions wrote, which PowerShell cannot run).
func splitCommandLine(s string) (program, rest string) {
	prog, rest, _ := parseCommandLine(s)
	return prog, rest
}

// parseCommandLine is splitCommandLine that also says whether the program was written in
// double quotes.
func parseCommandLine(s string) (program, rest string, doubleQuoted bool) {
	s = strings.TrimSpace(s)
	if t := strings.TrimLeft(strings.TrimPrefix(s, "&"), " \t"); strings.HasPrefix(s, "&") && t != s[1:] {
		if q, size := utf8.DecodeRuneInString(t); isSingleQuote(q) {
			var b strings.Builder
			for i := size; i < len(t); {
				r, n := utf8.DecodeRuneInString(t[i:])
				if isSingleQuote(r) {
					if next, m := utf8.DecodeRuneInString(t[i+n:]); next == r {
						b.WriteRune(r)
						i += n + m
						continue
					}
					tail := t[i+n:]
					if tail != "" && tail[0] != ' ' && tail[0] != '\t' {
						return s, "", false // PowerShell would not read this as a program and arguments
					}
					return b.String(), strings.TrimSpace(tail), false
				}
				b.WriteRune(r)
				i += n
			}
			return b.String(), "", false
		}
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			return s[1 : end+1], strings.TrimSpace(s[end+2:]), true
		}
		return s[1:], "", true
	}
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimSpace(s[i+1:]), false
	}
	return s, "", false
}
