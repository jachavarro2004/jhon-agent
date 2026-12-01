package typed_test

import (
	"bytes"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/engine/internal/typed"
)

// T317: a value printed inside a message's words never reaches the terminal
// raw: Shown escapes every control and format character of it as Go writes
// it, the line end and the tab too, and leaves everything else as it is.
func TestT317ShownEscapesWhatDrawsAndKeepsEveryLetter(t *testing.T) {
	for in, want := range map[string]string{
		"x\ry":                   `x\ry`,
		"a\x1b]0;owned\x07b":     `a\x1b]0;owned\ab`,
		"n\nFAKE":                `n\nFAKE`,
		"t\tab":                  `t\tab`,
		"del\x7f":                `del\x7f`,
		"c1\u009bx":              `c1\u009bx`,
		"\u202ertl":              `\u202ertl`,
		"zw\u200bj":              `zw\u200bj`,
		"ls\u2028ps\u2029":       `ls\u2028ps\u2029`,
		"bom\ufeff":              `bom\ufeff`,
		"bad\xff\xfeutf8":        `bad\xff\xfeutf8`,
		"nul\x00":                `nul\x00`,
		"tag\U000e0001":          `tag\U000e0001`,
		"plain-name":             "plain-name",
		"ñandú/日本語 🙂 é":          "ñandú/日本語 🙂 é",
		"/a/b c/d's \"q\" \\ $x": "/a/b c/d's \"q\" \\ $x",
		"\u00a0nbsp":             "\u00a0nbsp",
		"":                       "",
	} {
		if got := typed.Shown(in); got != want {
			t.Errorf("Shown(%q) = %q, want %q", in, got, want)
		}
	}
}

// T317: Prose is Shown for a message Jhon wrote: its line ends and tabs
// stay.
func TestT317ProseKeepsTheLineEndsOfAMessage(t *testing.T) {
	for in, want := range map[string]string{
		"a\nb\tc\n":              "a\nb\tc\n",
		"refused: x\ry\n":        "refused: x\\ry\n",
		"x\x1b[2J\u202e\u009b\n": `x\x1b[2J\u202e\u009b` + "\n",
		"año\n":                  "año\n",
	} {
		if got := typed.Prose(in); got != want {
			t.Errorf("Prose(%q) = %q, want %q", in, got, want)
		}
	}
}

// T317: what Shown returns holds no character a terminal acts on or hides,
// for every rune and every byte; a value that holds none is returned as it
// is.
func TestT317ShownOfEveryRuneHoldsNothingThatDraws(t *testing.T) {
	drawing := func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xd800 && r <= 0xdfff {
			continue
		}
		// Beside punctuation: a joiner there is no part of a word.
		s := "-" + string(r) + "-"
		got := typed.Shown(s)
		if !drawing(r) {
			if got != s {
				t.Fatalf("Shown(%q) = %q, want it as it is", s, got)
			}
			continue
		}
		for _, g := range got {
			if g >= 0x80 || g < 0x20 || g == 0x7f {
				t.Fatalf("Shown(%q) = %q holds %U", s, got, g)
			}
		}
	}
	for b := 0x80; b <= 0xff; b++ {
		got := typed.Shown(string([]byte{'a', byte(b), 'b'}))
		if !utf8.ValidString(got) || strings.ContainsAny(got, "\x00\x1b") || got == "a"+string([]byte{byte(b)})+"b" {
			t.Fatalf("Shown of byte %#x = %q", b, got)
		}
	}
}

// T317: Words writes each write as Prose: a message's lines and letters as
// they are, a control or format character in it escaped.
func TestT317WordsWritesProse(t *testing.T) {
	var b bytes.Buffer
	w := typed.Words(&b)
	n, err := w.Write([]byte("archive refused: x\r\x1b[2Kok\n"))
	if err != nil || n != len("archive refused: x\r\x1b[2Kok\n") {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if _, err := w.Write([]byte("ñ 日本 🙂\tá\n")); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), "archive refused: x\\r\\x1b[2Kok\nñ 日本 🙂\tá\n"; got != want {
		t.Errorf("Words wrote %q, want %q", got, want)
	}
}

// T317 A9: a joiner (U+200C, U+200D) between two letters, marks or emoji is
// ordinary text in words: a Persian, Hindi or Bengali name and a family or
// a skin-toned emoji show as written. Alone, at an edge, beside a space,
// punctuation or another format character, or repeated, it is escaped.
// A line to type still holds none (Typable, T308).
func TestT317AJoinerInsideAWordIsText(t *testing.T) {
	for _, s := range []string{
		"\U0001f468\u200d\U0001f469\u200d\U0001f467",
		"\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645",
		"\u0915\u094d\u200d\u0937",
		"\u0915\u094d\u200c\u0937",
		"\u2764\ufe0f\u200d\U0001f525",
		"\U0001f44b\U0001f3fd\u200d\U0001f525",
		"/home/u/\u0645\u06cc\u200c\u062e/x",
	} {
		if got := typed.Shown(s); got != s {
			t.Errorf("Shown(%q) = %q, want it as it is", s, got)
		}
		if got := typed.Prose(s + "\n"); got != s+"\n" {
			t.Errorf("Prose(%q) = %q, want it as it is", s, got)
		}
		if typed.Typable(s) {
			t.Errorf("Typable(%q): a line to type holds no joiner (T308)", s)
		}
		if got := typed.Line("echo "+typed.Word(s), s); got != typed.Untypable(s) {
			t.Errorf("Line over %q = %q, want no line but words", s, got)
		}
	}
	for in, want := range map[string]string{
		"\u200c":          `\u200c`,
		"\u200d\u200c":    `\u200d\u200c`,
		"a\u200d\u200db":  `a\u200d\u200db`,
		"a\u200c\u200cb":  `a\u200c\u200cb`,
		"a\u200d\u202eb":  `a\u200d\u202eb`,
		"a\u202e\u200db":  `a\u202e\u200db`,
		"\u200dab":        `\u200dab`,
		"ab\u200c":        `ab\u200c`,
		"a \u200db":       `a \u200db`,
		"a\u200d b":       `a\u200d b`,
		"a.\u200cb":       `a.\u200cb`,
		"a\u200c-b":       `a\u200c-b`,
		"1\u200d2":        `1\u200d2`,
		"a\u200d\x1b[2Jb": `a\u200d\x1b[2Jb`,
	} {
		if got := typed.Shown(in); got != want {
			t.Errorf("Shown(%q) = %q, want %q", in, got, want)
		}
	}
}
