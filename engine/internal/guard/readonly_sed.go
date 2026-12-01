package guard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// An inspector pages through text (T300): sed whose script only prints,
// deletes, quits or substitutes without the w or e flag writes no file,
// reads no file but its input and runs nothing, so it is on the read-only
// list with that rule. Its script is read as GNU sed compiles it (a bracket
// expression may hold the delimiter, a backslash takes the next character);
// where the guard could read it otherwise (a bracket holding the delimiter
// or a backslash, a newline in a field), it is refused. awk stays refused:
// proving an awk program print-only needs its grammar (a `>` is a
// comparison or a redirection, a `/` a division or a regex). A pager runs
// commands from its keys.

// sedDelims are the delimiters of a regex or an s command the guard reads.
const sedDelims = "/#|:,@%!_=+~.;-"

// pageFix is the fix of a sed, awk or pager line the list does not hold.
const pageFix = "page with `sed -n '<from>,<to>p'`, head or tail, and filter with grep, cut or sort"

// sedLong are GNU sed's long options (sed --help, 4.10): whether each is
// read, and whether it takes a value. getopt takes any unambiguous prefix.
var sedLong = map[string]struct{ read, valued bool }{
	"--debug": {true, false}, "--expression": {true, true}, "--file": {false, true}, "--follow-symlinks": {false, false},
	"--help": {true, false}, "--in-place": {false, false}, "--line-length": {true, true}, "--null-data": {true, false},
	"--zero-terminated": {true, false}, "--posix": {true, false}, "--quiet": {true, false}, "--silent": {true, false},
	"--regexp-extended": {true, false}, "--sandbox": {true, false}, "--separate": {true, false}, "--unbuffered": {true, false},
	"--version": {true, false},
}

// sedLongOf is the long option a word names, by its full name or its one prefix.
func sedLongOf(n string) (string, bool) {
	if _, ok := sedLong[n]; ok {
		return n, true
	}
	hit, count := "", 0
	for name := range sedLong {
		if len(n) > 2 && strings.HasPrefix(name, n) {
			hit, count = name, count+1
		}
	}
	return hit, count == 1
}

