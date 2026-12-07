package hook

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// guardedEnv is a variable an agent's line may not change (T219 S9, L14):
// the agent's marker, git configuration given through the environment, and
// what changes how the merge gate's shell line runs (its options, an exported
// function). ENV and BASH_ENV are not guarded: the hook's sh runs
// non-interactive in POSIX mode and reads neither, and apps use ENV (L17).
var guardedEnv = regexp.MustCompile(`^(?:` + AgentVariable + `|GIT_CONFIG_(?:PARAMETERS|COUNT|KEY_\w*|VALUE_\w*|GLOBAL|SYSTEM)|SHELLOPTS|BASHOPTS|BASH_FUNC_.*)$`)

// envGuardedPrefix is whether every variable with prefix p (`${!p@}`) may
// hold a guarded one.
func envGuardedPrefix(p string) bool {
	for _, n := range []string{AgentVariable, "GIT_CONFIG_", "SHELLOPTS", "BASHOPTS", "BASH_FUNC_"} {
		if strings.HasPrefix(n, p) || strings.HasPrefix(p, "GIT_CONFIG_") || strings.HasPrefix(p, "BASH_FUNC_") {
			return true
		}
	}
	return false
}

// shellC is a shell's -c, alone or in a cluster of its options.
var shellC = regexp.MustCompile(`^-[a-zA-Z]*c[a-zA-Z]*$`)

var (
	// indirectNames is `${!PREFIX@}` or `${!PREFIX*}`: every variable with that prefix.
	indirectNames = regexp.MustCompile(`^\$\{!([A-Za-z_][A-Za-z0-9_]*)[@*]\}$`)
	// braceList is one `{a,b,…}` list with no nested brace.
	braceList = regexp.MustCompile(`\{([^{}]*,[^{}]*)\}`)
)

// braces is w with its simple brace lists expanded, as bash expands them.
func braces(w string) []string {
	loc := braceList.FindStringSubmatchIndex(w)
	if loc == nil {
		return []string{w}
	}
	var out []string
	for _, alt := range strings.Split(w[loc[2]:loc[3]], ",") {
		out = append(out, braces(w[:loc[0]]+alt+w[loc[1]:])...)
		if len(out) > 64 {
			break
		}
	}
	return out
}

// guardedWord is why w (an assignment, an unset's or a declaration's name,
// its brace lists expanded) changes a guarded variable, "" when it does not:
// a guarded name, every variable with a prefix that may hold one, or a name
// the guard cannot read.
func guardedWord(w string) string {
	for _, e := range braces(w) {
		name := e
		if n, ok := assignment(e); ok {
			name = n
		}
		if m := indirectNames.FindStringSubmatch(name); m != nil {
			if envGuardedPrefix(m[1]) {
				return "it names every variable that starts with " + m[1] + ", " + AgentVariable + " or git's configuration among them"
			}
			continue
		}
		if guardedEnv.MatchString(name) {
			return "it changes " + name
		}
		if unnamed.MatchString(name) {
			return "it changes a variable whose name the guard cannot read (" + typed.Shown(name) + ")"
		}
	}
	return ""
}

// envChange is why command changes, as it runs, the environment the merge
// gate reads, "" when it does not (L14): what the line executes, never a
// name it only hands to a reader (echo, printenv, grep, rg, cat). Words are
// read as the shell gives them (quotes and backslashes removed) and simple
// brace lists expanded. It judges an assignment (alone or before a
// program), export, declare, typeset, readonly, local, unset, read, printf
// -v, mapfile, readarray, an exported function, `exec -c`, and env by any
// path or through command, builtin, exec, nohup, time or what the shared
// reader unwraps (envUnwrapped: -, noglob, repeat, nice, setsid, …): -i, -, an
// abbreviation of --ignore-environment, -u and --unset, -S, and the
// variables it sets. A shell's -c string and eval's words are read the same
// way. A line the parser cannot read is judged by its text.
func envChange(command string) string {
	return envChangeAt(command, "")
}

// envChangeAt is envChange for a line run in cwd, where the files it
// sources are read for the names they define (guard.ResolveSourced, T257).
func envChangeAt(command, cwd string) string {
	return envChangeIn(command, 0, guard.ResolveSourced(shellparse.DefinedNames(command), cwd))
}

// definedBefore is defined without the places at or after byte offset at
// (shellparse.Trusts): what a command there may trust (T257).
func definedBefore(defined map[string]bool, at int) map[string]bool {
	out := map[string]bool{}
	for n := range defined {
		from := -1
		if rest, ok := strings.CutPrefix(n, shellparse.Untrusted); ok {
			from, _ = strconv.Atoi(rest)
		} else if a, _, ok := shellparse.Sourced(n); ok {
			from = a
		}
		if from < 0 || from < at {
			out[n] = true
		}
	}
	return out
}

