package guard

import (
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// A command word the guard cannot read (T228, odd/tasks/phase2-guards.md
// S10, S9, S11): the reader takes a program's first word as written, so a
// word the shell computes (`$E`, `"$@"`, `$(…)`, a glob, a brace) named a
// program of its own that no rule knows, and the line behind it was judged
// nowhere: `$E rm -rf ~` reached only the class rule's question and `$E cat
// .env` passed. Three readings close what the guard can see:
//
//   - R1, the line's own value (judgeCommand, lineValueWords): a value the
//     line gave the command word is read as the shell reads it, an empty
//     one dropped, one with blanks split, an array's elements in its place;
//   - R2, the strict side (commandWordFindings): a command word that stays
//     unread may become nothing, `--` or a wrapper, so the words after it
//     are judged as the program they may be, from each place strictRest
//     names: after the word itself, after each later `--` and after each
//     later word the shell rewrites;
//   - R8, a shell's string: such a word given `-c <string>` may be a shell,
//     whose string is judged as a line, its refusals and its questions but
//     the class rule's own.
//
// What stays open (the owner's decision, phase2-guards L111): a word only
// the shell computes with nothing the guard judges after it (`$(cat f) -rf
// ~`), which the class rule asks when its words hold a command it names and
// the sandbox contains when it is on.

// commandWordFix is the fix of a refusal a computed command word hid.
const commandWordFix = "Write the command itself, with no computed word in front of it."

// unreadCommandWord is whether w, a program's first word, is one the guard
// cannot read as written: empty (the shell runs the next word), a value
// with blanks a variable gave it behind a wrapper (the shell splits it),
// zsh's `=name` (the path of name), or a word the shell rewrites
// (unreadWord); `[` and `[[`, test's names, aside.
func unreadCommandWord(w string) bool {
	return w == "" || strings.ContainsAny(w, " \t\n") || len(w) > 1 && w[0] == '=' || w != "[" && w != "[[" && unreadWord(w)
}

// strictReading is a strict reading in progress (strictAfter): the words
// it judges after each word the shell may make anything, read in st; own
// says the reading is a command word's (commandWordFindings), whose
// program judged the credentials and the class rule of all its words.
type strictReading struct {
	words []string
	st    *State
	own   bool
}

// maxStrictJudged bounds how many word lists one line's strict readings
// judge: past it the line is refused, as one the guard cannot finish.
const maxStrictJudged = 4096

// coveredStrict is whether argv, read in st, is the tail of the words of a
// strict reading in progress: that reading already judges what follows
// each of its words the shell may rewrite, so argv's own command word adds
// no place to judge (and judging them again would recurse on itself).
func (ctx *Ctx) coveredStrict(argv []string, st *State) bool {
	return ctx.covered(argv, st, false)
}

// coveredOwn is coveredStrict for a command word's own strict reading.
func (ctx *Ctx) coveredOwn(argv []string, st *State) bool {
	return ctx.covered(argv, st, true)
}

func (ctx *Ctx) covered(argv []string, st *State, own bool) bool {
	for _, r := range ctx.strict {
		if r.st == st && (r.own || !own) && len(argv) <= len(r.words) && slices.Equal(argv, r.words[len(r.words)-len(argv):]) {
			return true
		}
	}
	return false
}

// spendStrict counts one word list a strict reading judges; false once the
// line has judged maxStrictJudged of them.
func (ctx *Ctx) spendStrict() bool {
	if ctx.strictLeft == nil {
		n := maxStrictJudged
		ctx.strictLeft = &n
	}
	if *ctx.strictLeft <= 0 {
		return false
	}
	*ctx.strictLeft--
	return true
}

// tooManyComputed is the refusal of a line whose computed words are more
// than the strict readings judge.
func tooManyComputed() Finding {
	f := deny("a line of more computed words than the guard reads", "the guard cannot judge every program they may make")
	f.Fix = commandWordFix
	return f
}

// strictAfter is the findings of what follows words[i], a word the shell
// may make anything, and of what follows each later `--` and each later
// word the shell rewrites, each judged as a program (T292, T295).
func strictAfter(ctx *Ctx, st *State, words []string, i int, own bool, judge func([]string) []Finding) []Finding {
	ctx.strict = append(ctx.strict, strictReading{words, st, own})
	defer func() { ctx.strict = ctx.strict[:len(ctx.strict)-1] }()
	var out []Finding
	for j := i; j < len(words); j++ {
		if (j == i || words[j] == "--" || unreadWord(words[j])) && j+1 < len(words) {
			if !ctx.spendStrict() {
				return append(out, tooManyComputed())
			}
			out = append(out, judge(words[j+1:])...)
		}
	}
	return out
}

// strictRest are the findings of what words[i], a word jhon cannot have
// read as written (unreadWord) or does not take, may make of the rest:
// the program may start at it, after it, after any later `--`, or after
// any later word the shell rewrites, which it may make `--` too (T295).
func strictRest(ctx *Ctx, st *State, words []string, i int, judge func([]string) []Finding) []Finding {
	ctx.strict = append(ctx.strict, strictReading{words, st, false})
	defer func() { ctx.strict = ctx.strict[:len(ctx.strict)-1] }()
	return append(judge(words[i:]), strictAfter(ctx, st, words, i, false, judge)...)
}

// shellString is a word that may be a shell's -c, alone or in a cluster
// of its letters (`-c`, `-ec`, `-lc`).
var shellString = lazyregexp.New(`^-[a-zA-Z]{0,3}c[a-zA-Z]{0,3}$`)

// maxShellStrings bounds the -c words after one command word read as a
// shell's (R8).
const maxShellStrings = 8

// judgeWordsOf judges words as a program of their own in p's place (R2's
// and R5's readings): on p's route, with the variables set for it, the
// line's text it came from (a quoted glob stays the program's pattern) and
// the input it reads; the command's redirections are p's, judged once,
// and its subshell and transport are p's, which judgeProgram applies.
func judgeWordsOf(p shellparse.Program, words []string, ctx *Ctx, vars map[string]string, st *State, depth int, via []string) []Finding {
	var feed *shellparse.Feed
	switch {
	case p.InputFile != "":
		feed = &shellparse.Feed{Opaque: "the file " + p.InputFile, File: p.InputFile}
	case p.InputLost != "":
		feed = &shellparse.Feed{Opaque: p.InputLost, Lost: true}
	case len(p.Input) > 0:
		text := p.Input[0]
		feed = &shellparse.Feed{Text: &text}
	}
	found, err := shellparse.Programs(words, via, nil, shellparse.Opts{Envv: p.Envv, Feed: feed})
	if err != nil {
		return []Finding{unreadableAsk(err)}
	}
	var out []Finding
	for _, q := range found {
		if q.Raw == nil {
			q.Raw = p.Raw
		}
		if q.CmdWords == nil {
			q.CmdWords, q.SubstText = p.CmdWords, p.SubstText
		}
		r := q.Redirects
		if r == nil {
			r = []*shellparse.Redirect{}
		}
		out = append(out, judgeProgram(q, r, ctx, vars, st, depth)...)
	}
	return out
}

// commandWordFindings are the findings of p, whose command word argv[0]
// the guard cannot read (unreadCommandWord): a value with blanks split, the
// word read as the shell would where the line or the disk tells (R5,
// commandWordShapes), the texts the line writes that may be its value (the
// general rule), the words after it judged on the strict side (R2) and a
// -c string after it as a shell's (R8), each labelled with the word that
// hid it. judge reads words as a program of their own, in p's place.
func commandWordFindings(p shellparse.Program, argv []string, judge func([]string) []Finding, ctx *Ctx, vars map[string]string, st *State, depth int, via []string) []Finding {
	if ctx.noClass || len(argv) == 0 {
		return nil
	}
	word := argv[0]
	var out []Finding
	// A value with blanks a variable gave the word behind a wrapper is
	// split as bash splits it (R1 behind a wrapper: `X='<line>'; env $X`).
	if ws := textFields(word, vars); strings.ContainsAny(word, " \t\n") && len(ws) > 0 {
		out = append(out, behind(word, "value", judge(append(ws, argv[1:]...)))...)
	}
	// The word's own shapes, read as the shell would (R5).
	for _, r := range commandWordShapes(p, argv, ctx, vars, st) {
		out = append(out, behind(word, "read", judge(append(r, argv[1:]...)))...)
	}
	// The literal texts the line writes, any of which may be its value
	// (the general rule, generalFindings).
	out = append(out, generalFindings(p, argv, ctx, vars, st, depth, via)...)
	if ctx.coveredStrict(argv, st) {
		return out
	}
	out = append(out, behind(word, "", strictAfter(ctx, st, argv, 0, true, judge))...)
	for k, n := 1, 0; k < len(argv) && n < maxShellStrings; k++ {
		if !shellString.MatchString(argv[k]) {
			continue
		}
		n++
		var kept []Finding
		for _, f := range judge(append([]string{"sh"}, argv[k:]...)) {
			if f.Level == "deny" || f.Level == "ask" && f.Cls != unreadable {
				kept = append(kept, f)
			}
		}
		out = append(out, behind(word, "shell", kept)...)
	}
	return out
}

// behind is fs, found behind the command word word, each naming that word
// and its refusal the fix; how says how it was read: "" for the words
// after it (R2), "shell" for a -c string (R8), "empty" for a value the
// line sets empty and "value" for one it gives (R1), "read" for a shape
// read as the shell would (R5).
func behind(word, how string, fs []Finding) []Finding {
	for i, f := range fs {
		if f.Level != "deny" && f.Level != "ask" || strings.Contains(f.What, " (behind the command word ") || strings.Contains(f.What, " (read from `") ||
			strings.Contains(f.What, " (the value the line gave ") {
			continue
		}
		label := ""
		switch how {
		case "":
			label = " (behind the command word `" + word + "`, which the shell computes"
			if f.Level == "deny" {
				label += ", so the guard judges the words after it as the program they may be"
			}
		case "shell":
			label = " (behind the command word `" + word + "`, which the shell computes and may be a shell: its -c string is judged as one"
		case "empty":
			label = " (behind the command word `" + word + "`, which the line sets empty"
		case "value":
			label = " (the value the line gave `" + word + "`"
		default:
			label = " (read from `" + word + "`"
		}
		fs[i].What += label + ")"
		fs[i].Fix = commandWordFix
	}
	return fs
}

// arrayRef is a reference to an array's elements as the command word:
// `${a[@]}`, `${a[*]}`, or one element, `${a[N]}`.
var arrayRef = lazyregexp.New(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\[(@|\*|\d+)\]\}$`)

// lineValueWords are the readings of a command whose command word is a
// value the line gave (R1, T228), as the shell runs it, with the label of
// the word: an empty value is dropped (the next word is the program), a
// value with blanks, or with a character the line sets IFS to, is split as
// bash splits it (zsh does not: the strict side), and an array's elements
// stand in its place, `${a[N]}` read as
// bash's and as zsh's element N. words are c's words with the line's
// values put in (judgeCommand); nil when the command word is none of these.
func lineValueWords(c *shellparse.Command, words []string, vars map[string]string) (readings [][]string, word, how string) {
	k := slices.IndexFunc(c.Words, func(w string) bool { return !shellparse.Assignment.MatchString(w) })
	if k < 0 {
		return nil, "", ""
	}
	orig := c.Words[k]
	with := func(mid []string) []string {
		return append(append(slices.Clone(words[:k]), mid...), words[k+1:]...)
	}
	name, index := "", ""
	if m := commandWord.FindStringSubmatch(orig); m != nil {
		name = m[1]
	} else if m := arrayRef.FindStringSubmatch(orig); m != nil {
		name, index = m[1], m[2]
	} else {
		return nil, "", ""
	}
	v, ok := vars[name]
	if !ok {
		return nil, "", ""
	}
	if elems, isArray := arrayElements(v); isArray {
		switch index {
		case "", "@", "*":
			return [][]string{with(elems)}, orig, "value"
		}
		n := 0
		for _, r := range index {
			n = n*10 + int(r-'0')
		}
		for _, i := range []int{n, n - 1} {
			if i >= 0 && i < len(elems) {
				readings = append(readings, with([]string{elems[i]}))
			}
		}
		return readings, orig, "value"
	}
	switch {
	case index != "":
		return nil, "", ""
	case v == "":
		return [][]string{with(nil)}, orig, "empty"
	}
	// Split on blanks, and on what the line sets IFS to.
	if fs := textFields(v, vars); len(fs) != 1 || fs[0] != v {
		if len(fs) == 0 {
			return [][]string{with(nil)}, orig, "empty"
		}
		return [][]string{with(fs)}, orig, "value"
	}
	return nil, "", ""
}

// arrayElements are the elements of an array assignment's value as the
// line writes it, `(a b 'c d')`, and whether v is one.
func arrayElements(v string) ([]string, bool) {
	if len(v) < 2 || v[0] != '(' || v[len(v)-1] != ')' {
		return nil, false
	}
	inner := strings.TrimSpace(v[1 : len(v)-1])
	if inner == "" {
		return nil, true
	}
	cmds, err := shellparse.Parse(inner)
	if err != nil || len(cmds) != 1 {
		return strings.Fields(inner), true
	}
	return cmds[0].Words, true
}