// sedReadOnly is sed's rule: the options that only read (no -i, -f or an
// option it does not know), all of them before the first operand, and
// each script read-only. GNU getopt moves a later option first, but with
// POSIXLY_CORRECT set, or a BSD sed, options stop at the first operand,
// which then is the script (`sed 'w x' -e p` writes x): an option after an
// operand is refused, with the line written options first (T300 L166).
func sedReadOnly(args []string, _ func(string) bool) string {
	refuse := func(what, why string) string { return refusal("sed "+what, why, pageFix) }
	var scripts, ops, opts []string
	given, late, dashes := false, "", false
	number := func(v string) bool { return v != "" && strings.Trim(v, "0123456789") == "" }
	for k := 0; k < len(args); k++ {
		a := args[k]
		if (a == "--" || len(a) > 1 && a[0] == '-') && len(ops) > 0 && late == "" {
			late = a
		}
		if a == "--" {
			dashes = true
			ops = append(ops, args[k+1:]...)
			break
		}
		if strings.HasPrefix(a, "--") {
			n, v, eq := strings.Cut(a, "=")
			full, ok := sedLongOf(n)
			opts = append(opts, a)
			switch {
			case !ok:
				return refuse(a, "an option the guard does not read")
			case !sedLong[full].read:
				return refuse(a, "it writes the files it reads in place or reads its script from a file")
			case sedLong[full].valued && !eq:
				k++
				v = at(args, k)
				opts = append(opts, v)
			case !sedLong[full].valued && eq:
				return refuse(a, "an option the guard does not read")
			}
			if full == "--expression" {
				scripts, given = append(scripts, v), true
			}
			if full == "--line-length" && !number(v) {
				return refuse(a, "the line length is a number")
			}
			continue
		}
		if len(a) < 2 || a[0] != '-' {
			ops = append(ops, a)
			continue
		}
		opts = append(opts, a)
		for i := 1; i < len(a); i++ {
			switch c := a[i]; {
			case strings.IndexByte("nErsuz", c) >= 0:
			case c == 'e' || c == 'l':
				v := a[i+1:]
				if v == "" {
					k++
					v = at(args, k)
					opts = append(opts, v)
				}
				if c == 'e' {
					scripts, given = append(scripts, v), true
				} else if !number(v) {
					return refuse(a, "-l takes the line length, a number")
				}
				i = len(a)
			case c == 'i':
				return refuse(a, "-i writes the files it reads in place")
			case c == 'f':
				return refuse(a, "-f reads its script from a file the guard does not read")
			default:
				return refuse(a, "an option the guard does not read")
			}
		}
	}
	if !given {
		if len(ops) == 0 {
			return refuse("", "no script the guard can read")
		}
		scripts = ops[:1]
	}
	for _, s := range scripts {
		if why := sedScriptProblem(s); why != "" {
			return refuse("`"+s+"`", why)
		}
	}
	if late != "" {
		quote := func(w string) string {
			if plainWord.MatchString(w) {
				return w
			}
			return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
		words := []string{"sed"}
		for _, w := range opts {
			words = append(words, quote(w))
		}
		if dashes {
			words = append(words, "--")
		}
		for _, w := range ops {
			words = append(words, quote(w))
		}
		return refusal("sed "+late, "an option after the first operand: with POSIXLY_CORRECT set, or a BSD sed, options end there and the first operand is the script",
			"write the options first: `"+strings.Join(words, " ")+"`; or "+pageFix)
	}
	return ""
}

// plainWord is a word the shell reads as itself, unquoted.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// sedWords is the refusal of a sed word the shell builds or expands: a
// variable, a substitution, $'…', a glob or a brace would hand sed a
// script or an option the guard never read.
func sedWords(args []*syntax.Word, text func(syntax.Node) string) string {
	for _, w := range args {
		for _, p := range w.Parts {
			ok := false
			switch x := p.(type) {
			case *syntax.Lit:
				ok = !strings.ContainsAny(x.Value, "*?[{")
			case *syntax.SglQuoted:
				ok = !x.Dollar
			case *syntax.DblQuoted:
				ok = !x.Dollar
				for _, q := range x.Parts {
					if _, lit := q.(*syntax.Lit); !lit {
						ok = false
					}
				}
			}
			if !ok {
				return refusal("sed `"+text(w)+"`", "the shell builds or expands it before sed reads it, so the guard cannot read sed's script or options",
					"write sed's script in single quotes and name its files without a glob or a variable; or "+pageFix)
			}
		}
	}
	return ""
}

// sedScriptProblem is why a sed script is not read-only, "" when every
// command is `[address[,address]][!]` p, d, =, q, Q or s without the w or
// e flag, separated by `;` or newlines.
func sedScriptProblem(s string) string {
	// sed reads a byte past ASCII by the locale's encoding, and joins a
	// piece that ends in a backslash with the next -e (L154).
	for k := 0; k < len(s); k++ {
		if s[k] >= 0x80 {
			return "a byte outside ASCII, which sed reads by the locale's encoding"
		}
	}
	if strings.HasSuffix(s, "\\") {
		return "a backslash at its end, which joins it with the next script"
	}
	i := 0
	ws := func() {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	digits := func() bool {
		j := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > j
	}
	// field reads up to the unescaped delimiter d; a regex's bracket
	// expression must close before it and hold neither d nor a backslash.
	field := func(d byte, regex bool) string {
		for i < len(s) {
			switch c := s[i]; {
			case c == '\n':
				return "a newline inside a regex or a replacement"
			case c == '\\':
				if i+1 >= len(s) || s[i+1] == '\n' {
					return "a backslash at the end of a field"
				}
				// GNU sed reads \c with the character after it, a backslash
				// included, so `\c\` then the delimiter ends the field
				// where the guard would read on (L154): a w flag hid there,
				// and sed opens a w file while it parses. \d, \o and \x take
				// as many characters as follow: none of them is read.
				if strings.IndexByte("cdox", s[i+1]) >= 0 {
					return "a \\" + string(s[i+1]) + " escape, whose length sed decides by what follows it"
				}
				i += 2
			case c == d:
				i++
				return ""
			case c == '[' && regex:
				j := i + 1
				if j < len(s) && s[j] == '^' {
					j++
				}
				if j < len(s) && s[j] == ']' {
					j++
				}
				for j < len(s) && s[j] != ']' {
					if s[j] == d || s[j] == '\\' || s[j] == '\n' {
						return "a bracket expression holding the delimiter, a backslash or a newline"
					}
					if s[j] == '[' && j+1 < len(s) && strings.IndexByte(":.=", s[j+1]) >= 0 {
						end := strings.Index(s[j+2:], string(s[j+1])+"]")
						if end < 0 || strings.ContainsAny(s[j+2:j+2+end], string(d)+"\\\n") {
							return "a bracket expression the guard cannot read"
						}
						j += end + 4
						continue
					}
					j++
				}
				if j >= len(s) {
					return "a bracket expression that does not close"
				}
				i = j + 1
			default:
				i++
			}
		}
		return "a regex or a replacement that does not end"
	}
	// delim allows a closed set of punctuation: no letter that may begin
	// an escape (\c, \n, \x), no bracket, backslash or newline.
	delim := func(d byte) string {
		if strings.IndexByte(sedDelims, d) < 0 {
			return "a delimiter the guard does not read (it reads " + sedDelims + ")"
		}
		return ""
	}
	// address reads one address: a line, $, first~step, or a regex with its I and M flags.
	address := func(second bool) string {
		switch {
		case i < len(s) && s[i] == '$':
			i++
		case i < len(s) && (s[i] == '+' || s[i] == '~') && second:
			i++
			if !digits() {
				return "an address the guard does not read"
			}
		case digits():
			if !second && i < len(s) && s[i] == '~' {
				i++
				if !digits() {
					return "an address the guard does not read"
				}
			}
		case i < len(s) && (s[i] == '/' || s[i] == '\\'):
			d := byte('/')
			if s[i] == '\\' {
				if i+1 >= len(s) {
					return "an address the guard does not read"
				}
				i++
				d = s[i]
				if why := delim(d); why != "" {
					return why
				}
			}
			i++
			if why := field(d, true); why != "" {
				return why
			}
			for i < len(s) && (s[i] == 'I' || s[i] == 'M') {
				i++
			}
		case second:
			return "an address the guard does not read"
		}
		return ""
	}
	for {
		for i < len(s) && strings.IndexByte(" \t\n;", s[i]) >= 0 {
			i++
		}
		if i >= len(s) {
			return ""
		}
		start := i
		if why := address(false); why != "" {
			return why
		}
		first := i > start
		ws()
		if i < len(s) && s[i] == ',' && first {
			i++
			ws()
			if why := address(true); why != "" {
				return why
			}
			ws()
		}
		for i < len(s) && s[i] == '!' {
			i++
			ws()
		}
		if i >= len(s) {
			return "an address with no command"
		}
		switch c := s[i]; c {
		case 'p', 'd', '=':
			i++
		case 'q', 'Q':
			i++
			ws()
			digits()
		case 's':
			if i+1 >= len(s) {
				return "an s command that does not end"
			}
			d := s[i+1]
			if why := delim(d); why != "" {
				return why
			}
			i += 2
			if why := field(d, true); why != "" {
				return why
			}
			if why := field(d, false); why != "" {
				return why
			}
			for i < len(s) && strings.IndexByte("gpiImM0123456789", s[i]) >= 0 {
				i++
			}
			if i < len(s) && s[i] == 'w' {
				return "the w flag of s writes a file"
			}
			if i < len(s) && s[i] == 'e' {
				return "the e flag of s runs the pattern space as a command"
			}
		case 'w', 'W':
			return "the " + string(c) + " command writes a file"
		case 'r', 'R':
			return "the " + string(c) + " command reads another file"
		case 'e':
			return "the e command runs a command"
		default:
			return "the " + string(c) + " command is not one the guard reads (it reads p, d, =, q, Q and s)"
		}
		ws()
		if i < len(s) && s[i] != ';' && s[i] != '\n' {
			return "the text after a command is not one the guard reads"
		}
	}
}

// Why awk and the pagers stay refused.
const (
	awkWhy   = "its program can write a file (print > f), run a command (print | cmd, system(), cmd | getline) or read another file, and the guard does not prove a program never does"
	pagerWhy = "a pager runs commands and writes files from its keys"
)

// refused is a rule that refuses a program whatever its words: the list
// names it only to say why and give the safe form.
func refused(name, why string) func([]string, func(string) bool) string {
	return func([]string, func(string) bool) string { return refusal(name, why, pageFix) }
}