func envChangeIn(src string, depth int, defined map[string]bool) string {
	cmds, err := shellparse.Parse(src)
	if err != nil {
		if markerWord.MatchString(src) || configEnv.MatchString(src) {
			return "the line cannot be read, and it names " + AgentVariable + " or GIT_CONFIG_*"
		}
		return ""
	}
	for _, c := range cmds {
		d := defined
		if at := strings.Index(src, c.Raw); depth == 0 && at >= 0 {
			d = definedBefore(defined, at)
		}
		if why := envCommand(c.Words, depth, d); why != "" {
			return why
		}
	}
	return ""
}

// assignment is the name w assigns (`NAME=…`, `NAME+=…`).
func assignment(w string) (string, bool) {
	name, _, ok := strings.Cut(w, "=")
	name = strings.TrimSuffix(name, "+")
	if !ok || name == "" || strings.ContainsAny(name, " /") {
		return "", false
	}
	return name, true
}

// envCommand judges one simple command's words.
func envCommand(words []string, depth int, defined map[string]bool) string {
	k := 0
	for ; k < len(words); k++ {
		if !shellparse.Assignment.MatchString(words[k]) {
			break
		}
		if why := guardedWord(words[k]); why != "" {
			return why
		}
	}
	if k >= len(words) {
		return ""
	}
	args := words[k+1:]
	switch prog := shellparse.Base(words[k]); prog {
	case "command", "builtin", "nohup":
		if prog == "command" && len(args) > 0 && (args[0] == "-v" || args[0] == "-V") {
			return ""
		}
		for len(args) > 0 && strings.HasPrefix(args[0], "-") {
			args = args[1:]
		}
		return envCommand(args, depth, defined)
	case "exec":
		for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "--" {
			if strings.Contains(args[0], "c") {
				return "`exec -c` starts the program with an empty environment, without " + AgentVariable
			}
			if strings.Contains(args[0], "a") && len(args) > 1 {
				args = args[1:]
			}
			args = args[1:]
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		return envCommand(args, depth, defined)
	case "env":
		return envArgs(args, depth, defined)
	case "unset":
		// zsh's unset -m unsets every variable a pattern matches (T228 L5).
		patterns := false
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				patterns = patterns || strings.Contains(a, "m")
				continue
			}
			if patterns {
				for _, n := range []string{AgentVariable, "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_KEY_0", "SHELLOPTS", "BASHOPTS"} {
					if ok, _ := path.Match(a, n); ok {
						return "unset -m " + a + " unsets " + n
					}
				}
				continue
			}
			if why := guardedWord(a); why != "" {
				return why
			}
		}
	case "export", "declare", "typeset", "readonly", "local":
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				if strings.Contains(a, "f") && (prog == "export" || strings.Contains(a, "x")) {
					return "it exports a shell function, which can replace a command of the merge gate's shell line"
				}
				continue
			}
			if why := guardedWord(a); why != "" {
				return why
			}
		}
	case "read", "mapfile", "readarray":
		// Options that take a value other than a name.
		valued := "dinNptu"
		if prog != "read" {
			valued = "dnOsuCc"
		}
		for i := 0; i < len(args); i++ {
			a := args[i]
			if len(a) == 2 && a[0] == '-' && strings.ContainsRune(valued, rune(a[1])) {
				i++
				continue
			}
			if strings.HasPrefix(a, "-") && a != "-a" {
				continue
			}
			if a == "-a" {
				if i++; i >= len(args) {
					break
				}
				a = args[i]
			}
			if why := guardedWord(a); why != "" {
				return why
			}
		}
	case "printf":
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-v" {
				if why := guardedWord(args[i+1]); why != "" {
					return why
				}
			}
		}
	case "eval":
		if depth < 4 {
			return envChangeIn(strings.Join(args, " "), depth+1, defined)
		}
	default:
		if shellparse.Shells[prog] && depth < 4 {
			for i, a := range args {
				// -c, or a cluster with c in it (bash -ec, -lc, zsh -fc; T228 L5).
				if shellC.MatchString(a) && i+1 < len(args) {
					// The string is the first word after the options, which may follow -c (bash -c -e '…', T228 L8).
					s := i + 1
					for s < len(args)-1 && len(args[s]) > 1 && (args[s][0] == '-' || args[s][0] == '+') {
						if args[s] == "-o" || args[s] == "+o" {
							s++
						}
						s++
					}
					return envChangeIn(args[s], depth+1, defined)
				}
			}
		}
		if why := envUnwrapped(words[k:], depth, defined); why != "" {
			return why
		}
		return envClass(words[k:], depth, defined)
	}
	return ""
}

