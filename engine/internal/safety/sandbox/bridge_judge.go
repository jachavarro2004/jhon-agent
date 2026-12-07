package sandbox

// What the bridge judges of a call before its tool runs (T286 S2): the
// line it would be on its own (BridgeLine), which the run's guards judge as
// the hook judges a line; and, by its own rule whatever the guards and the
// mode say, an argument that reaches a credentials file (S10). What the
// audit keeps of a call (BridgeAuditWords).

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// BridgeLine is call as the line of its own a shell would run: the tool's
// name and each argument, quoted where the shell would read it otherwise.
func BridgeLine(call BridgeCall) string {
	words := []string{call.Tool}
	for _, a := range call.Args {
		q, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			q = shQuote(a)
		}
		words = append(words, q)
	}
	return strings.Join(words, " ")
}

// BridgeCredentialsReach is why one of call's arguments reaches a
// credentials file, "" when none does: a path (relative to the call's
// folder, ~ and $HOME for the home), the value after an option's =, or a
// file:// or fileb:// URL or an @file, that lies in a folder the sandbox
// hides as credentials (guard.HomeCredentialPath, moreCredentials), as
// written or where its links lead; or that names a credentials file
// (guard.CredentialFile). A folder is judged as a search is: one at or
// above a credentials folder reaches it. So does a path that is, as
// written or where its links lead, a file one of the cloud tools'
// variables of in, the run's, names (credentialFiles, T287: the files its
// sandbox hides); the folder that holds one does not, as the tool's
// sandbox shows that file empty. The tool's sandbox hides all of them
// anyway; this is the hard line of S10, a refusal in every mode.
func BridgeCredentialsReach(in Input, call BridgeCall) string {
	named := in.credentialFiles()
	for _, arg := range call.Args {
		for _, p := range argumentPaths(arg) {
			full := project.Resolve(call.Cwd, homeExpanded(p))
			fi, err := os.Stat(full)
			dir := err == nil && fi.IsDir()
			if guard.HomeCredentialPath(p, call.Cwd, dir) || hiddenCredential(full, dir) || guard.CredentialFile(p) || guard.CredentialFile(project.Realish(full)) {
				return "its argument " + strconv.Quote(arg) + " reaches " + full + ", which holds credentials, the owner's alone: no agent's call reads one, through the bridge or on a line of its own, in any mode; fix: leave that file out of the call; if the work needs a value from it, ask the owner"
			}
			if v := namedFile(in, named, full); v != "" {
				return "its argument " + strconv.Quote(arg) + " reaches " + full + ", the file " + v + " names, which holds credentials and the sandbox hides: the owner's alone, no call through the bridge reads it, in any mode; fix: leave that file out of the call; if the work needs a value from it, ask the owner"
			}
		}
	}
	return ""
}

// namedFile is the variable of named (credentialFiles) whose file full is,
// as written or where its links lead (in.Stat), "" when it is none.
func namedFile(in Input, named [][2]string, full string) string {
	real, dir, ok := in.Stat(full)
	for _, f := range named {
		if filepath.Clean(full) == filepath.Clean(f[1]) {
			return f[0]
		}
		if r, _, _ := in.Stat(f[1]); ok && !dir && real == r {
			return f[0]
		}
	}
	return ""
}

// argumentPaths are the paths arg may name: itself, or the value of an
// option given as --name=value; each without a file://, fileb:// or @
// in front. A URL of another scheme (s3://, https://) names no local file.
func argumentPaths(arg string) []string {
	p := arg
	if strings.HasPrefix(arg, "-") {
		_, v, ok := strings.Cut(arg, "=")
		if !ok {
			return nil
		}
		p = v
	}
	for _, prefix := range []string{"file://", "fileb://", "@"} {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			p = rest
			break
		}
	}
	if p == "" || strings.Contains(p, "://") {
		return nil
	}
	return []string{p}
}

// homeExpanded is p with a leading ~/ or $HOME/ as the home folder.
func homeExpanded(p string) string {
	home := project.Home()
	for _, h := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, ok := strings.CutPrefix(p, h); ok {
			return filepath.Join(home, rest)
		}
	}
	if p == "~" || p == "$HOME" || p == "${HOME}" {
		return home
	}
	return p
}

// hiddenCredential is whether full, as written or where its links lead,
// lies in one of the credential paths the sandbox hides besides the
// guard's (moreCredentials), or is a folder that holds one (dir).
func hiddenCredential(full string, dir bool) bool {
	home := project.Realish(project.Home())
	for _, l := range []string{full, project.Realish(full)} {
		for _, rel := range moreCredentials {
			c := filepath.Join(home, rel)
			if project.Within(l, c) || dir && project.Within(c, l) {
				return true
			}
		}
	}
	return false
}

