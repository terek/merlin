package beads

import (
	"strings"

	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/xpath"
)

// Shell is the language a script is written in. The zero value is the POSIX shell, so a caller
// that does not know better reads a script exactly as it always has.
type Shell int

const (
	// Posix is sh, bash and zsh: Claude Code's Bash tool, Codex's `<shell> -c`, Pi's bash.
	Posix Shell = iota
	// PowerShell is Windows PowerShell 5.1 and pwsh 7: Claude Code's PowerShell tool and a
	// Codex argv that starts with powershell or pwsh.
	PowerShell
)

// ParseIn is Parse for a script of the given shell.
func ParseIn(sh Shell, script, cwd string, res *Result) []model.BeadEvent {
	return parse(sh, script, cwd, res)
}

// RunDirIn is RunDir for a script of the given shell.
func RunDirIn(sh Shell, script, cwd string) string {
	if cmds := commandsIn(sh, script, cwd); len(cmds) > 0 {
		return cmds[0].cwd
	}
	return ""
}

func commandsIn(sh Shell, script, cwd string) []command {
	if sh == PowerShell {
		return psCommands(script, cwd)
	}
	return commands(script, cwd)
}

// psStep is what the lexer finds in a script: a statement (the words of one command), or the
// start or end of a nested part (a script block, a parenthesised group, $( ), @( )).
type psStep struct {
	words       []string
	open, close bool
}

// psLexer splits a PowerShell script into statements of words. It is a recogniser, not a
// PowerShell: it understands what decides where a command and its arguments start and end,
// and keeps a '$' in every word whose value it cannot know (a variable, a subexpression, a
// splat), as the POSIX lexer does.
//
//   - Statements end at a newline, `;`, `|`, `||`, `&&` and a `&` after a word. A `&` or `.`
//     at the start of a statement is the call operator and is dropped.
//   - A backtick escapes the next character; a backtick at the end of a line joins it to the
//     next one. `#` starts a comment where a word could start, and <# ... #> is a block comment.
//   - '...' has no expansion and a doubled quote is a quote; "..." has backtick
//     escapes, a doubled quote is a quote, and
//     every `$` in it stays in the word. @' '@ and @" "@ here-strings are one word.
//   - A backslash is an ordinary character.
//   - Redirections (>, >>, 2>, *>, >&1) are dropped with their target.
//   - ( ), $( ), @( ) and { } start a nested part: its statements are listed, between an open
//     and a close step, before the statement that holds it, and a group in a word leaves a '$'
//     in its place. @{ } (a hashtable) is skipped and leaves a '$'.
type psLexer struct {
	s        string
	i        int
	steps    []psStep
	cur      []string
	word     strings.Builder
	inWord   bool
	skipNext bool // the next word is the target of a redirection
}

func (l *psLexer) peek(k int) byte {
	if l.i+k < len(l.s) {
		return l.s[l.i+k]
	}
	return 0
}

// run lexes until the end of the script or, in a nested part, its closing stop byte.
func (l *psLexer) run(stop byte) {
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case stop != 0 && c == stop:
			l.i++
			l.endCmd()
			return
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.endWord()
			l.i++
		case c == '\n' || c == ';' || c == '|':
			l.endCmd()
			l.i++
		case c == '&':
			switch {
			case l.peek(1) == '&':
				l.endCmd()
				l.i += 2
			case len(l.cur) == 0 && !l.inWord:
				l.i++ // the call operator: the next word is the command
			default:
				l.endCmd() // pwsh 7's background operator
				l.i++
			}
		case c == '>':
			l.redirect()
		case c == '<' && l.peek(1) == '#' && !l.inWord:
			l.blockComment()
		case c == '#' && !l.inWord:
			for l.i < len(l.s) && l.s[l.i] != '\n' {
				l.i++
			}
		case c == '\'':
			l.squote()
		case c == '"':
			l.dquote()
		case c == '`':
			l.escape()
		case c == '$':
			l.dollar()
		case c == '@':
			l.at()
		case c == '(':
			l.endWord()
			l.i++
			l.group(')')
			l.addWord("$")
		case c == '{':
			l.endCmd()
			l.i++
			l.group('}')
		case c == ')' || c == '}':
			l.endCmd() // a closer that closes nothing here
			l.i++
		case c == 0xE2 && l.peek(1) == 0x80 && l.peek(2) >= 0x98 && l.peek(2) <= 0x9E:
			// PowerShell reads the typographic quotes as quotes; this lexer does not follow.
			l.word.WriteByte('$')
			l.word.WriteString(l.s[l.i : l.i+3])
			l.inWord = true
			l.i += 3
		default:
			l.word.WriteByte(c)
			l.inWord = true
			l.i++
		}
	}
	l.endCmd()
}

