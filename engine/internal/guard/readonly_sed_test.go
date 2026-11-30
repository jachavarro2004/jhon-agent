package guard

import (
	"context"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sed that only prints, deletes, quits or substitutes without the w or e
// flag is read-only (T300): an inspector pages with it. Every other script,
// option or word the shell builds is refused with the safe form.
func TestReadOnlySed(t *testing.T) {
	inEnv := func(string) bool { return false }
	for _, c := range []struct {
		line string
		pass bool
	}{
		{"git show HEAD:a.py | sed -n 100,400p", true},
		{"git show HEAD:a.py | sed -n '100,400p'", true},
		{"git show HEAD:a.py | cat -n | sed -n 60,140p", true},
		{"git show HEAD:a.py | cat -n | sed -n '20,40p;300,320p'", true},
		{"sed -n 5p a.py", true},
		{"sed -n '/^func /p' a.go", true},
		{"sed -n -e 1,5p -e '/x/p' a.go", true},
		{"sed -n '$p' a.go", true},
		{"sed -n '0,/re/p' a.go", true},
		{"sed -n '10,+5p;20,~4p' a.go", true},
		{"sed -n '1~2p' a.go", true},
		{"sed -n '\\#a/b#p' a.go", true},
		{"sed -n '/a/I p;/b/Mp' a.go", true},
		{"sed -nE '/a|b/p' a.go", true},
		{"sed -nr '/(a)/!p' a.go", true},
		{"sed --quiet -e 1p a.go", true},
		{"sed --qui --exp=1p a.go", true},
		{"sed --expression 1p --separate -z -u --posix --debug --sandbox -l 80 a.go", true},
		{"sed -ne 1p -e2p a.go", true},
		{"sed 10q a.go", true},
		{"sed '$Q 3' a.go", true},
		{"sed '1,5d' a.go", true},
		{"sed -n '=' a.go", true},
		{"sed 's/a/b/' a.go", true},
		{"sed 's#^[^:]*:##' a.go", true},
		{"sed -E 's/(a|b)/\\1/g' a.go", true},
		{"sed 's/a/b/2;s/c/d/gI;s/e/f/pM' a.go", true},
		{"sed 's/[[:space:]]*$//' a.go", true},
		{"sed 's/[]x]/y/' a.go", true},
		{"sed 's/a\\/b/c/' a.go", true},
		{"sed -n 1p -- -i", true},
		{"sed -- 1p a.go", true},
		{"sed -n \"1,5p\" a.go", true},
		{"git show HEAD:a.py | sed -n 1,5p | head", true},
		// Writing, reading another file, running, or not read.
		{"sed -i s/a/b/ a.go", false},
		{"sed -i.bak 1p a.go", false},
		{"sed -ni 1p a.go", false},
		{"sed -n 1p a.go -i", false},
		{"sed --in-place 1p a.go", false},
		{"sed --in 1p a.go", false},
		{"sed --i=.b 1p a.go", false},
		{"sed --follow-symlinks 1p a.go", false},
		{"sed --s 1p a.go", false},
		{"sed -c 1p a.go", false},
		{"sed -f s.sed a.go", false},
		{"sed --file=s.sed a.go", false},
		{"sed --fi=s.sed a.go", false},
		{"sed -n 'w out' a.go", false},
		{"sed -n '1,5w out' a.go", false},
		{"sed -n 'W out' a.go", false},
		{"sed 's/a/b/w out' a.go", false},
		{"sed 's/a/b/gw out' a.go", false},
		{"sed 's/a/b/e' a.go", false},
		{"sed 's/a/b/ge' a.go", false},
		{"sed 's/[/]/x/w out' a.go", false},
		{"sed 's/[/]/x/g' a.go", false},
		// Read without brackets this is two substitutions; GNU sed reads `[/]`
		// as one bracket, so its flags are `gw out#x#`: a write.
		{"sed -n 's/[/]/g;s#/gw out#x#' a.go", false},
		{"sed 's/[\\]/x/' a.go", false},
		{"sed 's/[a/x/' a.go", false},
		{"sed 's[a[b[' a.go", false},
		{"sed e a.go", false},
		{"sed '1e date' a.go", false},
		{"sed 'r /etc/hostname' a.go", false},
		{"sed 'R x' a.go", false},
		{"sed -n '1{p}' a.go", false},
		{"sed -n '1p # x' a.go", false},
		{"sed 'y/a/b/' a.go", false},
		{"sed 'a x' a.go", false},
		{"sed -n 'p\nw out' a.go", false},
		{"sed -n 's/a/b\\\nc/' a.go", false},
		{"sed -n \"$x\" a.go", false},
		{"sed -n $x a.go", false},
		{"sed -n \"$(echo 1p)\" a.go", false},
		{"sed -n $'1p' a.go", false},
		{"sed -n 1p *", false},
		{"sed -n 1p a.*", false},
		{"sed -n '1p' {a,b}.go", false},
		{"sed -n /a*/p a.go", false},
		{"sed -n 1p a.go > out", false},
		{"ls | xargs sed -n 1p", false},
		{"find . -exec sed -n 1p {} +", false},
		{"awk '{print}' a.go", false},
		{"gawk 'NR<5' a.go", false},
		{"less a.go", false},
		{"more a.go", false},
		// GNU sed reads `\c` with the character after it, a backslash
		// included: `\c\` then the delimiter ends the regex, and the tail
		// is a w flag sed opens (truncates) while it parses, before it
		// fails to compile (L154; allowed on d5e8747).
		{`sed -n 'sd\c\dadw victim.md'`, false},
		{`git show HEAD:a.py | sed -n 'sd\c\dadw victim.md'`, false},
		{`sed -n 'sX\c\XaXw outX'`, false},
		{`sed -n 's/\c\/x/w f/'`, false},
		{`sed -n 's#\c\#a#w f#'`, false},
		{`sed -n 's/a\c/b/'`, false},
		{`sed -n '/\c\/p'`, false},
		{`sed -n 's/\x2f/b/;s/\o57/b/;s/\d47/b/'`, false},
		{`sed -n 's/\x/b/'`, false},
		// What else sed may read otherwise: a letter delimiter, a byte
		// past ASCII, a piece that ends in a backslash.
		{`sed -n 'sXaXbX'`, false},
		{`sed -n 'snanbn'`, false},
		{`sed -n '\cacp'`, false},
		{"sed -n '/funci\u00f3n/p' a.go", false},
		{`sed -n -e 's/a/b\' -e '/w f'`, false},
		{`sed -n -e '1p\' -e 'w f'`, false},
		// git's reading of an exact option that begins a writing one.
		{"git diff --text HEAD", true},
		{"git show --text HEAD:a.py", true},
		{"git grep --text x HEAD", true},
		{"git diff --textc HEAD", false},
		{"git diff --textconv HEAD", false},
	} {
		why := ReadOnly(c.line, inEnv, nil)
		if (why == "") != c.pass {
			t.Errorf("%q: read %q, want pass %v", c.line, why, c.pass)
		}
		if why != "" && !strings.Contains(why, ". Instead: ") {
			t.Errorf("%q: the refusal names no fix: %q", c.line, why)
		}
		if why != "" && (strings.Contains(c.line, "sed") && !strings.Contains(c.line, "xargs") && !strings.Contains(c.line, "find") && !strings.Contains(c.line, ">") ||
			strings.Contains(c.line, "awk") || strings.Contains(c.line, "less") || strings.Contains(c.line, "more")) &&
			!strings.Contains(why, "page with `sed -n '<from>,<to>p'`, head or tail") {
			t.Errorf("%q: the refusal does not name the safe form: %q", c.line, why)
		}
	}
}

// Every sed line the guard passes writes nothing and runs nothing when the
// real GNU sed runs it (T300, L154). The oracle is the effect, not sed's
// messages: each passing line runs with the real sed, its input lines
// commands a run of the pattern space would carry out, in a fresh folder
// holding a victim file for every name a w or W tail of it could take, and
// any file created, truncated, or changed in size, mode or mtime fails it,
// whether or not sed compiles the script (sed opens a w file while it
// parses, before a later error: `sd\c\dadw victim.md` truncated victim.md
// and then failed to compile). GNU sed's --sandbox message (e, r, w) is a
// second signal. The generator is fixed (seed 300) and reaches every
// escape whose length sed decides by what follows (\c, \x, \o, \d, \n)
// before a backslash, the delimiter and a newline, every delimiter, and a
// piece that ends in a backslash joined with the next -e.
func TestReadOnlySedAgreesWithGNUSed(t *testing.T) {
	sed, err := exec.LookPath("sed")
	if err != nil {
		t.Skip("no sed")
	}
	if out, err := exec.Command(sed, "--sandbox", "-n", "w /dev/null").CombinedOutput(); err == nil || !strings.Contains(string(out), "sandbox mode") {
		t.Skip("sed is not a GNU sed with --sandbox")
	}
	base := t.TempDir()
	noPath := filepath.Join(base, "empty-path")
	input := filepath.Join(base, "input")
	if err := os.Mkdir(noPath, 0o755); err != nil {
		t.Fatal(err)
	}
	// A pattern space run as a command (`e`, the s command's e flag) makes
	// a marker with a shell builtin: the PATH holds no program.
	if err := os.WriteFile(input, []byte("alpha\n: > e-marker\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := sedOracleCases()
	passed, compiled, ran := 0, 0, 0
	for _, pieces := range cases {
		line := "sed -n"
		args := []string{"-n"}
		for _, p := range pieces {
			line += " -e " + shellQuote(p)
			args = append(args, "-e", p)
		}
		if ReadOnly(line, func(string) bool { return false }, nil) != "" {
			continue
		}
		passed++
		dir, err := os.MkdirTemp(base, "run")
		if err != nil {
			t.Fatal(err)
		}
		before := victims(t, dir, strings.Join(pieces, "\n"))
		run := func(extra ...string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, sed, append(extra, args...)...)
			cmd.Dir, cmd.Env = dir, []string{"PATH=" + noPath, "LC_ALL=C.UTF-8"}
			in, err := os.Open(input)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			cmd.Stdin = in
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
		if out, _ := run("--sandbox"); strings.Contains(out, "sandbox mode") {
			t.Errorf("the guard passes %s, in which GNU sed finds an e, r or w: %s", line, out)
		}
		ran++
		if _, err := run(); err == nil {
			compiled++
		}
		if changed := sedEffects(t, dir, before); changed != "" {
			t.Errorf("the guard passes %s, and the real sed %s", line, changed)
		}
	}
	t.Logf("%d sed lines generated, %d pass the guard, %d of them run by the real sed, %d compile and run", len(cases), passed, ran, compiled)
	if compiled < 500 {
		t.Errorf("only %d of %d lines passed the guard and compiled (%d passed): the oracle checks too little", compiled, len(cases), passed)
	}
}

// sedOracleCases are the oracle's lines, each one or two -e pieces.
func sedOracleCases() [][]string {
	var cases [][]string
	add := func(p ...string) { cases = append(cases, p) }
	// The escapes whose length GNU sed decides by what follows, before a
	// backslash, the delimiter, a newline or a letter, in a regex, a
	// replacement and an address, with every delimiter.
	var delims []string
	for c := byte('!'); c <= '~'; c++ {
		if c != '\\' {
			delims = append(delims, string(c))
		}
	}
	delims = append(delims, " ", "\n")
	for _, d := range delims {
		for _, esc := range []string{`\c`, `\x`, `\o`, `\d`, `\n`, `\`} {
			for _, next := range []string{`\`, d, "\n", "a", "5"} {
				e := esc + next
				add("s" + d + e + d + "a" + d + "w victim" + d)
				add("s" + d + "a" + e + d + "b" + d + "w victim" + d)
				add("s" + d + "a" + d + e + d + "w victim" + d)
				add(`\` + d + e + d + "w victim" + d)
				add("/" + e + "/w victim/")
				add("s" + d + e + d + "a" + d + "g")
			}
		}
		add("s"+d+"a"+d+"b"+d, "p")
		add(`\`+d+"a"+d+"p", "1,5p")
	}
	// A piece that ends in a backslash, joined with the next -e.
	for _, p := range []string{`s/a/b\`, `s/a/\`, `1p\`, `/a\`, `s/a\`, `\`, `s#a#b\`} {
		for _, q := range []string{"/w victim", "w victim", "/gw victim/", "#w victim"} {
			add(p, q)
		}
	}
	seeds := []string{"1,5p", "/a/p", "s/a/b/g", "s#a#b#", "\\%a%p", "$p", "0,/x/p", "1~2p", "/[/]/p", "s/[]a]/b/", "/a/I!d", "10q", "$Q 3", "s/a\\/b/c/2", "=",
		"s/[[:alpha:]]/x/p", "s/a/b/w f", "1e x", "r f", "s/x/y/e", "/a/,/b/p", "s|a|b|M", "1,+3d", "y/a/b/", "s/a/\\n/", "5,~4p", "s/[/]/x/w f", "\\[a[w f",
		"s/[/]/g;s#/gw out#x#", "sd\\c\\dadw victim.md", "sXaX\\cMXwX"}
	alphabet := []string{"/", "\\", "[", "]", "^", ":", ".", "=", "#", ";", "\n", "s", "p", "w", "e", "r", "R", "W", "d", "q", "Q", "!", ",", "$", "1", "2", "~", "+",
		"I", "M", "g", "{", "}", " ", "x", "|", "%", "[:", ":]", "*", "a", "n", "\\n", "\\/", "&", "w f", "e x", "\\c", "\\c\\", "\\x", "\\o", "\\d", "w victim"}
	rnd := rand.New(rand.NewSource(300))
	for _, s := range seeds {
		add(s)
	}
	for i := 0; i < 20000; i++ {
		s := seeds[rnd.Intn(len(seeds))]
		for k := rnd.Intn(4) + 1; k > 0; k-- {
			at := rnd.Intn(len(s) + 1)
			cut := 0
			if at < len(s) && rnd.Intn(2) == 0 {
				cut = 1
			}
			s = s[:at] + alphabet[rnd.Intn(len(alphabet))] + s[at+cut:]
		}
		add(s)
	}
	return cases
}

// victim is a file's size, mode and change time.
type victim struct {
	size  int64
	mode  os.FileMode
	mtime time.Time
}

// victims writes in dir a file for every name a w or W in script could
// write (the rest of its line, spaces before it trimmed), dated in the
// past, and returns every file there.
func victims(t *testing.T, dir, script string) map[string]victim {
	t.Helper()
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < len(script); i++ {
		if script[i] != 'w' && script[i] != 'W' {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(script[i+1:], " \t"), "\n")
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			continue
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("victim\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	return listing(t, dir)
}

func listing(t *testing.T, dir string) map[string]victim {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]victim{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = victim{info.Size(), info.Mode(), info.ModTime()}
	}
	return out
}

// sedEffects is what the run changed in dir, "" when nothing.
func sedEffects(t *testing.T, dir string, before map[string]victim) string {
	t.Helper()
	after := listing(t, dir)
	var changed []string
	for name, a := range after {
		b, ok := before[name]
		switch {
		case !ok:
			changed = append(changed, "created "+strconv.Quote(name))
		case a != b:
			changed = append(changed, "changed "+strconv.Quote(name))
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			changed = append(changed, "removed "+strconv.Quote(name))
		}
	}
	slices.Sort(changed)
	return strings.Join(changed, ", ")
}

// shellQuote is s in single quotes.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// A git word whose first character the shell decides is refused; its fix
// is the form that works (S11, L154): a revision or a `<revision>:<path>`
// written as the commit's hash, never after `--`, where git reads a path.
func TestInjectionFixNamesTheHashForARevision(t *testing.T) {
	inEnv := func(string) bool { return false }
	for _, c := range []struct{ line, want, never string }{
		{`c=abc; git show "$c:src/a.py"`, "`git show <hash>:<path>`", "after `--`"},
		{`git show "${c}:src/a.py" | sed -n '1,5p'`, "`git show <hash>:<path>`", "after `--`"},
		{`git diff "$b" "$c"`, "`git diff <hash> <hash>`", ""},
		{`git diff HEAD $p`, "a path after `--`", ""},
		{`rg x $p`, "write it after `--`", ""},
	} {
		why := ReadOnly(c.line, inEnv, nil)
		if !strings.Contains(why, c.want) || c.never != "" && strings.Contains(why, c.never) {
			t.Errorf("%q: read %q, want it to name %q and never %q", c.line, why, c.want, c.never)
		}
	}
}
