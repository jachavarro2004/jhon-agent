package guard

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"mvdan.cc/sh/v3/syntax"
)

// A wait loop is an `until` or `while` loop that sleeps: it polls for an
// output, a process, or a check to change. Unbounded, it outlives the agent
// that started it: a sub-agent that ends or is stopped leaves it sleeping
// forever, and only the owner can stop it (measured: two workers in one client
// session, 2026-10-27).
var (
	// loopHead is `until` or `while` where a command starts, in bash or in
	// fish, and not `while read`, which ends with its input.
	loopHead   = lazyregexp.New(`(?:^|[;&|(\n'"]|\bdo\b|\bthen\b|\belse\b)\s*(?:until|while)\s+`)
	readsInput = lazyregexp.New(`^(?:read|IFS)\b`)
	// loopBody is a bash `do ... done` or a fish `; ... end` after the head.
	loopBody = lazyregexp.New(`(?s)\bdo\b.*\bdone\b|;\s*.*\bend\b`)
	sleeps   = lazyregexp.New(`\bsleep\s`)
	// bounded is what ends a wait however long the condition takes: a
	// `timeout <n>` around it.
	bounded = lazyregexp.New(`\btimeout\s+(?:-[a-zA-Z]+\s+\S+\s+)*\d`)
)

// UnboundedWait is whether command runs a wait loop that nothing bounds: an
// `until` or `while` loop that sleeps, with no `timeout` around it. A `for`
// loop over a fixed range is bounded, so it is never one.
func UnboundedWait(command string) bool {
	if !sleeps.MatchString(command) || bounded.MatchString(command) {
		return false
	}
	for _, m := range loopHead.FindAllStringIndex(command, -1) {
		if readsInput.MatchString(command[m[1]:]) {
			continue
		}
		if loopBody.MatchString(command[m[1]:]) {
			return true
		}
	}
	return false
}

// waitHeads is how many wait loops UnboundedWait's reading reports in
// command: each loop head it reads, but a `while read`.
func waitHeads(command string) int {
	n := 0
	for _, m := range loopHead.FindAllStringIndex(command, -1) {
		if !readsInput.MatchString(command[m[1]:]) && loopBody.MatchString(command[m[1]:]) {
			n++
		}
	}
	return n
}

// shells are the programs whose -c string the reader reads as a line of
// its own.
var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "mksh"}

// WaitsInForeground is the positive proof the wait lift needs with the
// sandbox off (T273): every unbounded wait loop UnboundedWait's reading
// reports in command (waitHeads) is located by the shell reader as a loop
// statement of the line itself, or of the -c string of a shell it read,
// and runs in the foreground: in no statement put in the background, no
// coprocess, no process substitution, and a shell's string only under a
// program whose name it resolved to a static word (quotes and escapes
// removed) that names a shell. Default deny: a loop the reader does not
// locate that way (in a string given to eval, to a shell's input, to an
// interpreter or to any other program), a program it cannot name
// statically, or a line it cannot read gives no proof.
func WaitsInForeground(command string) bool {
	located, ok := foregroundLoops(command, 0)
	n := waitHeads(command)
	return ok && n > 0 && located == n
}

// foregroundLoops is how many loops (not `while read`) the reader locates in
// src and in the -c strings of the shells it runs, and false when one of
// them runs off the foreground or src cannot be read.
func foregroundLoops(src string, depth int) (int, bool) {
	if depth > 4 {
		return 0, false
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return 0, false
	}
	// The spans that run off the foreground.
	var off [][2]uint
	syntax.Walk(f, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.Stmt:
			if x.Background || x.Coprocess {
				off = append(off, [2]uint{x.Pos().Offset(), x.End().Offset()})
			}
		case *syntax.CoprocClause, *syntax.ProcSubst:
			off = append(off, [2]uint{x.Pos().Offset(), x.End().Offset()})
		}
		return true
	})
	foreground := func(n syntax.Node) bool {
		p := n.Pos().Offset()
		return !slices.ContainsFunc(off, func(s [2]uint) bool { return p >= s[0] && p < s[1] })
	}
	count, ok := 0, true
	syntax.Walk(f, func(n syntax.Node) bool {
		if !ok {
			return false
		}
		switch x := n.(type) {
		case *syntax.WhileClause:
			if readsLoop(x) {
				return true
			}
			if !foreground(x) {
				ok = false
				return false
			}
			count++
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				return true
			}
			name, static := staticWord(x.Args[0])
			if !static || !slices.Contains(shells, filepath.Base(name)) {
				return true
			}
			for j := 1; j+1 < len(x.Args); j++ {
				opt, static := staticWord(x.Args[j])
				if !static || !strings.HasPrefix(opt, "-") || strings.HasPrefix(opt, "--") {
					break
				}
				if !strings.Contains(opt, "c") {
					if opt == "-o" || opt == "+o" {
						j++
					}
					continue
				}
				script, static := staticWord(x.Args[j+1])
				if !static {
					break
				}
				if !foreground(x) {
					ok = false
					return false
				}
				c, good := foregroundLoops(script, depth+1)
				if !good {
					ok = false
					return false
				}
				count += c
				break
			}
		}
		return true
	})
	return count, ok
}

// readsLoop is whether a loop's condition opens with read (or an IFS
// assignment before it): it ends with its input, as UnboundedWait reads it.
func readsLoop(w *syntax.WhileClause) bool {
	if len(w.Cond) == 0 {
		return false
	}
	call, isCall := w.Cond[0].Cmd.(*syntax.CallExpr)
	if !isCall {
		return false
	}
	if len(call.Args) == 0 {
		return len(call.Assigns) > 0 && call.Assigns[0].Name != nil && call.Assigns[0].Name.Value == "IFS"
	}
	name, static := staticWord(call.Args[0])
	return static && name == "read" || len(call.Assigns) > 0 && call.Assigns[0].Name != nil && call.Assigns[0].Name.Value == "IFS"
}

// staticWord is a word's value when the shell gives it no expansion, its
// quotes and escapes removed, and whether it has one: `"nohup"`, `\nohup`
// and `'setsid'` are nohup and setsid; a variable or a substitution is not
// static.
func staticWord(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, p := range w.Parts {
		switch x := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescapeWord(x.Value, ""))
		case *syntax.SglQuoted:
			if x.Dollar {
				return "", false
			}
			b.WriteString(x.Value)
		case *syntax.DblQuoted:
			for _, q := range x.Parts {
				l, isLit := q.(*syntax.Lit)
				if !isLit {
					return "", false
				}
				b.WriteString(unescapeWord(l.Value, "\"\\$`\n"))
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// unescapeWord is s with each backslash escape removed, as the shell removes
// it: any character after a backslash outside quotes (only means ""), or
// only those of only inside double quotes.
func unescapeWord(s, only string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (only == "" || strings.IndexByte(only, s[i+1]) >= 0) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
