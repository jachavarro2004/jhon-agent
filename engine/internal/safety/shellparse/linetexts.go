package shellparse

import (
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"mvdan.cc/sh/v3/syntax"
)

// A LineText is a literal word list a line holds (LineTexts), and whether
// it stands where the shell binds it to a name or to the positional
// parameters (Bound): an assignment's value (a prefix assignment's, an
// `env NAME=value`'s, `+=`'s and an array's elements included), a `set`
// operand, a `for` list, a here-string, `printf -v`'s arguments, a
// parameter's default or alternative, echo's and printf's arguments inside
// a substitution, and the arguments of a call to a function the line
// defines whose body runs a positional parameter as its command word. Any
// other quoted string, wherever it stands, is not bound.
type LineText struct {
	Text  string
	Bound bool
}

// LineTexts are the literal word lists src holds that may be the value of
// a word the shell computes (T228's general rule, phase2-guards L125): each
// quoted string and `$'…'` word, wherever it stands; a here-string's word;
// an array literal's elements, each and joined; the value of every
// assignment, a prefix assignment's, `env NAME=value`'s and `+=`'s
// included; the operands of `set`, each and joined; a `for` loop's list,
// each and joined; the arguments of `printf -v` and of echo and printf
// inside a substitution, joined (nested substitutions and `;` lists
// included); the arguments of a call to a function src defines, each and
// joined; and the word of a parameter's default, assignment or alternative
// (`${X:-w}`, `${X:=w}`, `${X:+w}`). Each holds no expansion. In the order
// src gives them, each once, Bound when any place that gives it binds it;
// nil when src does not parse.
func LineTexts(src string) []LineText {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return nil
	}
	funcs, runs := map[string]bool{}, map[string]bool{}
	syntax.Walk(f, func(n syntax.Node) bool {
		if x, ok := n.(*syntax.FuncDecl); ok && x.Name != nil {
			funcs[x.Name.Value] = true
			syntax.Walk(x.Body, func(m syntax.Node) bool {
				if c, ok := m.(*syntax.CallExpr); ok && len(c.Args) > 0 && positionalWord(c.Args[0]) {
					runs[x.Name.Value] = true
				}
				return true
			})
		}
		return true
	})
	var out []LineText
	at := map[string]int{}
	add := func(s string, bound bool) {
		if strings.TrimSpace(s) == "" {
			return
		}
		if i, ok := at[s]; ok {
			out[i].Bound = out[i].Bound || bound
			return
		}
		at[s] = len(out)
		out = append(out, LineText{s, bound})
	}
	// words adds each literal word of ws and those joined.
	words := func(ws []*syntax.Word, bound bool) {
		var lits []string
		for _, w := range ws {
			if v, ok := literal(w); ok {
				add(v, bound)
				lits = append(lits, v)
			}
		}
		if len(lits) > 1 {
			add(strings.Join(lits, " "), bound)
		}
	}
	// joined adds the literal words of ws joined, as one output.
	joined := func(ws []*syntax.Word) {
		var lits []string
		for _, w := range ws {
			if v, ok := literal(w); ok {
				lits = append(lits, v)
			}
		}
		add(strings.Join(lits, " "), true)
	}
	syntax.Walk(f, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.SglQuoted:
			if x.Dollar {
				add(AnsiC(x.Value), false)
			} else {
				add(x.Value, false)
			}
		case *syntax.DblQuoted:
			if v, ok := literal(&syntax.Word{Parts: []syntax.WordPart{x}}); ok {
				add(v, false)
			}
		case *syntax.Redirect:
			if x.Op == syntax.WordHdoc {
				if v, ok := literal(x.Word); ok {
					add(v, true)
				}
			}
		case *syntax.Assign:
			if x.Array != nil {
				var ws []*syntax.Word
				for _, e := range x.Array.Elems {
					if e.Value != nil {
						ws = append(ws, e.Value)
					}
				}
				words(ws, true)
			} else if v, ok := literal(x.Value); ok {
				add(v, true)
			}
		case *syntax.WordIter:
			words(x.Items, true)
		case *syntax.ParamExp:
			if x.Exp != nil && x.Exp.Word != nil {
				switch x.Exp.Op {
				case syntax.DefaultUnset, syntax.DefaultUnsetOrNull, syntax.AssignUnset, syntax.AssignUnsetOrNull,
					syntax.AlternateUnset, syntax.AlternateUnsetOrNull:
					if v, ok := literal(x.Exp.Word); ok {
						add(v, true)
					}
				}
			}
		case *syntax.CmdSubst:
			for _, st := range x.Stmts {
				substPrints(st, joined)
			}
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				break
			}
			name, _ := literal(x.Args[0])
			switch {
			case name == "set":
				args := x.Args[1:]
				if len(args) > 0 {
					if v, _ := literal(args[0]); v == "--" {
						args = args[1:]
					}
				}
				words(args, true)
			case name == "printf" && len(x.Args) > 3:
				if v, _ := literal(x.Args[1]); v == "-v" {
					joined(x.Args[4:])
					words(x.Args[3:], true)
				}
			case name == "env":
				for _, a := range x.Args[1:] {
					if v, ok := literal(a); ok && Assignment.MatchString(v) {
						_, val, _ := strings.Cut(v, "=")
						add(val, true)
					}
				}
			case funcs[name]:
				words(x.Args[1:], runs[name])
			}
		}
		return true
	})
	return out
}