// group lexes a nested part with a lexer of its own and adds its statements between an open
// and a close step.
func (l *psLexer) group(stop byte) {
	sub := &psLexer{s: l.s, i: l.i}
	sub.run(stop)
	l.steps = append(l.steps, psStep{open: true})
	l.steps = append(l.steps, sub.steps...)
	l.steps = append(l.steps, psStep{close: true})
	l.i = sub.i
}

// addWord adds a finished word to the statement, after the one being built.
func (l *psLexer) addWord(w string) {
	l.endWord()
	l.word.WriteString(w)
	l.inWord = true
	l.endWord()
}

func (l *psLexer) endWord() {
	if l.inWord {
		if l.skipNext {
			l.skipNext = false
		} else {
			l.cur = append(l.cur, l.word.String())
		}
	}
	l.word.Reset()
	l.inWord = false
}

func (l *psLexer) endCmd() {
	l.endWord()
	if len(l.cur) > 0 {
		l.steps = append(l.steps, psStep{words: l.cur})
	}
	l.cur = nil
	l.skipNext = false
}

// blockComment skips <# ... #>.
func (l *psLexer) blockComment() {
	end := strings.Index(l.s[l.i+2:], "#>")
	if end < 0 {
		l.i = len(l.s)
		return
	}
	l.i += 2 + end + 2
}

// squote reads a single-quoted part of a word: no expansion, and a doubled quote is one quote.
func (l *psLexer) squote() {
	l.inWord = true
	l.i++
	for l.i < len(l.s) {
		c := l.s[l.i]
		if c == '\'' {
			if l.peek(1) == '\'' {
				l.word.WriteByte('\'')
				l.i += 2
				continue
			}
			l.i++
			return
		}
		l.word.WriteByte(c)
		l.i++
	}
}

// dquote reads a double-quoted part of a word. A `$` stays in the word; a $( ) is lexed as a
// group and leaves a '$'.
func (l *psLexer) dquote() {
	l.inWord = true
	l.i++
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '"':
			if l.peek(1) == '"' {
				l.word.WriteByte('"')
				l.i += 2
				continue
			}
			l.i++
			return
		case c == '`' && l.i+1 < len(l.s):
			l.word.WriteByte(l.s[l.i+1])
			l.i += 2
		case c == '$' && l.peek(1) == '(':
			l.i += 2
			l.group(')')
			l.word.WriteByte('$')
		case c == '$' && l.peek(1) == '{':
			l.skipBraces()
			l.word.WriteByte('$')
		default:
			l.word.WriteByte(c)
			l.i++
		}
	}
}

// escape handles a backtick outside quotes: before a line break it joins the lines; before
// anything else it makes that character an ordinary one.
func (l *psLexer) escape() {
	switch {
	case l.peek(1) == '\n':
		l.i += 2
	case l.peek(1) == '\r' && l.peek(2) == '\n':
		l.i += 3
	case l.i+1 < len(l.s):
		l.word.WriteByte(l.s[l.i+1])
		l.inWord = true
		l.i += 2
	default:
		l.i++
	}
}

// dollar reads a variable or subexpression; the word gets a '$'. The characters of a plain
// variable name are read as ordinary ones afterwards.
func (l *psLexer) dollar() {
	l.inWord = true
	switch l.peek(1) {
	case '(':
		l.i += 2
		l.group(')')
	case '{':
		l.skipBraces()
	default:
		l.i++
	}
	l.word.WriteByte('$')
}

// skipBraces skips ${name}; l.i is at the $.
func (l *psLexer) skipBraces() {
	end := strings.IndexByte(l.s[l.i:], '}')
	if end < 0 {
		l.i = len(l.s)
		return
	}
	l.i += end + 1
}

// at reads what starts with @: a here-string, @( ), @{ } or a splatted variable.
func (l *psLexer) at() {
	switch q := l.peek(1); {
	case (q == '\'' || q == '"') && l.hereString(q):
	case q == '(':
		l.i += 2
		l.group(')')
		l.word.WriteByte('$')
		l.inWord = true
	case q == '{':
		l.i += 2
		sub := &psLexer{s: l.s, i: l.i}
		sub.run('}')
		l.i = sub.i
		l.word.WriteByte('$')
		l.inWord = true
	case !l.inWord && (isPSNameStart(q)):
		l.word.WriteByte('$') // @args: a splat, the arguments are unknown
		l.word.WriteByte('@')
		l.inWord = true
		l.i++
	default:
		l.word.WriteByte('@')
		l.inWord = true
		l.i++
	}
}

func isPSNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// hereString reads @'...'@ or @"..."@: the opening quote ends its line, the closing one starts a
// line. It is false, with nothing consumed, when the quote is not the last thing on its line.
func (l *psLexer) hereString(q byte) bool {
	j := l.i + 2
	for j < len(l.s) && (l.s[j] == ' ' || l.s[j] == '\t') {
		j++
	}
	if j < len(l.s) && l.s[j] == '\r' {
		j++
	}
	if j >= len(l.s) || l.s[j] != '\n' {
		return false
	}
	body := l.s[j+1:]
	closer := "\n" + string(q) + "@"
	var text string
	if strings.HasPrefix(body, string(q)+"@") {
		l.i = j + 1 + 2
	} else if end := strings.Index(body, closer); end >= 0 {
		text = strings.TrimSuffix(body[:end], "\r")
		l.i = j + 1 + end + len(closer)
	} else {
		text = body
		l.i = len(l.s)
	}
	l.word.WriteString(text)
	l.inWord = true
	return true
}

// redirect drops a redirection and its target. A file descriptor, or *, written just before it
// is not a word.
func (l *psLexer) redirect() {
	if l.inWord {
		if w := l.word.String(); w == "*" || isDigits(w) {
			l.word.Reset()
			l.inWord = false
		}
	}
	l.endWord()
	for l.i < len(l.s) && l.s[l.i] == '>' {
		l.i++
	}
	if l.peek(0) == '&' { // >&1: merge into another stream, no target
		l.i++
		for l.i < len(l.s) && (l.s[l.i] >= '0' && l.s[l.i] <= '9' || l.s[l.i] == '-') {
			l.i++
		}
		return
	}
	l.skipNext = true
}

// psLead are the keywords that start a statement without being its command; the statement is
// what follows. Their blocks are lexed as nested parts.
var psLead = map[string]bool{
	"if": true, "elseif": true, "else": true, "while": true, "until": true, "do": true,
	"for": true, "foreach": true, "switch": true, "try": true, "catch": true, "finally": true,
	"begin": true, "process": true, "end": true, "trap": true, "return": true, "!": true,
	"-not": true,
}

// psDrop are the keywords of statements that define something and run nothing.
var psDrop = map[string]bool{
	"function": true, "filter": true, "class": true, "enum": true, "using": true,
	"workflow": true,
}