// subcommandDepth is how many words a tool's subcommand has: the service
// and the operation for aws, az and gcloud (aws s3 rm), one for the rest
// (cdk deploy). A word after them is an argument, which may hold a value
// (a stack's name), and is never kept.
var subcommandDepth = map[string]int{"aws": 2, "az": 2, "gcloud": 2}

// BridgeSubcommand is tool's subcommand in args: its first words, before
// any option, at most its depth (subcommandDepth), each a command's name
// (a lowercase letter, then letters, digits and -): a path, a URL, a
// number or a name with a capital ends it, as it may be a value.
func BridgeSubcommand(tool string, args []string) []string {
	depth := subcommandDepth[tool]
	if depth == 0 {
		depth = 1
	}
	var out []string
	for _, a := range args {
		if len(out) == depth || !commandWord(a) {
			break
		}
		out = append(out, a)
	}
	return out
}

// commandWord is whether w reads as a subcommand's name.
func commandWord(w string) bool {
	if w == "" || w[0] < 'a' || w[0] > 'z' {
		return false
	}
	return strings.Trim(w, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// BridgeAuditWords are what the audit keeps of a call of tool: its
// subcommand (BridgeSubcommand, as aws s3 sync or cdk deploy) and the
// names of its options, never a value.
func BridgeAuditWords(tool string, args []string) []string {
	out := BridgeSubcommand(tool, args)
	for _, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name, _, _ := strings.Cut(a, "=")
			out = append(out, name)
		}
	}
	return out
}

// WrittenCalls are the calls of tools that line itself writes, each as its
// program would get it: the tool's bare name and each argument as written,
// a word whose every part is literal (bare, single-quoted, or
// double-quoted with no $ or backquote) and holds no backslash, ~ at its
// start, pattern or brace, so that the shell passes it as written. A call
// with another word, one behind a variable, an alias or a wrapper
// (command, env, xargs), and one in a script the line runs are not the
// line's: the hook did not judge their words (T286 S2). nil when line does
// not parse.
//
// A tool run as a project's copy (T286 S5) is the line's too where the
// safety guard judges it by the same words: through a package runner the
// guard unwraps, read with the guard's own reading (guard.RunnerTarget:
// npx, pnpx, bunx, npm exec, pnpm exec or dlx, yarn exec or dlx, bun x, …,
// by the runner's base name, a path to one included) when the command it
// runs is the tool by its bare name; and by a path to
// node_modules/.bin/<tool>, which the guard judges by its base name. The
// call the trusted tool then makes in the copy's place has those words.
func WrittenCalls(line string, tools []string) [][]string {
	if len(tools) == 0 {
		return nil
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line), "")
	if err != nil {
		return nil
	}
	var out [][]string
	syntax.Walk(f, func(n syntax.Node) bool {
		c, ok := n.(*syntax.CallExpr)
		if !ok || len(c.Args) == 0 {
			return true
		}
		argv := make([]string, 0, len(c.Args))
		for _, w := range c.Args {
			v, ok := writtenWord(w)
			if !ok {
				return true
			}
			argv = append(argv, v)
		}
		name := filepath.Base(argv[0])
		if cmd := guard.RunnerTarget(shellparse.Base(argv[0]), argv[1:]); len(cmd) > 0 && slices.Contains(tools, cmd[0]) {
			argv, name = slices.Clone(cmd), cmd[0]
		}
		if slices.Contains(tools, name) && (argv[0] == name || filepath.IsAbs(argv[0]) || strings.HasSuffix("/"+argv[0], "/node_modules/.bin/"+name)) {
			argv[0] = name
			if !slices.ContainsFunc(out, func(a []string) bool { return slices.Equal(a, argv) }) {
				out = append(out, argv)
			}
		}
		return true
	})
	return out
}

// writtenWord is w as the shell passes it, when it passes it as written
// (WrittenCalls).
func writtenWord(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for i, p := range w.Parts {
		switch x := p.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(x.Value, "\\*?[{}$`") || i == 0 && strings.HasPrefix(x.Value, "~") {
				return "", false
			}
			b.WriteString(x.Value)
		case *syntax.SglQuoted:
			if x.Dollar {
				return "", false
			}
			b.WriteString(x.Value)
		case *syntax.DblQuoted:
			for _, q := range x.Parts {
				l, ok := q.(*syntax.Lit)
				if !ok || strings.ContainsAny(l.Value, "\\$`") {
					return "", false
				}
				b.WriteString(l.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// Written is whether call is one of written (WrittenCalls): the same tool
// and the same arguments.
func Written(call BridgeCall, written [][]string) bool {
	argv := append([]string{call.Tool}, call.Args...)
	return slices.ContainsFunc(written, func(a []string) bool { return slices.Equal(a, argv) })
}
