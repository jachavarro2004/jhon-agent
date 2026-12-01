package typed

// T317 verifier probes (odd/tasks/phase2-guards.md T317; S10, S11): what
// typed.Words does with an invalid byte, a write split inside a character
// or an escape sequence, and an ordinary name with a joiner.

import (
	"bytes"
	"strings"
	"testing"
)

func t317vWrite(parts ...string) string {
	var b bytes.Buffer
	w := Words(&b)
	for _, p := range parts {
		if n, err := w.Write([]byte(p)); err != nil || n != len(p) {
			panic("short write")
		}
	}
	return b.String()
}

// A lone C1 byte (0x9b, CSI on a terminal in an 8-bit mode) and 0xff reach
// the terminal escaped, never raw.
func TestT317vInvalidBytesAreEscaped(t *testing.T) {
	for in, want := range map[string]string{"a\x9bb": `a\x9bb`, "a\xffb": `a\xffb`, "\xc2\x9b": `\u009b`, "\x1b[31m": `\x1b[31m`} {
		if got := t317vWrite(in); got != want {
			t.Errorf("Words(%q) = %q, want %q", in, got, want)
		}
	}
}

// A character or an escape split across two writes is escaped in each
// half: no write lets a raw control or format character through.
func TestT317vSplitWritesSmuggleNothing(t *testing.T) {
	for _, parts := range [][]string{{"x\xe2\x80", "\xae-y"}, {"x\xc2", "\x9b[2J"}, {"\x1b", "]0;t\x07"}} {
		got := t317vWrite(parts...)
		for _, r := range got {
			if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || r >= 0x80 && r <= 0x9f || r == '\u202e' {
				t.Errorf("Words(%q) let %U through: %q", parts, r, got)
			}
		}
		if strings.ContainsRune(got, '�') {
			t.Errorf("Words(%q) = %q: a replacement character hides the byte", parts, got)
		}
	}
}

// Line ends, tabs, backslashes, letters and emoji are as written.
func TestT317vOrdinaryTextKept(t *testing.T) {
	in := "a\tb\\c\nñ 日本 🙂 U+FFFD:�"
	if got := t317vWrite(in); got != in {
		t.Errorf("Words(%q) = %q", in, got)
	}
	if got := Shown("a\nb\tc"); got != `a\nb\tc` {
		t.Errorf("Shown = %q", got)
	}
}

// ADVISORY (fails on the candidate by its design): a joiner inside an
// emoji family or a Persian/Hindi word (U+200D, U+200C) is ordinary text a
// name holds; prose that keeps it shows the name the owner typed.
func TestT317vAdvisoryJoinerKeptInProse(t *testing.T) {
	for _, s := range []string{"👨\u200d👩", "می\u200cخواهم", "क्\u200dष"} {
		if got := Prose(s); got != s {
			t.Errorf("Prose(%q) = %q", s, got)
		}
	}
}
