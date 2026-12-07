package guard

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/lddswitch"
)

// The owner's acts by a program that may be jhon under another name
// (T274a, the verify rounds; the parent's rule of the third round). jhon by
// its own name keeps its stricter rule (the jsub rule in judgeOne: every
// `jhon grant`, `jhon mode` but a read is refused), and every program keeps
// main's reading (legacyOwnerAct). The readings below apply only to a
// program that may be jhon under another name (mayBeJhon): one run by a path
// (`./x`, `/tmp/j`, `~/bin/j`, `$HOME/j`) or by a name the shell computes,
// `go run` of jhon's package (or one the guard cannot place), or a bare
// name the same line defines (a function, an alias) or after changing PATH
// (`PATH=…`, `export PATH`, `env PATH=…`, `hash -p`). A bare name the shell
// finds on PATH (`vault`, `kubectl`, `cp`, `vim`) is not: an earlier call
// that put a jhon first on PATH is beyond the line.
//
//  R1 for such a program, after brace expansion (`{--always,push}`): its
//     words read by jhon's own option tables (ownerAct); its first word that
//     is no option is grant or mode and a later word is one the shell
//     computes (a glob, "$@", a substitution, xargs's input); or that first
//     word is itself computed (`$(echo grant)`, `${x:-grant}`, `gran[t]`, an
//     array) and its later words, or a word list the line binds that opens
//     with grant or mode, read as a grant or a mode (a writing option of
//     grant.GrantOptions, a class, a mode).
//  R2 in an editor's or an interpreter's own argument text (`nvim -c
//     '!…'`, `python -c`, `awk 'BEGIN{system(…)}'`): `grant` or `mode` right
//     after a program word that opens as a path or is computed (`/tmp/j`,
//     `./j`, `~/j`, `$J`), with,
//     before the end of that command (`;`, `|`, `&`, a newline), a writing
//     option or a class, or a mode. `jhon grant …` in such a text is left to
//     the class rule, which asks it as main did.
//
// What stays unread: words computed at run time inside another language
// ('--al'+'ways'), a file or input read at run time, and a program put first
// on PATH by an earlier call. With the sandbox off the guards are a best
// effort for every owner's act; the sandbox mounts jhon's state read-only
// and is the boundary.

// quietPrograms run nothing with their words: echo's and printf's are
// printed, test's compared, grep's and rg's matched.
var quietPrograms = set("echo", "printf", ":", "true", "false", "test", "[", "[[", "grep", "egrep", "fgrep", "rg", "ag")

// lineArgPrograms run a line or code given as their own argument: editors
// (vim's -c, emacs's --eval) and interpreters (-c, -e, an awk program).
var lineArgPrograms = set("vim", "nvim", "vi", "view", "gvim", "ex", "emacs", "emacsclient",
	"python", "python3", "perl", "ruby", "node", "nodejs", "bun", "deno", "php", "lua", "tclsh",
	"awk", "gawk", "mawk", "nawk", "osascript")

// actWords are the subcommand words ownerAct keys on.
var actWords = set("grant", "mode", "ldd", "workspace", "accept")

// computedActs are the acts that give a permission, the ones a computed
// word fails closed for. `workspace` and `ldd` keep the reading of their
// literal words: other programs take those subcommands with a computed word
// every day (`yarn workspace "$pkg" test`, `terraform workspace select
// "$env"`), and neither act gives the agent a permission.
var computedActs = set("grant", "mode", "accept")

// legacyOwnerAct is ownerAct as main (2d12326) read it: jhon's own options
// --root <p>, --for <d>, --json and grant's --list skipped, then a mode, an
// LDD switch, join or leave, a class or --revoke.
func legacyOwnerAct(words []string) string {
	for i, w := range words {
		if !actWords[w] {
			continue
		}
	next:
		for j := i + 1; j < len(words); j++ {
			v := words[j]
			switch {
			case v == "--root" || v == "--for" || w == "accept" && (v == "--reason" || v == "--change"):
				j++
			case v == "--json" || (w == "grant" && v == "--list"):
			case w == "mode" && slices.Contains(grant.Modes, v):
				return "mode"
			case w == "ldd" && (v == lddswitch.On || v == lddswitch.Off):
				return "ldd"
			case w == "workspace" && (v == "join" || v == "leave"):
				return "workspace"
			case w == "grant" && (slices.Contains(grant.Classes, v) || v == "--revoke"):
				return "grant"
			case w == "accept" && acceptKind(words, v):
				return "accept"
			default:
				break next
			}
		}
	}
	return ""
}

