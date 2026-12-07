package guard

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// The general rule (T228, phase2-guards L125, the owner's choice L135):
// the ways a line can bind a value to a word the shell computes are an open
// list (positional parameters, `read`, `printf -v`, loops, arrays,
// operators, indirection, zsh's flags, a prefix assignment a string
// expands), so the guard does not hunt them. Whenever a command word, or
// the operand of a wrapper the reader unwraps (which reaches judgeOne as a
// command word), stays unread, every literal text the line hands a name or
// the positional parameters (shellparse.LineTexts, Bound: an assignment's value, a
// prefix assignment's and `env NAME=value`'s included, `set` operands, a
// `for` list, a here-string, `printf -v`'s arguments, a parameter's default
// or alternative, echo and printf inside a substitution, the arguments of
// a function the line defines whose body runs a positional parameter as
// its command word) is judged on the strict side as what may run: as a line
// of its own, as its words, and in the word's place before the command's
// other words (each of the word's expansions given that text, its operator
// applied). A text that judges allow adds nothing; a refusal or a question
// is the line's, labelled with the word that may run it. A quoted string
// the line hands no name (an ssh helper's remote command, a commit
// message, a hook's payload) is not judged here. What stays open (L111): a
// value the line does not write: a file, a program's output the reader
// does not know, the environment, arguments from outside.

// maxLineTexts and maxLineTextWords bound the texts the general rule
// judges for one line: past them the line is refused (tooManyTexts).
// maxGeneralReadings bounds the readings it judges for one line, each
// text as a line and as its words, and in each unread word's place;
// maxInPlaceWords is the longest text read in a word's place.
const (
	maxLineTexts       = 64
	maxLineTextWords   = 2048
	maxGeneralReadings = 512
	maxInPlaceWords    = 4
)

// lineTextsOf is the literal texts the line binds (shellparse.LineText.Bound), read
// once per line, and whether they are past the bounds.
func (ctx *Ctx) lineTextsOf() (texts []string, over bool) {
	if ctx.gen == nil {
		ctx.gen = &generalState{judged: map[string]bool{}}
		all := shellparse.LineTexts(ctx.line)
		if alt, ok := shellparse.ZshAsBash(ctx.line); ok && all == nil {
			all = shellparse.LineTexts(alt)
		}
		for _, t := range all {
			if t.Bound {
				ctx.gen.texts = append(ctx.gen.texts, t.Text)
			}
		}
		n := 0
		for _, t := range ctx.gen.texts {
			n += len(strings.Fields(t))
		}
		ctx.gen.over = len(ctx.gen.texts) > maxLineTexts || n > maxLineTextWords
	}
	return ctx.gen.texts, ctx.gen.over
}

// generalState is the general rule's state for one line: its texts, and
// the readings it has judged (each once).
type generalState struct {
	texts    []string
	over     bool
	refused  bool
	judged   map[string]bool
	readings int
}

// tooManyTexts is the refusal of a line whose literal texts are more than
// the general rule judges behind a computed command word.
func tooManyTexts() Finding {
	f := deny("a computed command word on a line of more than "+strconv.Itoa(maxLineTexts)+" literal texts, "+strconv.Itoa(maxLineTextWords)+
		" words in them or "+strconv.Itoa(maxGeneralReadings)+" readings of them", "any of them may be what the word runs, and the guard reads no more")
	f.Fix = commandWordFix
	return f
}

// refuseOnce is the refusal tooManyTexts, said once per line.
func (g *generalState) refuseOnce() []Finding {
	if g.refused {
		return nil
	}
	g.refused = true
	return []Finding{tooManyTexts()}
}

// spend counts one reading of the general rule; false past the bound.
func (g *generalState) spend() bool {
	g.readings++
	return g.readings <= maxGeneralReadings
}

// wordRef is one expansion in a word: a substitution's marker, a
// parameter expansion with braces, a name with a zsh subscript, a
// positional or special parameter.
var wordRef = lazyregexp.New(`\$\(\(…\)\)|\$\(…\)|` + "`…`" + `|\$\{[^{}]*\}|\$[A-Za-z_][A-Za-z0-9_]*(?:\[[^\]]*\])?|\$[0-9@*]`)

// expansion is the parts of a braced parameter expansion: its name, a
// subscript, and the operator with its word.
var expansion = lazyregexp.New(`^\$\{([!#]?)([A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*])(\[[^\]]*\])?(.*)\}$`)