var psAssignOps = map[string]bool{"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "??=": true}

// psStrip drops what comes before a statement's command: keywords, the dot-source operator,
// `$x =` of an assignment. It returns nil for a statement that runs no command.
func psStrip(words []string) []string {
	for len(words) > 0 {
		w := strings.ToLower(words[0])
		switch {
		case w == "param": // param($x) may be followed by a command on the same line
			words = words[1:]
			if len(words) > 0 && words[0] == "$" {
				words = words[1:]
			}
		case psDrop[w]:
			return nil
		case psLead[w], w == "." && len(words) > 1:
			words = words[1:]
		case strings.Contains(w, "$"):
			if len(words) >= 3 && psAssignOps[words[1]] {
				words = words[2:]
				continue
			}
			return nil
		default:
			return words
		}
	}
	return nil
}

// psNatives are the programs whose name is read from a path: `C:\tools\bd.exe` is bd.
var psNatives = map[string]bool{"bd": true, "git": true, "claude": true, "codex": true, "pi": true}

// psNative gives a native program the name the rest of the package knows it by.
func psNative(w string) string {
	base := w
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.ToLower(base)
	base = strings.TrimSuffix(base, ".exe")
	if psNatives[base] {
		return base
	}
	return w
}

// psCommands is commands for PowerShell: the simple commands of a script in the order they
// run, as far as that can be seen without running it. cwd is the directory the script starts
// in. Set-Location, cd, chdir, sl and Push-Location/pushd with a literal path change it for
// the commands after them (Pop-Location restores what Push-Location saved when the pushes
// and pops are all at the top of the script). What cannot be known leaves it "" until an
// absolute path sets it again:
//
//   - a path with a variable, a subexpression, a wildcard (with -Path), a drive-relative or
//     provider path, `-`, an option that is not -Path/-LiteralPath/-PassThru, or no path at all
//     (whether a bare `cd` goes home depends on the PowerShell version);
//   - a relative path from an unknown directory, `~` when the session's own directory is under
//     no home;
//   - the end of a { } block, a group or a $( ) in which the directory changed: it may not have
//     run. The commands inside a block are listed, with the directory the block sets, as the
//     POSIX lexer lists the commands of an if or a function.
//
// A script file or a function that changes the directory itself is not seen.
func psCommands(script, cwd string) []command {
	script = strings.TrimPrefix(script, "\ufeff")
	l := &psLexer{s: script}
	l.run(0)
	home := xpath.Home(cwd)
	var out []command
	var frames []bool // per open nested part: did the directory change inside it
	var stack []string
	stackBad := false
	changed := func() {
		if n := len(frames); n > 0 {
			frames[n-1] = true
		}
	}
	for _, st := range l.steps {
		switch {
		case st.open:
			frames = append(frames, false)
			continue
		case st.close:
			if n := len(frames); n > 0 {
				ch := frames[n-1]
				frames = frames[:n-1]
				if ch {
					cwd = ""
					changed()
				}
			}
			continue
		}
		words := psStrip(st.words)
		if len(words) == 0 {
			continue
		}
		name := strings.ToLower(strings.TrimPrefix(strings.ToLower(words[0]), `microsoft.powershell.management\`))
		switch name {
		case "cd", "chdir", "sl", "set-location":
			cwd, _ = psChdir(cwd, home, words[1:])
			changed()
		case "push-location", "pushd":
			next, stacked := psChdir(cwd, home, words[1:])
			if len(frames) > 0 || stacked {
				stackBad = true
			} else if !stackBad {
				stack = append(stack, cwd)
			}
			cwd = next
			changed()
		case "pop-location", "popd":
			switch {
			case len(frames) > 0 || len(words) > 1:
				stackBad = true
				cwd = ""
			case stackBad || len(stack) == 0:
				cwd = ""
			default:
				cwd, stack = stack[len(stack)-1], stack[:len(stack)-1]
			}
			changed()
		default:
			w := slicesClone(words)
			w[0] = psNative(w[0])
			out = append(out, command{words: w, cwd: cwd})
		}
	}
	return out
}

func slicesClone(w []string) []string { return append([]string(nil), w...) }

// psChdir is the directory after Set-Location with args from dir, "" when it cannot be known.
// stacked reports a -StackName, which this does not follow. home expands ~.
func psChdir(dir, home string, args []string) (next string, stacked bool) {
	var target string
	var have, literal bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "" || strings.HasPrefix(a, "\u2013") || strings.HasPrefix(a, "\u2014") || strings.HasPrefix(a, "\u2015") {
			return "", stacked
		}
		if len(a) > 1 && a[0] == '-' && isPSNameStart(a[1]) {
			name, val, hasVal := strings.Cut(a[1:], ":")
			switch strings.ToLower(name) {
			case "path":
			case "literalpath", "lp", "pspath":
				literal = true
			case "passthru", "verbose", "debug":
				continue
			case "stackname":
				return "", true
			default:
				return "", stacked
			}
			if !hasVal {
				i++
				if i >= len(args) {
					return "", stacked
				}
				val = args[i]
			}
			if have {
				return "", stacked
			}
			target, have = val, true
			continue
		}
		if have {
			return "", stacked
		}
		target, have = a, true
	}
	if !have {
		return "", stacked
	}
	return psResolve(dir, home, target, literal), stacked
}

// psResolve is the directory a Set-Location path names from dir, "" when it cannot be known.
func psResolve(dir, home, t string, literal bool) string {
	switch {
	case t == "" || t == "-" || t == "+" || strings.ContainsAny(t, "$,"):
		return ""
	case !literal && strings.ContainsAny(t, "*?["):
		return ""
	case t == "~" || strings.HasPrefix(t, "~/") || strings.HasPrefix(t, `~\`):
		if home == "" {
			return ""
		}
		t = home + t[1:]
	case t[0] == '~':
		return ""
	}
	if xpath.IsWindows(t) {
		return xpath.Clean(t)
	}
	if strings.Contains(t, ":") {
		return "" // C:foo, a provider path (HKLM:\, Env:), a bare drive
	}
	if t[0] == '/' || t[0] == '\\' {
		switch {
		case strings.HasPrefix(t, "//") || strings.HasPrefix(t, `\\`):
			return ""
		case dir != "" && xpath.IsWindows(dir):
			root := xpath.Clean(dir)
			for {
				up := xpath.Dir(root)
				if up == root {
					break
				}
				root = up
			}
			return xpath.Join(root, t)
		case dir != "" && xpath.IsAbs(dir) && !strings.Contains(t, `\`):
			return xpath.Clean(t)
		}
		return ""
	}
	if dir == "" || (!xpath.IsWindows(dir) && strings.Contains(t, `\`)) {
		return ""
	}
	return xpath.Join(dir, t)
}