// maxBraceWords bounds brace expansion: a word that expands to more is
// left as it is, read as one the shell computes (b).
const maxBraceWords = 256

// expandBraces is w as the shell's brace expansion makes it: every comma
// list `{a,b}` and sequence `{1..3}`, `{a..c}`, nested and in any part of
// the word, an empty result dropped as the shell drops it. A word with a
// parameter (`${…}`) is left whole; ok is false when one expands past
// maxBraceWords or a brace does not close.
func expandBraces(w string) (out []string, ok bool) {
	if !strings.Contains(w, "{") || strings.Contains(w, "${") {
		return []string{w}, true
	}
	open, closeAt, alts := braceAt(w)
	if open < 0 {
		return []string{w}, true
	}
	if alts == nil {
		return nil, false
	}
	for _, a := range alts {
		more, ok := expandBraces(w[:open] + a + w[closeAt+1:])
		if !ok {
			return nil, false
		}
		for _, m := range more {
			if m != "" {
				out = append(out, m)
			}
		}
		if len(out) > maxBraceWords {
			return nil, false
		}
	}
	return out, true
}

// braceAt is the first brace of w that expands: its offsets and its
// alternatives (a list's parts or a sequence's members); open is -1 for
// none, alts nil for one that does not close or expands too far.
func braceAt(w string) (open, closeAt int, alts []string) {
	for i := 0; i < len(w); i++ {
		if w[i] != '{' {
			continue
		}
		depth, comma := 0, []int{}
		for j := i; j < len(w); j++ {
			switch w[j] {
			case '{':
				depth++
			case ',':
				if depth == 1 {
					comma = append(comma, j)
				}
			case '}':
				depth--
				if depth > 0 {
					continue
				}
				body := w[i+1 : j]
				if len(comma) > 0 {
					from := i + 1
					for _, c := range comma {
						alts = append(alts, w[from:c])
						from = c + 1
					}
					return i, j, append(alts, w[from:j])
				}
				if seq, ok := braceSequence(body); ok {
					return i, j, seq
				}
				j = len(w) // a brace with no list: literal, look for the next
			}
		}
		if depth > 0 {
			return i, -1, nil
		}
	}
	return -1, -1, nil
}