// positionalWord is whether w is a positional parameter alone: `$1`,
// `"$@"`, `$*`, `${1}`.
func positionalWord(w *syntax.Word) bool {
	parts := w.Parts
	if len(parts) == 1 {
		if q, ok := parts[0].(*syntax.DblQuoted); ok {
			parts = q.Parts
		}
	}
	if len(parts) != 1 {
		return false
	}
	p, ok := parts[0].(*syntax.ParamExp)
	if !ok || p.Param == nil {
		return false
	}
	n := p.Param.Value
	return n == "@" || n == "*" || n != "" && n[0] >= '0' && n[0] <= '9'
}

// substPrints adds, through add, the arguments of each echo or printf a
// substitution's statement runs, in a list or a pipeline's first part.
func substPrints(st *syntax.Stmt, add func([]*syntax.Word)) {
	switch c := st.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) == 0 {
			return
		}
		switch name, _ := literal(c.Args[0]); name {
		case "echo":
			args := c.Args[1:]
			for len(args) > 0 {
				if v, _ := literal(args[0]); echoFlags.MatchString(v) {
					args = args[1:]
					continue
				}
				break
			}
			add(args)
		case "printf":
			if len(c.Args) > 2 {
				add(c.Args[2:])
			}
			if len(c.Args) > 1 {
				add(c.Args[1:2])
			}
		}
	case *syntax.BinaryCmd:
		substPrints(c.X, add)
		substPrints(c.Y, add)
	case *syntax.Block:
		for _, s := range c.Stmts {
			substPrints(s, add)
		}
	case *syntax.Subshell:
		for _, s := range c.Stmts {
			substPrints(s, add)
		}
	}
}

// zshForms are spellings the parser refuses, each with the bash spelling of
// the same reading: zsh's parameter flags or word splitting (`${(z)X}`,
// `${=X}`, `${~X}`, `$=X`) read as the parameter, a zsh glob qualifier glued
// to a word (`rm(N)`) dropped, and a bracket glob that opens a command
// (`r[m] …`, which the parser takes for an array's element) escaped, so
// the reader keeps it as written.
var zshForms = []struct {
	re   *lazyregexp.Regexp
	repl string
}{
	{lazyregexp.New(`\$\{\([^()]*\)([A-Za-z_][A-Za-z0-9_]*|[0-9@*])`), "$${$1"},
	{lazyregexp.New(`\$\{[=~^]+([A-Za-z_][A-Za-z0-9_]*|[0-9@*])`), "$${$1"},
	{lazyregexp.New(`\$[=~^]+([A-Za-z_][A-Za-z0-9_]*)`), "$$$1"},
	{lazyregexp.New(`([^\s;&|()<>'"$` + "`" + `])\([A-Za-z0-9:.^,+\-\[\]]+\)(\s|$|;|&|\|)`), "$1$2"},
	{lazyregexp.New(`(^|[\s;&|(])([A-Za-z_][A-Za-z0-9_]*)\[([^\]=\s]*)\]([\s;&|)]|$)`), `$1$2\[$3\]$4`},
}

// ZshAsBash is src with zsh's spellings that the bash parser refuses
// written as bash reads the same command (zshForms), and whether any was:
// the reader judges such a line in both spellings (T228 B4, B5).
func ZshAsBash(src string) (string, bool) {
	out := src
	for _, z := range zshForms {
		out = z.re.ReplaceAllString(out, z.repl)
	}
	return out, out != src
}
