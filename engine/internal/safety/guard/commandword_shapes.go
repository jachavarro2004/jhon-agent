package guard

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// The command word's own shapes (T228 R5): a word the guard cannot read as
// written that it can read as the shell would, where what the shell makes
// of it is on the line or on disk. Each reading is judged with the words
// after it, labelled with the word it was read from, besides the strict
// reading of those words (R2): a variable the line does not set may be
// set in the environment, so the reading is one of what the word may be.
//
//   - a substitution whose output the reader knows (`$(echo rm)`, `` `echo
//     rm` ``: shellparse.Program.SubstText, as eval's reading uses it);
//   - a parameter's operator, with the name unset on the line (one the line
//     sets judgeCommand reads as the shell does, lineDefaults): a default
//     or an assignment gives its word; an alternative (`${X+w}`,
//     `${X:+w}`) gives nothing and its word, as the environment may set the
//     name or not (T228 B3); `${X?}` gives no reading (the shell stops, or
//     the environment's value);
//   - a variable the line does not set, glued to a name (`${E}rm`), read
//     empty; a positional parameter, as the string's arguments give it;
//   - zsh's `=name` read as name, a glob qualifier at the word's end
//     (`rm(N)`) dropped, and an extended glob's alternatives (`@(rm)`)
//     read as a brace list's (T228 B4);
//   - a brace list's alternatives, an empty one dropped (bash's reading:
//     `r{m,}` is `rm r`), and a bounded sequence (`{r..r}m`: letters, or
//     integers at most maxSequence apart; T228 B6);
//   - a glob's matches on disk (globWords: bounded, T228 B1), and a name the
//     line writes elsewhere that the glob matches (`touch rm && r[m]`,
//     without the disk).

// substMark is a word's marker of a `$(…)` or backquoted substitution.
var substMark = lazyregexp.New("\\$\\(…\\)|`…`")

