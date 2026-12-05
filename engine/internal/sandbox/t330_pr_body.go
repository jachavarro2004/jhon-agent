package sandbox

import (
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// prBodyWord identifies an explicit long --body on the two PR editing
// verbs. Only step over a prefix whose argument boundaries are known;
// an unfamiliar option may consume what looks like the --body flag.
func prBodyWord(c *syntax.CallExpr) (word *syntax.Word, attached bool) {
	a := c.Args
	if len(c.Assigns) != 0 || len(a) < 4 || a[0].Lit() != "gh" || a[1].Lit() != "pr" {
		return nil, false
	}
	verb := a[2].Lit()
	if verb != "create" && verb != "edit" {
		return nil, false
	}
	for i := 3; i < len(a); i++ {
		lit := a[i].Lit()
		if verb == "edit" && i == 3 && lit != "" && strings.Trim(lit, "0123456789") == "" {
			continue // the optional PR number
		}
		first, ok := a[i].Parts[0].(*syntax.Lit)
		if !ok {
			break
		}
		name, _, joined := strings.Cut(first.Value, "=")
		if !joined && name != lit {
			break // the apparent option continues in another word part
		}
		switch name {
		case "--body":
			if joined {
				return a[i], true
			}
			if i+1 < len(a) {
				return a[i+1], false
			}
			return nil, false
		case "--title", "-t", "--base", "-B", "--head", "-H", "--repo", "-R", "--label", "--add-reviewer":
			if name == "--label" && verb != "create" || name == "--add-reviewer" && verb != "edit" {
				return nil, false
			}
			if !joined {
				i++ // these options take the next word as their value
			}
		case "--draft":
			// Boolean: it doesn't take the next word as its value.
		default:
			return nil, false
		}
	}
	return nil, false
}

// escapedPRBody accepts one plain double-quoted string with escaped
// dollars and backticks, optionally followed in the same word by an
// ordinary single-quoted suffix. No interpreted parts are allowed.
func escapedPRBody(w *syntax.Word, attached bool) bool {
	parts := w.Parts
	if attached {
		if parts[0].(*syntax.Lit).Value != "--body=" {
			return false
		}
		parts = parts[1:]
	}
	if len(parts) == 2 {
		if suffix, ok := parts[1].(*syntax.SglQuoted); ok && !suffix.Dollar {
			parts = parts[:1] // already literal; prove the double-quoted part below
		}
	}
	if len(parts) != 1 {
		return false
	}
	q, ok := parts[0].(*syntax.DblQuoted)
	if !ok || q.Dollar {
		return false
	}
	for _, p := range q.Parts {
		lit, ok := p.(*syntax.Lit)
		if !ok {
			return false
		}
		for i := 0; i < len(lit.Value); i++ {
			switch lit.Value[i] {
			case '\\':
				i++
			case '$', '`':
				return false
			}
		}
	}
	return true
}

const prBodyExample = "'Use `example` and $5'"
const prBodyNote = keptNote + "the shell may interpret the inline --body; fix: pass literal Markdown in single quotes, for example --body " + prBodyExample

// keptForPRBody diagnoses the body only if replacing that word with the
// literal example makes the same line eligible under the normal checks.
// The example is never executed, and the rewritten line is never shown.
func keptForPRBody(h Host, in Input, shell, line string) bool {
	f := parseLine(line)
	if f == nil {
		return false
	}
	var fixed string
	zsh := filepath.Base(shell) == "zsh"
	syntax.Walk(f, func(n syntax.Node) bool {
		if fixed != "" {
			return false
		}
		if c, ok := n.(*syntax.CallExpr); ok {
			if w, attached := prBodyWord(c); w != nil && !literalWord(w, zsh) && !escapedPRBody(w, attached) {
				example := prBodyExample
				if attached {
					example = "--body=" + example
				}
				fixed = line[:w.Pos().Offset()] + example + line[w.End().Offset():]
			}
		}
		return fixed == ""
	})
	return fixed != "" && RunsOutside(h, in, []string{shell, "-c", fixed})
}
