package sandbox

// A deploy tool's arguments (T285, odd/tasks/phase2-guards.md L47). The
// classifier keeps a line inside the sandbox when the shell could still
// rewrite one of its words, so that what runs is what was judged. A program
// of sandbox.deploy_tools has none of its arguments judged (networkProgram
// takes it by its name alone), so the rewriting of an argument changes
// nothing that was judged, provided it can run no code, cannot change which
// program runs and writes no file through the shell. Of the shell's
// rewritings these qualify, on a line bash or sh runs:
//
//   - a brace ({a,b}, {1..3}): its words come from the line's own text, read
//     no file, run nothing, and stand after the program's name;
//   - a pattern (* ? […]): it runs nothing either, but the shell would put
//     the names of the files it matches in its place, names a repository
//     chooses (a file called --endpoint-url=… would be an option to aws).
//     So the line runs outside with each such character escaped
//     (OutsideArgv): the program gets the word as written, whatever file
//     appears after the judgement and whatever a startup file sets. And it
//     runs outside only where no pattern names a file at the judgement
//     (patternProblem), so a line meant for files is not run with the
//     pattern instead; the escape, not that read, is what keeps the run to
//     what was judged.
//
// $(…), backticks, <(…) and >(…) run another command; $VAR and ${…} are a
// value Jhon cannot read at the judgement (${x@P} and an arithmetic index
// even run code), split into words when unquoted; $((…)) evaluates a
// variable's text as arithmetic, which runs code through an index; ~ puts a
// home folder there. They keep the line inside, as before, and so does any
// rewriting of the program's own name, of a variable set in front of it, of
// a redirect or of another program's words. zsh rewrites more than these
// patterns (BRACE_CCL, EXTENDED_GLOB's ^ and #, which ~/.zshenv may set),
// so a line zsh runs keeps any pattern or brace inside.

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// judgedPrograms are the programs whose words the classifier judges, listed
// in sandbox.deploy_tools or not: git, gh, docker and a leading cd's folder.
var judgedPrograms = []string{"git", "gh", "docker", "docker-compose", "cd"}

// deployCall is the deploy tool c calls by its bare name, unquoted, as
// written: one of tools but the judged programs; "" when it calls none.
func deployCall(c *syntax.CallExpr, tools []string) string {
	if c == nil || len(c.Args) == 0 {
		return ""
	}
	name := c.Args[0].Lit()
	if name == "" || slices.Contains(judgedPrograms, name) || !slices.Contains(tools, name) {
		return ""
	}
	return name
}

// parseLine is line read as bash reads it; nil when it cannot be read.
func parseLine(line string) *syntax.File {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line), "")
	if err != nil {
		return nil
	}
	return f
}

// deployCalls are the calls of a deploy tool on f (deployCall), in the
// line's order.
func deployCalls(f *syntax.File, tools []string) []*syntax.CallExpr {
	var out []*syntax.CallExpr
	syntax.Walk(f, func(n syntax.Node) bool {
		if c, ok := n.(*syntax.CallExpr); ok && deployCall(c, tools) != "" {
			out = append(out, c)
		}
		return true
	})
	return out
}

// unquotedSpecial are the offsets in line of each character of chars that
// stands outside quotes, unescaped, in w's own parts.
func unquotedSpecial(line string, w *syntax.Word, chars string) []int {
	var out []int
	for _, p := range w.Parts {
		l, ok := p.(*syntax.Lit)
		if !ok {
			continue
		}
		start, end := int(l.Pos().Offset()), int(l.End().Offset())
		if start < 0 || end > len(line) || start > end {
			continue
		}
		for i := start; i < end; i++ {
			switch {
			case line[i] == '\\':
				i++
			case strings.IndexByte(chars, line[i]) >= 0:
				out = append(out, i)
			}
		}
	}
	return out
}

// patternChars are the characters of a pattern; braceChars a brace's.
const (
	patternChars = "*?["
	braceChars   = "{}"
)