// applyOp is the expansion m given the value v: the string operators
// (`#`, `##`, `%`, `%%`, `/`, `//`, `:n`, `:n:m`, `,,`, `^^`, `,`, `^`) and
// the default, assignment and alternative ones applied as the shell does
// for a set value; any other form (a subscript, indirection, a marker) is
// v itself.
func applyOp(m, v string) string {
	g := expansion.FindStringSubmatch(m)
	if g == nil || g[1] != "" || g[3] != "" {
		return v
	}
	op := g[4]
	switch {
	case op == "":
		return v
	case strings.HasPrefix(op, "##"):
		return trimGlob(v, op[2:], true, true)
	case strings.HasPrefix(op, "#"):
		return trimGlob(v, op[1:], true, false)
	case strings.HasPrefix(op, "%%"):
		return trimGlob(v, op[2:], false, true)
	case strings.HasPrefix(op, "%"):
		return trimGlob(v, op[1:], false, false)
	case strings.HasPrefix(op, "//"):
		p, r, _ := strings.Cut(op[2:], "/")
		if p == "" {
			return v
		}
		return strings.ReplaceAll(v, p, r)
	case strings.HasPrefix(op, "/"):
		p, r, _ := strings.Cut(op[1:], "/")
		if p == "" {
			return v
		}
		return strings.Replace(v, p, r, 1)
	case op == ",,":
		return strings.ToLower(v)
	case op == "^^":
		return strings.ToUpper(v)
	case op == ",", op == "^":
		if v == "" {
			return v
		}
		r := []rune(v)
		if op == "," {
			r[0] = unicode.ToLower(r[0])
		} else {
			r[0] = unicode.ToUpper(r[0])
		}
		return string(r)
	case strings.HasPrefix(op, ":+"), strings.HasPrefix(op, "+"):
		if strings.HasPrefix(op, ":+") && v == "" {
			return ""
		}
		return strings.TrimLeft(op, ":+")
	case strings.HasPrefix(op, ":-"), strings.HasPrefix(op, ":="):
		if v == "" {
			return op[2:]
		}
		return v
	case strings.HasPrefix(op, ":") && len(op) > 1:
		f := strings.Split(strings.TrimSpace(op[1:]), ":")
		start, err := strconv.Atoi(strings.TrimSpace(f[0]))
		if err != nil {
			return v
		}
		if start < 0 {
			start += len(v)
		}
		start = max(0, min(start, len(v)))
		end := len(v)
		if len(f) > 1 {
			if n, err := strconv.Atoi(strings.TrimSpace(f[1])); err == nil {
				if n < 0 {
					end = max(start, len(v)+n)
				} else {
					end = min(len(v), start+n)
				}
			}
		}
		return v[start:end]
	}
	return v
}

// trimGlob is v with the shortest (or longest) prefix (or suffix) that the
// glob pattern p matches removed, as `${v#p}` and its kin do.
func trimGlob(v, p string, prefix, longest bool) string {
	n := len(v)
	try := func(i int) (string, bool) {
		part := v[:i]
		if !prefix {
			part = v[n-i:]
		}
		if ok, err := path.Match(p, part); err == nil && ok {
			if prefix {
				return v[i:], true
			}
			return v[:n-i], true
		}
		return "", false
	}
	if longest {
		for i := n; i >= 0; i-- {
			if s, ok := try(i); ok {
				return s
			}
		}
		return v
	}
	for i := 0; i <= n; i++ {
		if s, ok := try(i); ok {
			return s
		}
	}
	return v
}

// textFields are the words a text gives as an unquoted expansion: split on
// blanks, and on the characters the line sets IFS to.
func textFields(t string, vars map[string]string) []string {
	ifs, ok := vars["IFS"]
	if !ok {
		return strings.Fields(t)
	}
	return strings.FieldsFunc(t, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(ifs, r) })
}

// keepJudged are the findings of a text the general rule judged that are
// the line's: a refusal, or a question that is not the class rule's.
func keepJudged(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Level == "deny" || f.Level == "ask" && f.Cls != unreadable {
			out = append(out, f)
		}
	}
	return out
}