// envClass is the class rule of the safety guard (T228 L6, L8) for the
// environment: a program the check has no reading of (not one that never
// runs its arguments, by its bare name; not git, gh or jhon) given among
// its words an env command, or a string that holds one, or exec, unset or
// export, read as a shell line (`nix-shell --run 'unset JHON_AGENT'`, `conda
// run env -i …`), may run it: found.
func envClass(words []string, depth int, defined map[string]bool) string {
	name := shellparse.Base(words[0])
	// A no-run name is trusted only bare and not defined on the line as a
	// function or an alias, as the safety guard's class rule trusts it (T257).
	if shellparse.NeverRuns(name) && !strings.Contains(words[0], "/") && shellparse.Trusts(defined, name, -1) || name == "git" || name == "gh" || name == "jhon" || depth >= 4 {
		return ""
	}
	args := words[1:]
	for i, a := range args {
		// env is the one of these a runner can execute; the builtins run only in a shell's string.
		if shellparse.Base(a) == "env" {
			if why := envCommand(args[i:], depth+1, defined); why != "" {
				return name + " may run its words: " + why
			}
		}
		if strings.ContainsAny(a, " \t;&|$`") {
			if why := envChangeIn(a, depth+1, defined); why != "" {
				return name + " may run its words: " + why
			}
		}
	}
	return ""
}

// envUnwrapped judges what a program that runs another runs, read by the
// shared reader (shellparse.Unwrap, T228 L2): zsh's precommand modifiers and
// repeat, a wrapper (nice, timeout, sudo, …), an external runner (setsid,
// chrt, strace, watch, …) or a builtin that runs a string later (trap,
// sched, zpty, alias, emulate -c). Its words are judged as the line's own,
// its strings as a shell's -c string. A runner whose options the reader
// cannot read, so that the command it runs cannot be told, is judged by its
// words: one that is env, exec, unset or an export, or changes a guarded
// variable, is found.
func envUnwrapped(words []string, depth int, defined map[string]bool) string {
	in, ok, err := shellparse.Unwrap(words)
	if !ok {
		return ""
	}
	if err != nil {
		for _, w := range words[1:] {
			if b := shellparse.Base(w); b == "env" || b == "exec" || b == "unset" || b == "export" || guardedWord(w) != "" {
				return "the line cannot be read (" + err.Error() + "), and it runs " + w
			}
		}
		if src := strings.Join(words, " "); markerWord.MatchString(src) || configEnv.MatchString(src) {
			return "the line cannot be read (" + err.Error() + "), and it names " + AgentVariable + " or GIT_CONFIG_*"
		}
		return ""
	}
	for _, s := range append(append([]string{}, in.Strings...), in.Transport...) {
		if depth < 4 {
			if why := envChangeIn(s, depth+1, defined); why != "" {
				return why
			}
		}
	}
	// Words are fewer at each step: no bound is needed.
	for _, w := range in.Words {
		if why := envCommand(w, depth, defined); why != "" {
			return why
		}
	}
	return ""
}

// envArgs judges env's arguments: its options, the variables it sets, and
// the program it runs.
func envArgs(args []string, depth int, defined map[string]bool) string {
	cleared := "env " + "starts the program with an empty environment, without " + AgentVariable
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-" || a == "-i":
			return cleared
		case a == "--":
			return envCommand(args[i+1:], depth, defined)
		case strings.HasPrefix(a, "--"):
			name, value, attached := strings.Cut(a, "=")
			switch {
			case len(name) >= 3 && strings.HasPrefix("--ignore-environment", name):
				return cleared
			case len(name) >= 3 && strings.HasPrefix("--unset", name):
				if !attached && i+1 < len(args) {
					i++
					value = args[i]
				}
				if why := guardedWord(value); why != "" {
					return why
				}
			case len(name) >= 3 && strings.HasPrefix("--split-string", name):
				return "env -S splits a string the guard does not read into the program's words"
			case len(name) >= 3 && (strings.HasPrefix("--chdir", name) || strings.HasPrefix("--argv0", name)) && !attached:
				i++
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			for j := 1; j < len(a); j++ {
				switch a[j] {
				case 'i':
					return cleared
				case 'S':
					return "env -S splits a string the guard does not read into the program's words"
				case 'u', 'C', 'a':
					value := a[j+1:]
					if value == "" && i+1 < len(args) {
						i++
						value = args[i]
					}
					if a[j] == 'u' {
						if why := guardedWord(value); why != "" {
							return why
						}
					}
					j = len(a)
				}
			}
		default:
			if shellparse.Assignment.MatchString(a) {
				if why := guardedWord(a); why != "" {
					return why
				}
				continue
			}
			return envCommand(args[i:], depth, defined)
		}
	}
	return ""
}