// braceSequence is a sequence body's members, `1..3` or `a..c`, with an
// optional step; ok is false for no sequence.
func braceSequence(body string) ([]string, bool) {
	parts := strings.Split(body, "..")
	if len(parts) < 2 || len(parts) > 3 {
		return nil, false
	}
	step := 1
	if len(parts) == 3 {
		s, err := strconv.Atoi(parts[2])
		if err != nil || s == 0 {
			return nil, false
		}
		step = max(s, -s)
	}
	var lo, hi int
	letters := len(parts[0]) == 1 && len(parts[1]) == 1 && !isDigit(parts[0][0]) && !isDigit(parts[1][0])
	if letters {
		lo, hi = int(parts[0][0]), int(parts[1][0])
	} else {
		a, err1 := strconv.Atoi(parts[0])
		b, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil {
			return nil, false
		}
		lo, hi = a, b
	}
	dir := 1
	if hi < lo {
		dir = -1
	}
	var out []string
	for v := lo; (dir > 0 && v <= hi) || (dir < 0 && v >= hi); v += dir * step {
		if len(out) > maxBraceWords {
			return nil, true
		}
		if letters {
			out = append(out, string(rune(v)))
		} else {
			out = append(out, strconv.Itoa(v))
		}
	}
	return out, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' || c == '-' || c == '+' }

// expandWords is words with brace expansion applied; ok is false when a
// word cannot be expanded within bounds.
func expandWords(words []string) (out []string, ok bool) {
	ok = true
	for _, w := range words {
		ws, good := expandBraces(w)
		if !good {
			ok = false
			ws = []string{w}
		}
		out = append(out, ws...)
	}
	return out, ok
}

// computedWord is a word the shell computes, or a mark the reader leaves
// for one: a glob, a brace, a parameter, a substitution, xargs's input.
func computedWord(w string) bool { return unreadWord(w) || w == "<xargs input>" }

// computedAct is the act word sub opens with (its first word that is no
// option), when a later word of sub is one the shell computes (b); "" else.
func computedAct(sub []string) string {
	at := slices.IndexFunc(sub, func(w string) bool { return !strings.HasPrefix(w, "-") })
	if at < 0 || !computedActs[sub[at]] {
		return ""
	}
	if slices.ContainsFunc(sub[at+1:], computedWord) {
		return sub[at]
	}
	return ""
}

// pathChange is a line that changes where the shell finds a bare name:
// PATH assigned or exported, zsh's path array, `hash -p`.
var pathChange = lazyregexp.New(`(?:^|[^\w])(?:PATH\+?=|path\+?=\(|export\s+PATH\b|hash\s+(?:-\w+\s+)*-p\b)`)

// mayBeJhon is whether p may be jhon under another name (R0): run by a path
// or a computed name, or by a bare name the line defines or finds after
// changing PATH.
func mayBeJhon(p shellparse.Program, ctx *Ctx) bool {
	w := at(p.Argv, 0)
	if strings.Contains(w, "/") || computedWord(w) {
		return true
	}
	return ctx.defined[shellparse.Base(w)] || pathChange.MatchString(ctx.line)
}

// readsAsAct is the act words read as, by a word of jhon's own: a writing
// option of grant's table or a class (grant), a mode (mode); "" for none.
func readsAsAct(words []string) string {
	for _, v := range words {
		if o, ok := grant.OptionOf(grant.GrantOptions, v); ok && o.Writes || slices.Contains(grant.Classes, v) {
			return "grant"
		}
	}
	for _, v := range words {
		if slices.Contains(grant.Modes, v) {
			return "mode"
		}
	}
	for _, v := range words {
		if acceptKind(words, v) {
			return "accept"
		}
	}
	return ""
}

// acceptKind is whether v, one of words, reads as a kind of `jhon accept`:
// finding and round are common words, so they read as one only with
// accept's own --reason (`echo accept round` is no act, as on main).
func acceptKind(words []string, v string) bool {
	return v == grant.AcceptDataAccess || slices.Contains(grant.AcceptKinds, v) &&
		slices.ContainsFunc(words, func(w string) bool { return w == "--reason" || strings.HasPrefix(w, "--reason=") })
}

// computedFirstAct is R1's second half: sub's first word that is no option
// is computed, and its later words, or a word list the line binds whose
// first word is grant or mode, read as a grant or a mode.
func computedFirstAct(sub, bound []string) string {
	at := slices.IndexFunc(sub, func(w string) bool { return !strings.HasPrefix(w, "-") })
	if at < 0 || !computedWord(sub[at]) {
		return ""
	}
	if act := readsAsAct(sub[at+1:]); act != "" {
		return act
	}
	for _, t := range bound {
		f := strings.Fields(t)
		if len(f) > 0 && computedActs[f[0]] {
			if act := readsAsAct(f[1:]); act == f[0] || act != "" && f[0] == "grant" {
				return f[0]
			}
		}
	}
	return ""
}

// lineWords splits a command of a line-running argument into words:
// whitespace, quotes, parentheses, brackets, braces, commas, an editor's
// `:!`, and a redirect's `<` and `>`.
func lineWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || strings.ContainsRune(`'"()[]{},:!<>`+"`", r)
	})
}

// textCommands are a line-running argument's commands: split at `;`, `|`,
// `&` and newlines.
var textCommands = lazyregexp.New(`[;|&\n]`)

// programPath is whether a word of a line-running text runs a program by a
// path or a computed name: it opens with /, ./, ../, ~/ or $. A word that
// only holds a / (`s/jhon`, `30m/jhon` in a substitution) is text: a
// program run as `bin/x` inside such a text is left unread.
func programPath(w string) bool {
	for _, p := range []string{"/", "./", "../", "~/", "$"} {
		if strings.HasPrefix(w, p) {
			return true
		}
	}
	return false
}

// textAct is the owner's act a line-running argument holds (R2): `grant`
// or `mode` right after a program word that is a path or computed, and,
// before the end of that command, a writing option of grant's table or a
// class (grant), or a mode (mode).
func textAct(arg string) string {
	for _, c := range textCommands.Split(arg, -1) {
		ws := lineWords(c)
		for i := 1; i < len(ws); i++ {
			if !computedActs[ws[i]] || !programPath(ws[i-1]) {
				continue
			}
			if act := readsAsAct(ws[i+1:]); act == ws[i] || act != "" && ws[i] == "grant" {
				return ws[i]
			}
		}
	}
	return ""
}

// actWhat is what each owner's act changes.
var actWhat = map[string]string{"grant": "creates or revokes a grant", "mode": "sets a permission mode", "ldd": "turns LDD on or off", "workspace": "joins or leaves a workspace",
	"accept": "accepts what the merge check holds"}

// actRefusal is main's refusal of each owner's act.
var actRefusal = map[string]string{"grant": grantAct, "mode": modeAct, "ldd": lddAct, "workspace": workspaceAct, "accept": acceptAct}