// OutsideArgv is argv as `jhon sandbox run --profile unsandboxed` runs it
// once it may run outside the sandbox (T285): for `<shell> -c <line>` of
// bash or sh, the line with each pattern character (* ? [) of a deploy
// tool's argument, outside quotes and not escaped, escaped with a
// backslash, so the shell passes the word as written; a brace still
// expands. Any other argv, and a line with none, as given.
func OutsideArgv(argv, tools []string) []string {
	if len(argv) != 3 || argv[1] != "-c" || len(tools) == 0 {
		return argv
	}
	if base := filepath.Base(argv[0]); base == "zsh" || !slices.Contains(shells, base) {
		return argv
	}
	line := argv[2]
	f := parseLine(line)
	if f == nil {
		return argv
	}
	var at []int
	for _, c := range deployCalls(f, tools) {
		for _, w := range c.Args[1:] {
			at = append(at, unquotedSpecial(line, w, patternChars)...)
		}
	}
	if len(at) == 0 {
		return argv
	}
	slices.Sort(at)
	var b strings.Builder
	last := 0
	for _, i := range at {
		b.WriteString(line[last:i])
		b.WriteByte('\\')
		last = i
	}
	b.WriteString(line[last:])
	return []string{argv[0], argv[1], b.String()}
}

// patternProblem is why command, run in in.Cwd (or its leading cd's
// folder), may not run outside the sandbox for a pattern in a deploy
// tool's argument, nil when it may (T285): a word with a pattern and a
// brace (the brace's words would be patterns of their own), or a pattern
// that names a file there, read through in.Entries and in.Stat (none
// without them). The line runs with the pattern escaped (OutsideArgv)
// either way: this keeps a line meant for those files from running with
// the pattern instead.
func (in Input) patternProblem(command string, tools []string) *Problem {
	f := parseLine(command)
	if f == nil || len(tools) == 0 {
		return nil
	}
	dir := in.Cwd
	if d, ok := leadingCd(command); ok {
		if !filepath.IsAbs(d) {
			d = filepath.Join(dir, d)
		}
		dir = d
	}
	for _, c := range deployCalls(f, tools) {
		for _, w := range c.Args[1:] {
			if len(unquotedSpecial(command, w, patternChars)) == 0 {
				continue
			}
			text := wordText(command, w)
			fix := "quote it"
			if q := quotedLine(command, w); q != "" {
				fix += ", as in " + q
			}
			if len(unquotedSpecial(command, w, braceChars)) > 0 {
				return &Problem{Reason: "the word " + text + " holds a pattern and a brace, which the shell would turn into other words", Fix: fix}
			}
			names, read := in.matches(w, dir)
			if !read {
				return &Problem{Reason: "the word " + text + " is a pattern Jhon could not match against the files where the line runs (a folder it cannot read, or more than " + strconv.Itoa(maxPatternFolders) + " folders to read)", Fix: fix}
			}
			if len(names) > 0 {
				what := "a file here (" + names[0] + ")"
				if len(names) > 1 {
					shown := names[:min(3, len(names))]
					what = strconv.Itoa(len(names)) + " files here (" + strings.Join(shown, ", ")
					if len(names) > len(shown) {
						what += ", …"
					}
					what += ")"
				}
				return &Problem{Reason: "the word " + text + " names " + what + ": the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none", Fix: fix + ", or name the files"}
			}
		}
	}
	return nil
}

// maxPatternFolders bounds the folders one word's patterns read (S9: a
// pattern such as */*/*/* would walk a whole tree on every call).
const maxPatternFolders = 64

// matches are the names the shell would put in place of w's patterns in
// dir, as bash reads them (no dot file for a pattern that does not open
// with a dot); none when they name no file. read is false when a folder
// cannot be read or the patterns would read more than maxPatternFolders.
// With no in.Stat or in.Entries nothing is read and nothing matches.
func (in Input) matches(w *syntax.Word, dir string) (names []string, read bool) {
	if in.Stat == nil || in.Entries == nil || !filepath.IsAbs(dir) {
		return nil, true
	}
	env := expand.ListEnviron("PWD=" + dir)
	folders := 0
	readDir := func(d string) ([]fs.DirEntry, error) {
		if folders++; folders > maxPatternFolders {
			return nil, fs.ErrPermission
		}
		return in.readDir(d)
	}
	globbed, err := expand.Fields(&expand.Config{Env: env, ReadDir2: readDir}, w)
	// expand takes some failed reads for a missing name: past the bound,
	// nothing it gave counts.
	if err != nil || folders > maxPatternFolders {
		return nil, false
	}
	plain, err := expand.Fields(&expand.Config{Env: env}, w)
	if err != nil {
		return nil, false
	}
	if slices.Equal(globbed, plain) {
		return nil, true
	}
	return globbed, true
}