// varOp is a parameter expansion with a default, an assignment, an
// alternative or a stop: `${X:-w}`, `${X-w}`, `${X:=w}`, `${X=w}`,
// `${X:+w}`, `${X+w}`, `${X:?w}` and `${X?w}`.
var varOp = lazyregexp.New(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:?[-=+?])([^}]*)\}`)

// plainRef is a variable or a positional parameter as written: `$X`,
// `${X}`, `$1`, `${1}`, `$@`, `$*`.
var plainRef = lazyregexp.New(`\$\{?([A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*])\}?`)

// The bounds of the shapes' readings: the matches of a glob read as the
// program each (maxGlobReadings), the readings of a word's operators
// (maxVariants), a sequence's length (maxSequence), the entries one listing
// reads (maxDirEntries) and the time one line spends listing folders
// (maxDiskTime), past which a glob gets the strict side only.
const (
	maxGlobReadings = 16
	maxVariants     = 16
	maxSequence     = 64
	maxDirEntries   = 4096
	maxDiskTime     = 100 * time.Millisecond
)

// lineDefaults is w with each `${X:-w}` and its kin whose X the line sets
// read as the shell reads it (judgeCommand, at the command word): the
// value, the default or the alternative; a stop gives the value.
func lineDefaults(w string, vars map[string]string) string {
	return varOp.ReplaceAllStringFunc(w, func(m string) string {
		g := varOp.FindStringSubmatch(m)
		v, ok := vars[g[1]]
		if !ok {
			return m
		}
		switch g[2] {
		case ":-", ":=":
			if v == "" {
				return g[3]
			}
			return v
		case "-", "=", "?", ":?":
			return v
		case ":+":
			if v == "" {
				return ""
			}
			return g[3]
		}
		return g[3] // "+": set, empty or not
	})
}

// wordVariants are the strings w may expand to as the shell does with what
// the line sets (vars) and the positional parameters (envv): each operator
// of a name the line does not set read as above (both readings of an
// alternative), at most maxVariants; a variable or a parameter the line
// does not set read empty where the word holds no `/` (a path-shaped word
// is read by its last part already). A variant that keeps a `${` is no
// reading (a stop, or an operator the reader does not read).
func wordVariants(w string, vars, envv map[string]string) []string {
	var expand func(s string) []string
	expand = func(s string) []string {
		loc := varOp.FindStringSubmatchIndex(s)
		if loc == nil {
			return []string{s}
		}
		op, word := s[loc[4]:loc[5]], s[loc[6]:loc[7]]
		var alts []string
		switch op {
		case "-", ":-", "=", ":=":
			alts = []string{word}
		case "+", ":+":
			alts = []string{"", word}
		}
		var out []string
		for _, a := range alts {
			for _, r := range expand(s[loc[1]:]) {
				if len(out) < maxVariants {
					out = append(out, s[:loc[0]]+a+r)
				}
			}
		}
		return out
	}
	var out []string
	for _, v := range expand(lineDefaults(w, vars)) {
		if !strings.Contains(v, "/") {
			v = plainRef.ReplaceAllStringFunc(v, func(m string) string {
				name := plainRef.FindStringSubmatch(m)[1]
				if name == "@" || name == "*" {
					var args []string
					for i := 1; ; i++ {
						a, ok := envv[strconv.Itoa(i)]
						if !ok {
							break
						}
						args = append(args, a)
					}
					return strings.Join(args, " ")
				}
				if name[0] >= '0' && name[0] <= '9' {
					return envv[name]
				}
				return vars[name]
			})
		}
		if !strings.Contains(v, "${") && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// knownSubst is argv[0] with each substitution in it read as its output
// where the reader knows it, and whether it knows them all: argv is the
// tail of the words of p's command (CmdWords), whose substitutions are
// matched to SubstText by their order.
func knownSubst(p shellparse.Program, argv []string) (string, bool) {
	n, m := len(p.CmdWords), len(argv)
	if m == 0 || m > n || !slices.Equal(p.CmdWords[n-m:], argv) || !substMark.MatchString(argv[0]) {
		return "", false
	}
	k := 0
	for _, w := range p.CmdWords[:n-m] {
		k += len(substMark.FindAllStringIndex(w, -1))
	}
	ok := true
	out := substMark.ReplaceAllStringFunc(argv[0], func(string) string {
		defer func() { k++ }()
		if k >= len(p.SubstText) || p.SubstText[k] == nil {
			ok = false
			return ""
		}
		return strings.TrimRight(*p.SubstText[k], "\n")
	})
	return out, ok
}

var (
	// qualifier is a zsh glob qualifier at a word's end, `rm(N)`, not an
	// extended glob's own parentheses.
	qualifier = lazyregexp.New(`^(.*[^@?*+!(])\([A-Za-z0-9:.^,+\-\[\]]+\)$`)
	// extGlob is an extended glob that names alternatives: `@(a|b)`,
	// `?(a)`, `+(a)`, `*(a)`.
	extGlob = lazyregexp.New(`[@?+*]\(([^()]*)\)`)
	// sequence is a brace sequence, `{a..e}` or `{1..9}`.
	sequence = lazyregexp.New(`\{([a-zA-Z]|-?\d+)\.\.([a-zA-Z]|-?\d+)\}`)
)

// zshForms is w read as zsh reads its shapes the bash reader keeps as
// written: `=name` is name, a glob qualifier at the end is dropped, and an
// extended glob's alternatives are a brace list's.
func zshForms(w string) string {
	if strings.HasPrefix(w, "=") && len(w) > 1 {
		w = w[1:]
	}
	if m := qualifier.FindStringSubmatch(w); m != nil {
		w = m[1]
	}
	return extGlob.ReplaceAllStringFunc(w, func(m string) string {
		return "{" + strings.ReplaceAll(extGlob.FindStringSubmatch(m)[1], "|", ",") + ",}"
	})
}

// sequences is w with each bounded brace sequence expanded, as bash does
// before the brace lists: letters, or integers at most maxSequence apart;
// any other stays as written.
func sequences(w string) []string {
	loc := sequence.FindStringSubmatchIndex(w)
	if loc == nil {
		return []string{w}
	}
	a, b := w[loc[2]:loc[3]], w[loc[4]:loc[5]]
	var items []string
	if x, err := strconv.Atoi(a); err == nil {
		y, err := strconv.Atoi(b)
		if err != nil || max(x, y)-min(x, y) > maxSequence {
			return []string{w}
		}
		step := 1
		if y < x {
			step = -1
		}
		for i := x; ; i += step {
			items = append(items, strconv.Itoa(i))
			if i == y {
				break
			}
		}
	} else if len(a) == 1 && len(b) == 1 && !strings.ContainsAny(a+b, "0123456789") {
		x, y := a[0], b[0]
		step := 1
		if y < x {
			step = -1
		}
		for i := int(x); ; i += step {
			items = append(items, string(rune(i)))
			if i == int(y) {
				break
			}
		}
	} else {
		return []string{w}
	}
	var out []string
	for _, it := range items {
		for _, r := range sequences(w[loc[1]:]) {
			if len(out) < maxSequence {
				out = append(out, w[:loc[0]]+it+r)
			}
		}
	}
	return out
}

// commandWordShapes are the word lists argv[0], a command word the guard
// cannot read as written, may be as the shell would read it (above): each
// stands in its place before argv's other words; none when the guard
// cannot tell.
func commandWordShapes(p shellparse.Program, argv []string, ctx *Ctx, vars map[string]string, st *State) (readings [][]string) {
	w := argv[0]
	if s, ok := knownSubst(p, argv); ok {
		w = s
	}
	for _, v := range wordVariants(zshForms(w), vars, p.Envv) {
		if v == argv[0] && !strings.ContainsAny(v, "{*?[") {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 || strings.ContainsAny(fields[0], "$`…") {
			continue
		}
		var heads [][]string
		var alts []string
		for _, s := range sequences(fields[0]) {
			alts = append(alts, braces(s)...)
		}
		if alts = slices.DeleteFunc(alts, func(a string) bool { return a == "" }); len(alts) > 0 && (len(alts) > 1 || alts[0] != fields[0]) {
			// bash: every alternative is a word; the first is the program.
			heads = append(heads, alts)
			for _, a := range alts[:min(len(alts), maxGlobReadings)] {
				heads = append(heads, []string{a})
			}
		} else {
			heads = append(heads, []string{fields[0]})
		}
		// A value of several words that opens with an option or `--` is a
		// wrapper's own words (`env $(echo -- rm) …`, `env $(echo -u X rm)`):
		// the word after each option, or after an option's value, may be the
		// program.
		if strings.HasPrefix(fields[0], "-") {
			for k := 1; k < len(fields) && k < maxGlobReadings; k++ {
				if strings.HasPrefix(fields[k-1], "-") || k >= 2 && strings.HasPrefix(fields[k-2], "-") {
					readings = append(readings, slices.Clone(fields[k:]))
				}
			}
		}
		for _, h := range heads {
			g := h[0]
			if !isGlob(g) {
				readings = append(readings, append(slices.Clone(h), fields[1:]...))
				continue
			}
			var matches []string
			if !ctx.general {
				matches = ctx.globWords(g, st)
			}
			if len(matches) == 0 {
				continue // the shell keeps the word, or zsh refuses the line: nothing runs
			}
			readings = append(readings, append(append(slices.Clone(matches), h[1:]...), fields[1:]...))
			if len(matches) > 1 {
				for _, m := range matches {
					readings = append(readings, append(append([]string{m}, h[1:]...), fields[1:]...))
				}
			}
		}
	}
	// A reading that is the word as written adds nothing.
	return slices.DeleteFunc(readings, func(r []string) bool { return len(r) == 1 && r[0] == argv[0] })
}

