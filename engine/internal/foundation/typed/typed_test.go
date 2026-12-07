//go:build !windows

package typed_test

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// tableNames are every byte 0x01-0x7f alone, and each with a quote, a
// backslash, a double quote, `$`, a backtick, a newline, `;`, `#`, `~`,
// `{`, `*`, `%` or `=` before and after it, after a leading dash and before
// a trailing backslash; then a few UTF-8 names and the hostile values
// (TestT305TheFindLineIsLiteralForEveryName of release/0.4.x, with `%` and
// `=` added for Word's plain rule).
func tableNames() []string {
	specials := []string{"'", `\`, `"`, "$", "`", "\n", ";", "#", "~", "{", "*", "%", "="}
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for b := 0x01; b <= 0x7f; b++ {
		c := string(rune(b))
		add(c)
		for _, s := range specials {
			add(c + s)
			add(s + c)
		}
		add("-" + c)
		add(c + `\`)
	}
	for _, n := range append([]string{"ñandú", "日本語", "e\u0301", "diseño/año", "\u00a0nb", "\u202ertl", "\xff\xfe", "\uf600", "emoji 🙂", "é'\\\"", " nbsp", "ä\\", "a/b c", "/abs/pa th/x"}, shells.Hostile...) {
		add(n)
	}
	return out
}

// Every name of tableNames, as Quote and as Word print it, typed in fish,
// bash, zsh and sh (each one installed), reaches the program as its one
// argument, byte for byte, and runs nothing else. The names go a hundred
// to a line; a line that goes wrong is typed again a name at a time to
// name the one that broke it.
func TestTheTypedWordIsLiteralInEveryShell(t *testing.T) {
	names := tableNames()
	for _, f := range []struct {
		name  string
		quote func(string) string
	}{{"Quote", typed.Quote}, {"Word", typed.Word}} {
		const batch = 100
		for start := 0; start < len(names); start += batch {
			end := min(start+batch, len(names))
			words := make([]string, end-start)
			for i, n := range names[start:end] {
				words[i] = f.quote(n)
			}
			line := "p " + strings.Join(words, " ")
			want := append([]string{"p"}, names[start:end]...)
			for _, r := range shells.Type(t, line, shells.Options{Stubs: []string{"p"}}) {
				if r.Err == nil && len(r.Left) == 0 && len(r.Calls) == 1 && strings.Join(r.Calls[0], "\x00") == strings.Join(want, "\x00") {
					continue
				}
				t.Errorf("%s, %s: names %d-%d: %v, made %v, stderr %q", f.name, r.Shell, start, end-1, r.Err, r.Left, r.Stderr)
				for _, n := range names[start:end] {
					one := shells.Type(t, "p "+f.quote(n), shells.Options{Stubs: []string{"p"}})
					for _, o := range one {
						if o.Shell == r.Shell && (o.Err != nil || len(o.Left) > 0 || len(o.Calls) != 1 || len(o.Calls[0]) != 2 || o.Calls[0][1] != n) {
							t.Errorf("%s, %s: %q typed as %q ran %q, %v", f.name, o.Shell, n, f.quote(n), o.Calls, o.Err)
						}
					}
				}
			}
		}
	}
	t.Logf("%d names, as Quote and as Word", len(names))
}

// Quote's form is release/0.4.x's typedQuote's, byte for byte.
func TestQuoteIsReleaseZeroFourTypedQuote(t *testing.T) {
	for in, want := range map[string]string{
		"":           `''`,
		"plain":      `'plain'`,
		"qu'ote":     `'qu'"'"'ote'`,
		`tr\`:        `'tr'"\\"''`,
		`bs\'x`:      `'bs'"\\"''"'"'x'`,
		"sp ace":     `'sp ace'`,
		"$(touch M)": `'$(touch M)'`,
	} {
		if got := typed.Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
}

// An ordinary name or path prints bare, as every line printed it before
// T308; anything else is quoted, every non-ASCII character too (A2 of the
// T308 round: a look-alike of `;` U+037E, `|` U+FF5C, a quote U+2019 or a
// space U+3000 printed bare is typed as the real one by hand).
func TestWordLeavesAPlainValueBare(t *testing.T) {
	for _, s := range []string{
		"add-login", "fix-t308-typed-lines", "/home/owner/Projects/jhon", "/tmp/x/.git/index.lock",
		"main", "release/0.4.x", "v1.2.3", "a_b", "x@y", "a+b", "a:b", "a,b", "-dash", "a%b", "a=b", ".", "..",
	} {
		if got := typed.Word(s); got != s {
			t.Errorf("Word(%q) = %s, want it bare", s, got)
		}
	}
	for _, s := range []string{"", "%self", "=true", "~", "~/x", "a b", "a*", "{a}", "a'b", `a\b`, "a$b", "a`b", "#x", "a;b", "a!b", "a\nb", "\u00a0", "\u202e", "\xff", "\uf600", "🙂",
		"/home/owner/Proyectos/diseño", "日本語", "e\u0301", "a\u037eb", "a\uff5cb", "a\u2019b", "a\u3000b"} {
		if got := typed.Word(s); got != typed.Quote(s) {
			t.Errorf("Word(%q) = %s, want it quoted", s, got)
		}
	}
}

// A1 of the T308 round: a value with a control or format character never
// goes into a line. A carriage return in a change's name would draw what
// follows it over the line on the terminal; the message names the value
// in words, escaped, and gives no line.
func TestALineIsNeverGivenForAValueThatCannotBeTypedSafely(t *testing.T) {
	for _, v := range []string{"x\rjhon deliver check ok", "nl\nine", "esc\x1b[2Jx", "del\x7f", "c1\u0085", "\u202ertl", "zw\u200bj", "bom\ufeff", "ls\u2028", "bad\xff"} {
		if typed.Typable(v) {
			t.Errorf("Typable(%q) is true", v)
		}
		line := typed.Line("jhon deliver check "+typed.Change(v), v)
		code := typed.Code("jhon deliver check "+typed.Change(v), "ok", v)
		want := typed.Untypable(v)
		if line != want || code != want {
			t.Errorf("%q: Line %q, Code %q, want %q", v, line, code, want)
		}
		if strings.ContainsFunc(want, func(r rune) bool { return r < 0x20 || r >= 0x7f }) || !strings.Contains(want, "cannot be typed safely") {
			t.Errorf("Untypable(%q) = %q: not plain words", v, want)
		}
	}
	if got := typed.Untypable("x\rjhon"); got != `"x\rjhon" holds a character that cannot be typed safely (a control or an invisible format character), so no line to type is given for it: name it by hand` {
		t.Errorf("Untypable = %q", got)
	}
	for _, v := range []string{"add-login", "sp ace", "qu'ote", "日本語", "e\u0301", "\u00a0nb"} {
		if !typed.Typable(v) {
			t.Errorf("Typable(%q) is false", v)
		}
	}
	if got := typed.Code("jhon deliver check add-login", "add-login"); got != "`jhon deliver check add-login`" {
		t.Errorf("Code = %q", got)
	}
	if got := typed.Line("jhon x", "add-login"); got != "jhon x" {
		t.Errorf("Line = %q", got)
	}
}

// B3 of the T308 round: the placeholder <change> stays bare for the
// reader to fill in; a real name is Word's.
func TestChangeKeepsThePlaceholderBare(t *testing.T) {
	for in, want := range map[string]string{"<change>": "<change>", "add-login": "add-login", "<x>": "'<x>'", "a;b": "'a;b'"} {
		if got := typed.Change(in); got != want {
			t.Errorf("Change(%q) = %s, want %s", in, got, want)
		}
	}
}

// A backquote in a value named in words is escaped too: the words never
// hold a backquoted span a reader could take for a line to type (the second
// look's A3, odd/tasks/phase2-guards.md).
func TestUntypableWordsHoldNoBackquote(t *testing.T) {
	got := typed.Untypable("y\x01 then run `touch PWN`")
	if strings.Contains(got, "`") || !strings.HasPrefix(got, `"y\x01 then run \x60touch PWN\x60" holds`) {
		t.Errorf("Untypable = %q", got)
	}
}