// readDir is in's folder dir as expand reads one to match a pattern:
// in.Entries' names, each a folder or not as in.Stat says.
func (in Input) readDir(dir string) ([]fs.DirEntry, error) {
	_, isDir, ok := in.Stat(dir)
	if !ok {
		return nil, fs.ErrNotExist
	}
	if !isDir {
		return nil, syscall.ENOTDIR
	}
	var out []fs.DirEntry
	for _, name := range in.Entries(dir) {
		_, sub, _ := in.Stat(filepath.Join(dir, name))
		out = append(out, dirEntry{name: name, dir: sub})
	}
	return out, nil
}

// dirEntry is one name of a folder, for readDir.
type dirEntry struct {
	name string
	dir  bool
}

func (e dirEntry) Name() string { return e.name }
func (e dirEntry) IsDir() bool  { return e.dir }
func (e dirEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e dirEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

// wordText is n's text on line.
func wordText(line string, n syntax.Node) string {
	start, end := int(n.Pos().Offset()), int(n.End().Offset())
	if start < 0 || end > len(line) || start > end {
		return ""
	}
	return line[start:end]
}

// replaced is line with n's text replaced by with.
func replaced(line string, n syntax.Node, with string) string {
	start, end := int(n.Pos().Offset()), int(n.End().Offset())
	if start < 0 || end > len(line) || start > end {
		return line
	}
	return line[:start] + with + line[end:]
}

// quotedLine is line with w single-quoted as it reads (its quotes removed,
// no pattern or brace expanded), so the shell passes it as written; "" when
// Jhon cannot write it.
func quotedLine(line string, w *syntax.Word) string {
	q := quotedWord(w)
	if q == "" {
		return ""
	}
	return replaced(line, w, q)
}

// quotedWord is w single-quoted as it reads (quotedLine); "" when Jhon
// cannot write it.
func quotedWord(w *syntax.Word) string {
	text, err := expand.Literal(&expand.Config{}, w)
	if err != nil {
		return ""
	}
	quoted, err := syntax.Quote(text, syntax.LangBash)
	if err != nil {
		return ""
	}
	if !strings.HasPrefix(quoted, "'") {
		quoted = "'" + text + "'"
		if strings.Contains(text, "'") {
			return ""
		}
	}
	return quoted
}

// quotedCall is c's text on line, from its name to its end, with each
// argument that holds an unquoted pattern (* ? [) single-quoted as
// quotedLine writes it (T285 A2), so a line run as written passes it as
// written wherever it runs and needs no second note; an argument Jhon
// cannot quote stays as it is.
func quotedCall(line string, c *syntax.CallExpr) string {
	start, end := int(c.Args[0].Pos().Offset()), int(c.End().Offset())
	var b strings.Builder
	last := start
	for _, w := range c.Args[1:] {
		if len(unquotedSpecial(line, w, patternChars)) == 0 {
			continue
		}
		q := quotedWord(w)
		if q == "" {
			continue
		}
		b.WriteString(line[last:w.Pos().Offset()])
		b.WriteString(q)
		last = int(w.End().Offset())
	}
	b.WriteString(line[last:end])
	return b.String()
}

// awsOptions are the variables of aws that it also takes as an option.
var awsOptions = map[string]string{"AWS_PROFILE": "--profile", "AWS_REGION": "--region", "AWS_DEFAULT_REGION": "--region"}

// asOptions are the options a call of tool takes in place of the
// variables of assigns (NAME=VALUE), in their order, each once and only
// when its value is a plain word; nil for another tool.
func asOptions(tool string, assigns []string) []string {
	if tool != "aws" {
		return nil
	}
	var out []string
	for _, a := range assigns {
		name, value, _ := strings.Cut(a, "=")
		o, ok := awsOptions[name]
		if !ok || value == "" || slices.Contains(out, o) {
			continue
		}
		q, err := syntax.Quote(value, syntax.LangBash)
		if err != nil {
			continue
		}
		out = append(out, o, q)
	}
	return out
}

// shapeNote is why the line of argv (a work run's `<shell> -c <line>`, or
// the command the Claude Code wrap passes after the shell's $0) that holds
// a deploy tool ran inside for its shape, and its fix (shapeReason, T285);
// nil when Jhon cannot tell.
func shapeNote(argv []string, in Input) *Problem {
	if len(argv) < 3 || argv[1] != "-c" || !slices.Contains(shells, filepath.Base(argv[0])) {
		return nil
	}
	lines := []string{argv[2]}
	if len(argv) > 4 {
		lines = append(lines, argv[4:]...)
	}
	zsh := filepath.Base(argv[0]) == "zsh"
	for _, line := range lines {
		if len(deployFound([]string{argv[0], "-c", line}, in.DeployTools)) == 0 {
			continue
		}
		return shapeReason(line, zsh, in.DeployTools, in.Home)
	}
	return nil
}

// shapeReason is why line, which holds a deploy tool of tools, does not
// run outside the sandbox for its shape, with its fix: the word that kept
// it, why in plain words, and the line rewritten where Jhon can write it.
// In this order: a word that runs another command; the tool started
// through another program or a path; another program on the line; a
// variable set in front of the tool; a redirect to a file; a word the shell
// fills in ($, ~) or rewrites (a pattern or a brace where it is judged, or
// on a line zsh runs). nil when it finds none of these (a line put in the
// background, a function).
func shapeReason(line string, zsh bool, tools []string, home string) *Problem {
	f := parseLine(line)
	programs, err := shellparse.JudgeString(line, nil, nil, shellparse.Opts{})
	if f == nil || err != nil {
		return nil
	}
	calls := deployCalls(f, tools)
	// tool is the first deploy tool of the line, by its name.
	tool := ""
	if len(calls) > 0 {
		tool = deployCall(calls[0], tools)
	}
	for _, p := range programs {
		if tool != "" {
			break
		}
		if len(p.Argv) > 0 && slices.Contains(tools, filepath.Base(p.Argv[0])) {
			tool = filepath.Base(p.Argv[0])
		} else if t := npxTool(p); slices.Contains(tools, t) {
			tool = t
		}
	}
	if tool == "" {
		return nil
	}
	// alone is the deploy call as the fix writes it: its leading cd, its
	// name and arguments, each argument with a pattern quoted (quotedCall),
	// with more appended; the tool's name alone when there is no call by its
	// name.
	alone := func(more ...string) string {
		text := tool + " <arguments>"
		if len(calls) > 0 {
			text = quotedCall(line, calls[0])
		}
		if _, cd, ok := cdWord(line); ok {
			if _, plain := leadingCd(line); plain {
				text = "cd " + wordText(line, cd) + " && " + text
			}
		}
		return strings.Join(append([]string{text}, more...), " ")
	}
	// A word that runs another command.
	var found *Problem
	syntax.Walk(f, func(n syntax.Node) bool {
		if found != nil {
			return false
		}
		switch n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			found = &Problem{Reason: "the word " + wordText(line, n) + " runs another command before " + tool + " starts", Fix: "run that command first, then write what it printed into the line"}
			return false
		}
		return true
	})
	if found != nil {
		return found
	}
	// The tool started through another program or a path; another program.
	if _, ok := leadingCd(line); ok && len(programs) > 0 && programs[0].Argv[0] == "cd" {
		programs = programs[1:]
	}
	for _, p := range programs {
		if len(p.Argv) == 0 {
			continue
		}
		name := filepath.Base(p.Argv[0])
		switch {
		case name == tool && len(p.Via) > 0:
			return &Problem{Reason: tool + " is started through " + filepath.Base(p.Via[0]) + ", not by its name, so which " + tool + " runs is not known", Fix: "call it by its name, as in " + quotedArgv(append([]string{tool}, p.Argv[1:]...))}
		case name == tool && p.Argv[0] != tool:
			return &Problem{Reason: tool + " is called as " + p.Argv[0] + ", not by its name, so which " + tool + " runs is not known", Fix: "call it by its name, as in " + quotedArgv(append([]string{tool}, p.Argv[1:]...))}
		case npxTool(p) == tool:
			rest := p.Argv[1:]
			for len(rest) > 0 && rest[0] != tool {
				rest = rest[1:]
			}
			return &Problem{Reason: tool + " is started through npx, not by its name, so which " + tool + " runs is not known", Fix: "call it by its name (installed outside the project), as in " + quotedArgv(rest)}
		case name == tool || networkProgram(p, tools):
		default:
			return &Problem{Reason: "the line also runs " + name + ", and " + tool + " runs outside the sandbox only on a line of its own", Fix: "run it alone, as in " + alone(asOptions(tool, exportsOf(programs))...)}
		}
	}
	// A variable set in front of the tool.
	if len(calls) > 0 && len(calls[0].Assigns) > 0 {
		c := calls[0]
		var words []string
		for _, a := range c.Assigns {
			words = append(words, wordText(line, a))
		}
		opts := asOptions(tool, words)
		fix := "pass it as an option (--profile, --region), as in " + alone()
		if len(opts) > 0 {
			fix = "pass it as an option, as in " + alone(opts...)
		}
		return &Problem{Reason: strings.Join(words, " ") + " in front sets a variable for " + tool + ", which can change what it runs and where it sends its requests", Fix: fix}
	}
	// A redirect to a file.
	syntax.Walk(f, func(n syntax.Node) bool {
		if found != nil {
			return false
		}
		s, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		for _, r := range s.Redirs {
			if quietRedirect(line, r) {
				continue
			}
			text := wordText(line, r)
			rest := strings.TrimSpace(strings.TrimRight(line[:r.Pos().Offset()], " ") + line[r.End().Offset():])
			found = &Problem{Reason: "the redirect " + text + " writes a file through the shell, which outside the sandbox could write anywhere", Fix: "drop it and read the output here, as in " + rest}
			return false
		}
		return true
	})
	if found != nil {
		return found
	}
	// A word the shell fills in or rewrites.
	syntax.Walk(f, func(n syntax.Node) bool {
		if found != nil {
			return false
		}
		w, ok := n.(*syntax.Word)
		if !ok {
			return true
		}
		argument := false
		for _, c := range calls {
			argument = argument || slices.Contains(c.Args[1:], w)
		}
		if literalWord(w, zsh) || argument && !zsh && deployArgument(w) {
			return true
		}
		found = wordReason(line, w, tool, zsh, home)
		return false
	})
	return found
}

