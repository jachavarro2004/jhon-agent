package guard

import (
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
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
			!strings.Contains(why, "page with `sed -n 'N,Mp'`, head or tail") {
			t.Errorf("%q: the refusal does not name the safe form: %q", c.line, why)
		}
	}
}

// Every sed script the guard passes is one GNU sed itself compiles with no
// e, r or w command and no e or w flag (T300): a script the guard reads
// differently from sed (a bracket holding the delimiter, an escape) never
// passes. GNU sed's --sandbox refuses exactly those at compile time, so sed
// is the oracle; a script sed cannot compile runs nothing.
func TestReadOnlySedAgreesWithGNUSed(t *testing.T) {
	sed, err := exec.LookPath("sed")
	if err != nil {
		t.Skip("no sed")
	}
	if out, err := exec.Command(sed, "--sandbox", "-n", "w /dev/null").CombinedOutput(); err == nil || !strings.Contains(string(out), "sandbox mode") {
		t.Skip("sed is not a GNU sed with --sandbox")
	}
	dir := t.TempDir()
	seeds := []string{"1,5p", "/a/p", "s/a/b/g", "s#a#b#", "\\%a%p", "$p", "0,/x/p", "1~2p", "/[/]/p", "s/[]a]/b/", "/a/I!d", "10q", "$Q 3", "s/a\\/b/c/2", "=",
		"s/[[:alpha:]]/x/p", "s/a/b/w f", "1e x", "r f", "s/x/y/e", "/a/,/b/p", "s|a|b|M", "1,+3d", "y/a/b/", "s/a/\\n/", "5,~4p", "s/[/]/x/w f", "\\[a[w f", "s/[/]/g;s#/gw out#x#"}
	alphabet := []string{"/", "\\", "[", "]", "^", ":", ".", "=", "#", ";", "\n", "s", "p", "w", "e", "r", "R", "W", "d", "q", "Q", "!", ",", "$", "1", "2", "~", "+",
		"I", "M", "g", "{", "}", " ", "x", "|", "%", "[:", ":]", "*", "a", "n", "\\n", "\\/", "&", "w f", "e x"}
	rnd := rand.New(rand.NewSource(300))
	scripts := append([]string{}, seeds...)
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
		scripts = append(scripts, s)
	}
	passed, compiled := 0, 0
	for _, s := range scripts {
		if ReadOnly("sed -n -e "+shellQuote(s), func(string) bool { return false }, nil) != "" {
			continue
		}
		passed++
		cmd := exec.Command(sed, "--sandbox", "-n", "-e", s)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "sandbox mode") {
			t.Errorf("the guard passes sed script %q, which writes, reads another file or runs a command: %s", s, out)
		}
		if err == nil {
			compiled++
		}
	}
	t.Logf("%d scripts, %d passed the guard, %d of them compiled", len(scripts), passed, compiled)
	if compiled < 500 {
		t.Errorf("only %d of %d scripts passed the guard and compiled (%d passed): the oracle checks too little", compiled, len(scripts), passed)
	}
	if entries, _ := os.ReadDir(dir); len(entries) > 0 {
		t.Errorf("sed wrote %d files", len(entries))
	}
}

// shellQuote is s in single quotes.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
