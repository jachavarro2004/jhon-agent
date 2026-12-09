//go:build !windows

package typed_test

// T308 verifier probes, second round: typed.Typable's set and
// typed.Untypable's words. Uses vRun, vShells and vLocales of
// typed_bare_word_attack_test.go.

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// Typable never admits a control (Cc), a format character (Cf), a line or
// paragraph separator, a surrogate, an overlong or out-of-range encoding.
func TestTypableRefusesEveryDrawingCharacter(t *testing.T) {
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		bad := unicode.IsControl(r) || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
		for _, s := range []string{string(r), "a" + string(r), string(r) + "a"} {
			if typed.Typable(s) == bad {
				t.Errorf("Typable(%q) = %v (category bad=%v)", s, !bad, bad)
			}
		}
	}
	for _, s := range []string{"\xc0\xaf", "\xe0\x80\xaf", "\xf0\x80\x80\xaf", "\xed\xa0\x80", "\xed\xbf\xbf", "a\xed\xa0\xbd\xed\xb8\x80", "\xf4\x90\x80\x80", "\xff", "\xe2\x82", "\x1b[2K", "\x9b", "\xc2\x9b31m", "\u0085", "\u2028", "\u2029", "\u202e", "\u2066", "\u2069", "\u200b", "\u200d", "\ufeff", "\U000e0001", "\U000e0041", "\u00ad", "\u061c", "\u180e"} {
		if typed.Typable(s) {
			t.Errorf("Typable(%q) admits it", s)
		}
	}
	for _, s := range []string{"José Núñez", "日本語", "🙂", "a b", "ñandú/año", "é", "👍🏽", "1️⃣", "\u3164", "\ua4fc", "\u05e2\u05d1\u05e8\u05d9\u05ea", "x\ufe0f"} {
		if !typed.Typable(s) {
			t.Errorf("Typable(%q) refuses an ordinary value", s)
		}
	}
}

// Every Typable non-ASCII rune, as Word quotes it, reaches the program as
// itself in fish, bash, zsh and sh in three locales: noncharacters (fish
// reserves U+FDD0-U+FDEF), private use (fish encodes raw bytes at
// U+F600-U+F6FF), unassigned code points, variation selectors, marks.
// Under -short (the sync preflight) it types vSample's fixed sample.
func TestEveryTypableRuneQuotedIsLiteral(t *testing.T) {
	values := typableRunes(t)
	t.Logf("%d typable non-ASCII runes", len(values))
	vLiteral(t, "typable rune", vSample(values, testing.Short()), vLocales)
}

// typableRunes is every Typable non-ASCII rune, each as Word quotes it.
func typableRunes(t *testing.T) []string {
	t.Helper()
	var values []string
	for r := rune(0x80); r <= utf8.MaxRune; r++ {
		s := string(r)
		if !utf8.ValidRune(r) || !typed.Typable(s) {
			continue
		}
		if typed.Word(s) != typed.Quote(s) {
			t.Fatalf("Word(%U) is not quoted", r)
		}
		values = append(values, s)
	}
	return values
}

// Untypable's words are printable ASCII only, so nothing in them draws over
// the line; they hold the value's other characters as they are.
func TestUntypableWordsArePrintableASCII(t *testing.T) {
	for _, v := range []string{"x\rjhon deliver check ok && touch PWN #", "\x1b]52;c;cm0gLXJmIH4=\x07", "a\u202eb", "\xff\xfe", "nl\nx", "a b"} {
		w := typed.Untypable(v)
		for i := 0; i < len(w); i++ {
			if w[i] < 0x20 || w[i] > 0x7e {
				t.Errorf("Untypable(%q) holds byte %#x", v, w[i])
			}
		}
		if back, err := strconv.Unquote(w[:strings.Index(w, " holds a character")]); err != nil || back != v {
			t.Errorf("Untypable(%q) does not name the value: %q, %v", v, back, err)
		}
		if typed.Line("x "+typed.Word(v), v) != w || typed.Code("x "+typed.Word(v), v) != w {
			t.Errorf("Line/Code give a line for %q", v)
		}
	}
	if !slices.Equal([]string{typed.Code("x y", "y")}, []string{"`x y`"}) || typed.Line("x y", "y") != "x y" {
		t.Error("Line/Code changed a typable line")
	}
}