// generalFindings are the general rule's findings for p, whose command
// word argv[0] the guard cannot read: each text the line writes judged as
// a line, as its words, and in the word's place before argv's other words.
// Each reading is judged once per line, and counts against the strict
// readings' bound.
func generalFindings(p shellparse.Program, argv []string, ctx *Ctx, vars map[string]string, st *State, depth int, via []string) []Finding {
	// A text the rule judges is one of the line's texts already: inside it
	// the rule does not start again (each text is judged once, from the
	// line).
	if ctx.general {
		return nil
	}
	texts, over := ctx.lineTextsOf()
	if over {
		return ctx.gen.refuseOnce()
	}
	if len(texts) == 0 {
		return nil
	}
	word := argv[0]
	// A text judged here runs nowhere yet: its writes and its targets are
	// not the line's, and its directory is its own; a glob in it is not
	// read on disk (a quoted `*` would read every file of the folder as a
	// program): it gets the strict side.
	inner := *ctx
	inner.targets, inner.writes, inner.general = nil, nil, true
	fresh := func() *State { return &State{Dir: st.Dir, Lost: st.Lost, Links: st.Links.clone()} }
	var out []Finding
	judged := func(key string) bool {
		if ctx.gen.judged[key] {
			return true
		}
		ctx.gen.judged[key] = true
		return false
	}
	for _, t := range texts {
		var fs []Finding
		if !judged("line\x00" + t) {
			if !ctx.gen.spend() {
				return append(out, ctx.gen.refuseOnce()...)
			}
			fs = append(fs, judgeScript(t, &inner, vars, fresh(), depth, via, p.Envv)...)
			if ws := textFields(t, vars); len(ws) > 0 {
				fs = append(fs, judgeWordsOf(p, ws, &inner, vars, fresh(), depth, via)...)
			}
		}
		// In the word's place: each expansion in it given the text, for a
		// text of a few words (a program and its first words; a longer one
		// is judged as its own line above) and a word that is no path (a
		// path-shaped word runs the file it names, read by its last part).
		in := wordRef.ReplaceAllStringFunc(word, func(m string) string { return applyOp(m, t) })
		if in != word && len(strings.Fields(t)) <= maxInPlaceWords && !strings.Contains(wordRef.ReplaceAllString(word, ""), "/") {
			if ws := append(textFields(in, vars), argv[1:]...); len(ws) > 0 && !judged("word\x00"+strings.Join(ws, "\x00")) {
				if !ctx.gen.spend() {
					return append(out, ctx.gen.refuseOnce()...)
				}
				fs = append(fs, judgeWordsOf(p, ws, &inner, vars, fresh(), depth, via)...)
			}
		}
		out = append(out, written(word, keepJudged(fs))...)
	}
	return out
}

// written is fs, found in a text the line writes, each naming the word
// that may run it and its refusal the fix.
func written(word string, fs []Finding) []Finding {
	for i, f := range fs {
		if strings.Contains(f.What, " (written on the line, and the command word ") {
			continue
		}
		fs[i].What += " (written on the line, and the command word `" + word + "` may run it)"
		fs[i].Fix = commandWordFix
	}
	return fs
}

// dedupeContent drops a refusal of a credentials file that repeats, word
// for word, the reason of one already found for the same program: the
// refusal says it once (T228's round: `$E cat .env`).
func dedupeContent(out []Finding, from int) []Finding {
	keep := out[:from]
	for _, f := range out[from:] {
		if f.Level == "deny" && f.Content && slices.ContainsFunc(keep, func(k Finding) bool { return k.Level == "deny" && k.Content && k.Why == f.Why }) {
			continue
		}
		keep = append(keep, f)
	}
	return keep
}

// commandWordValue is the command word w with the expansions of names the
// line sets (vars) read as the shell reads them (judgeCommand): a default,
// an assignment, an alternative and a stop (lineDefaults), the string
// operators (applyOp) and the plain value; a subscript, indirection, a
// positional parameter, an IFS operation and a name the line does not set
// stay as written, for the shapes, the strict side and the general rule.
func commandWordValue(w string, vars map[string]string) string {
	return wordRef.ReplaceAllStringFunc(lineDefaults(w, vars), func(m string) string {
		if strings.HasPrefix(m, "${") {
			g := expansion.FindStringSubmatch(m)
			if g == nil || g[1] != "" || g[3] != "" || g[2] == "IFS" && g[4] != "" {
				return m
			}
			if v, ok := vars[g[2]]; ok {
				return applyOp(m, v)
			}
			return m
		}
		if !strings.ContainsAny(m, "[(`") {
			if v, ok := vars[m[1:]]; ok {
				return v
			}
		}
		return m
	})
}