// acceptAct is the refusal of `jhon accept` (T350 R6): the owner's decision
// on what the merge check holds, refused to every agent as a grant is.
const acceptAct = "an acceptance is the owner's act; no agent records one: the owner runs `! jhon accept data-access <commit> --reason \"<why>\"`"

// acceptRefusal is acceptAct naming the kind words type (S11).
func acceptRefusal(words []string) string {
	if i := slices.IndexFunc(words, func(w string) bool { return slices.Contains(grant.AcceptKinds, w) }); i >= 0 && words[i] != grant.AcceptDataAccess {
		return strings.Replace(acceptAct, "data-access <commit>", words[i]+map[string]string{grant.AcceptFinding: " <name>"}[words[i]], 1)
	}
	return acceptAct
}

// jhonAccepts is whether jhon's own words (by its name) run `jhon accept`
// but its help: every one is the owner's, as every `jhon grant` is.
func jhonAccepts(words []string) bool {
	return len(words) > 0 && words[0] == "accept" && !(len(words) == 2 && (words[1] == "--help" || words[1] == "-h"))
}

// ownAct is a refusal of this rule (R3): its own words, never the
// destructive tail (Finding.Plain).
func ownAct(what, why string) Finding {
	f := deny(what, why)
	f.Plain = true
	return f
}

// ownerActFinding is the refusal of an owner's act named by p's words, if
// any (argv: its words as the reader gives them, xargs's input marked).
// main's reading first, with main's words; then, for a program that may be
// jhon under another name, R1; then R2 for an editor or an interpreter.
func ownerActFinding(p shellparse.Program, name string, argv []string, ctx *Ctx) []Finding {
	var words []string
	for _, a := range argv {
		if a != "<xargs input>" {
			words = append(words, a)
		}
	}
	// An acceptance's refusal is its own words, which name the owner's
	// command (S11), never the destructive tail.
	if legacy := legacyOwnerAct(words); legacy == "accept" || name == "jhon" && jhonAccepts(words) {
		return []Finding{ownAct(name+" accept", acceptRefusal(words))}
	} else if legacy != "" {
		return []Finding{deny(name+" "+legacy, actRefusal[legacy])}
	}
	if !quietPrograms[name] && mayBeJhon(p, ctx) {
		if f := jhonWordsFinding(name, argv, ctx); f != nil {
			return []Finding{*f}
		}
	}
	if lineArgPrograms[name] {
		for _, a := range words {
			if act := textAct(a); act != "" {
				return []Finding{ownAct(name+" "+act, fmt.Sprintf("the line it is given runs a program by a path or a computed name, which may be jhon under another name, with the words of `jhon %s` (which %s); if that program is jhon, the owner runs the line; if it is not, name it by its own name", act, actWhat[act]))}
			}
		}
	}
	return nil
}

// jhonWordsFinding is R1 for argv, the words of a program that may be jhon
// under another name (what names it in the refusal): nil when they read as
// no owner's act.
func jhonWordsFinding(what string, argv []string, ctx *Ctx) *Finding {
	exp, _ := expandWords(argv)
	var plain []string
	for _, w := range exp {
		if w != "<xargs input>" {
			plain = append(plain, w)
		}
	}
	act := ownerAct(plain)
	if act == "" && legacyOwnerAct(plain) == "accept" {
		act = "accept"
	}
	if act != "" {
		f := ownAct(what+" "+act, fmt.Sprintf("it is run by a path or a name the line computes or defines, so it may be jhon under another name, and its words, read as the shell builds them (options in any order, braces expanded), are `jhon %s`'s, which %s: if it is jhon, the owner runs this line; if it is not, the owner runs it too, or name the program by its own name", act, actWhat[act]))
		return &f
	}
	act = computedAct(exp)
	if act == "" {
		bound, _ := ctx.lineTextsOf()
		act = computedFirstAct(exp, bound)
	}
	if act == "" {
		return nil
	}
	f := ownAct(what+" "+act, fmt.Sprintf("it is run by a path or a name the line computes or defines, so it may be jhon under another name, and a word the shell builds (a glob, a brace, a variable such as \"$@\", a substitution, xargs's input) stands where jhon reads `%s` or its options, so the guard cannot tell it is no `jhon %s` (which %s): write every word literally, or the owner runs the line", act, act, actWhat[act]))
	return &f
}

// goRunActFinding is R1 for `go run <jhon's package>`'s own words (sub),
// which ownerActFinding cannot see past `run <package>`.
func goRunActFinding(sub []string, ctx *Ctx) []Finding {
	if f := jhonWordsFinding("go run jhon", sub, ctx); f != nil {
		return []Finding{*f}
	}
	return nil
}