// diskState is what one line's shapes read from disk: the time spent
// listing folders, each folder's names, and the words the line writes.
type diskState struct {
	spent     time.Duration
	lists     map[string][]string
	lineWords []string
}

// globWords are the words a command-word glob g, read in st's directory,
// expands to (T228 B1, B4), at most maxGlobReadings, in order: the names a
// listing of its folder matches and the names the line writes elsewhere
// that it matches (a name the line creates, `touch rm && r[m]`). The disk
// is read only where the folder part holds no glob character, by one
// listing of at most maxDirEntries entries of a folder that is a folder
// (no entry opened, nothing recursive), and only while the line has spent
// less than maxDiskTime listing; past any bound the glob gets the strict
// side only. A glob with no folder part is the line's folder's (its `cd`
// followed), and its matches are bare names, as the shell runs them.
func (ctx *Ctx) globWords(g string, st *State) []string {
	if ctx.disk == nil {
		ctx.disk = &diskState{lists: map[string][]string{}}
		line := ctx.line
		if alt, ok := shellparse.ZshAsBash(line); ok {
			if _, err := shellparse.Parse(line); err != nil {
				line = alt
			}
		}
		if cmds, err := shellparse.Parse(line); err == nil {
			for _, c := range cmds {
				ctx.disk.lineWords = append(ctx.disk.lineWords, c.Words...)
			}
		}
	}
	folder, base := filepath.Dir(g), filepath.Base(g)
	if !strings.Contains(g, "/") {
		folder = "."
	}
	if isGlob(folder) || isGlob(filepath.Base(folder)) {
		return nil
	}
	abs := pathOf(folder, st.Dir, ctx, nil)
	if abs == "" {
		return nil
	}
	word := func(name string) string {
		switch {
		case !strings.Contains(g, "/"):
			return name
		case folder == "/":
			return "/" + name
		}
		return folder + "/" + name
	}
	var out []string
	add := func(name string) {
		if ok, err := filepath.Match(base, name); err == nil && ok && (!strings.HasPrefix(name, ".") || strings.HasPrefix(base, ".")) &&
			len(out) < maxGlobReadings && !slices.Contains(out, word(name)) {
			out = append(out, word(name))
		}
	}
	for _, name := range ctx.disk.list(abs) {
		add(name)
	}
	// A name the line writes in that folder, which may be there when the
	// word runs.
	for _, w := range ctx.disk.lineWords {
		if isGlob(w) || strings.ContainsAny(w, "$`…") || w == "" {
			continue
		}
		if a := pathOf(w, st.Dir, ctx, nil); a != "" && filepath.Dir(a) == abs {
			add(filepath.Base(a))
		}
	}
	return out
}

// list is the names in folder abs, sorted, read once per line: at most
// maxDirEntries of them, none when abs is no folder or the line's time for
// the disk is spent.
func (d *diskState) list(abs string) []string {
	if names, ok := d.lists[abs]; ok {
		return names
	}
	d.lists[abs] = nil
	if d.spent >= maxDiskTime {
		return nil
	}
	start := time.Now()
	defer func() { d.spent += time.Since(start) }()
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return nil
	}
	// Opened as a folder and without waiting: one swapped for a FIFO
	// since the Stat is not opened (T301).
	f, err := os.OpenFile(abs, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(maxDirEntries)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	d.lists[abs] = names
	return names
}