// wordReason is why word w of line keeps it inside, with its fix
// (shapeReason).
func wordReason(line string, w *syntax.Word, tool string, zsh bool, home string) *Problem {
	text := wordText(line, w)
	value := false
	syntax.Walk(w, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.ParamExp, *syntax.ArithmExp:
			value = true
		case *syntax.Lit:
			value = value || strings.Contains(x.Value, "$")
		}
		return !value
	})
	switch {
	case value:
		return &Problem{Reason: "the word " + text + " holds a value the shell fills in only when the line runs, so Jhon cannot judge what " + tool + " gets", Fix: "write the value itself into the line"}
	case strings.HasPrefix(text, "~"):
		fix := "write the folder out"
		if rest, ok := strings.CutPrefix(text, "~"); ok && home != "" && (rest == "" || strings.HasPrefix(rest, "/")) && filepath.IsAbs(home) {
			if q, err := syntax.Quote(home+rest, syntax.LangBash); err == nil {
				fix += ", as in " + replaced(line, w, q)
			}
		}
		return &Problem{Reason: "the word " + text + " starts with ~, which the shell replaces with a home folder", Fix: fix}
	case strings.Contains(text, "~"):
		return &Problem{Reason: "the word " + text + " holds a ~ the shell may replace with a home folder", Fix: "write the folder out"}
	}
	fix := "quote it"
	if q := quotedLine(line, w); q != "" {
		fix += ", as in " + q
	}
	if zsh {
		return &Problem{Reason: "the word " + text + " is a pattern or a brace, which zsh may rewrite in ways its startup files choose", Fix: fix}
	}
	return &Problem{Reason: "the word " + text + " is a pattern or a brace where the shell's rewriting of it is judged (the program's name, a variable, a redirect or another program's words)", Fix: fix}
}

// quietRedirect is quiet for a redirect of the syntax tree: a copy or a
// close of a descriptor, or output to /dev/null.
func quietRedirect(line string, r *syntax.Redirect) bool {
	target := ""
	if r.Word != nil {
		target = wordText(line, r.Word)
	}
	return quiet(&shellparse.Redirect{Op: r.Op.String(), Target: target})
}

// exportsOf are the NAME=VALUE words of the export programs of programs.
func exportsOf(programs []shellparse.Program) []string {
	var out []string
	for _, p := range programs {
		if len(p.Argv) > 0 && p.Argv[0] == "export" {
			out = append(out, p.Argv[1:]...)
		}
	}
	return out
}

// quotedArgv is argv as one line of words, each quoted where it needs it.
func quotedArgv(argv []string) string {
	var out []string
	for _, a := range argv {
		q, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			q = a
		}
		out = append(out, q)
	}
	return strings.Join(out, " ")
}
