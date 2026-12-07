// Package typed quotes a value Jhon prints inside a command line a person
// types, or an agent runs, so that fish, bash, zsh and sh each read it
// literally (T308, odd/tasks/phase2-guards.md; typedQuote of release/0.4.x,
// T305 B1 of L183). A value a project or a sandboxed command chooses (a
// path, a workspace member's path, a change's name, a branch, a file's
// name) can hold a quote, a backslash, `$(…)`, a backtick, `;` or a
// newline; printed bare, or quoted for a POSIX shell alone, the line runs
// what the value plants when the owner types it in fish, the owner's login shell.
//
// A leaf package: it imports nothing of the engine, so every package that
// prints such a line can use it.
package typed

import (
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// quoter is Quote's replacement inside single quotes: a quote and a
// backslash each close the quote and come double-quoted, since fish reads
// \' and \\ inside single quotes, where bash, zsh and sh read neither.
var quoter = strings.NewReplacer(`'`, `'"'"'`, `\`, `'"\\"'`)

// Quote is s quoted for a person to type in bash, zsh, sh or fish, read
// literally in each: s in single quotes, a quote inside as `'"'"'` and a
// backslash as `'"\\"'`. No `!` ever stands inside double quotes, so an
// interactive bash's history expansion reads nothing either.
func Quote(s string) string {
	return "'" + quoter.Replace(s) + "'"
}

// Word is s as one word of a typed line: bare when it is plain, else
// Quote(s). Plain is non-empty and made only of ASCII letters, digits and
// `_ . / @ + : , -`, with `%` and `=` too after the first character: fish
// expands a word that starts with `%` (`%self` is its own pid) and zsh one
// that starts with `=` (`=x` is the path of the program x). Every other
// character is quoted, every non-ASCII one too: a look-alike of `;`, `|`,
// a quote or a space printed bare is typed as the real one by a person
// who retypes the line by hand. So an ordinary name or path prints as it
// always did, and only a value that needs it is quoted.
//
// A value that starts with `-` stays bare: no quoting keeps a program from
// reading it as an option.
func Word(s string) string {
	if Plain(s) {
		return s
	}
	return Quote(s)
}

// Plain is whether Word prints s bare.
func Plain(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("_./@+:,-", c) >= 0:
		case (c == '%' || c == '=') && i > 0:
		default:
			return false
		}
	}
	return true
}

// Placeholder is the change's name a line shows when it cannot name the
// change; the reader fills it in.
const Placeholder = "<change>"

// Change is a change's name as a line to type names it: Word(name), or
// Placeholder as it is, bare, for the reader to fill in.
func Change(name string) string {
	if name == Placeholder {
		return name
	}
	return Word(name)
}

// Typable is whether s can be put in a line to type at all: valid UTF-8
// with no control character (C0, DEL, C1: a carriage return or an escape
// sequence printed in a line draws over it), no format character (bidi
// controls, zero-width characters, the byte order mark: they reorder or
// hide what the line shows) and no line or paragraph separator.
func Typable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

// Untypable is what a message says in the place of a line that would name
// s, which Typable refuses: s in words, every control and non-ASCII
// character escaped as Go writes it, and why no line is given (as
// release/0.4.x's find advice does for such a path, T305 A3). A backquote
// is escaped as well, so the words hold no span that reads as a line.
func Untypable(s string) string {
	return strings.ReplaceAll(strconv.QuoteToASCII(s), "`", `\x60`) + " holds a character that cannot be typed safely (a control or an invisible format character), so no line to type is given for it: name it by hand"
}

// Unfit is the first of values Typable refuses; ok is false when there is
// none.
func Unfit(values ...string) (string, bool) {
	for _, v := range values {
		if !Typable(v) {
			return v, true
		}
	}
	return "", false
}

// Line is cmd, a line to type built with Word (or Change) from values,
// when each value is Typable; else Untypable of the first that is not.
func Line(cmd string, values ...string) string {
	if v, bad := Unfit(values...); bad {
		return Untypable(v)
	}
	return cmd
}

// drawing is whether the character r, n bytes of a string, makes a
// terminal act or hides what it shows when printed: an invalid byte, a
// control (C0, DEL, C1), a format character (bidi controls, zero-width
// characters, the byte order mark) or a line or paragraph separator,
// Typable's set.
func drawing(r rune, n int) bool {
	return r == utf8.RuneError && n == 1 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

// escaped is s with each character drawing finds, but a line end and a tab
// when lines is set, written as Go writes it in a quoted string (`\x1b`,
// `\r`, `\n`, `\u202e`, `\xff` for an invalid byte); s itself when there
// is none.
func escaped(s string, lines bool) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if drawing(r, n) && !(lines && (r == '\n' || r == '\t')) && !joining(s, i, r, n) {
			if b.Len() == 0 {
				b.Grow(len(s) + 8)
			}
			b.WriteString(s[last:i])
			q := strconv.Quote(s[i : i+n])
			b.WriteString(q[1 : len(q)-1])
			last = i + n
		}
		i += n
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// joining is whether r, n bytes at s[i:], is a joiner inside a word
// (T317 A9): a zero-width non-joiner (U+200C) or joiner (U+200D) between
// two characters that are letters, marks or symbols (an emoji), neither of
// them a joiner. A Persian or Hindi name and a family emoji hold them as
// ordinary text, and a word shows them as it shows its letters. At a
// value's start or end, beside a space, punctuation or another format
// character, or repeated, a joiner hides or joins nothing a reader sees and
// is escaped. Lines to type keep Typable's rule: no line holds one.
func joining(s string, i int, r rune, n int) bool {
	if r != '\u200c' && r != '\u200d' || i == 0 || i+n >= len(s) {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[i+n:])
	return wordPart(before) && wordPart(after)
}

// wordPart is whether r may stand beside a joiner inside a word: a letter,
// a mark (a virama, a variation selector, a combining accent) or a symbol
// (an emoji), or an emoji's skin tone (U+1F3FB-U+1F3FF).
func wordPart(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.So, r) || r >= 0x1f3fb && r <= 0x1f3ff)
}

// Shown is a value a project or a sandboxed command chose (a change's
// name, a path, a branch, a test command) as a message's words show it
// (T317): each control and format character escaped as Go writes it, a
// line end and a tab too, so a carriage return or an escape sequence
// draws nothing over the message and a newline starts no line Jhon did
// not write. Every other character is as it is, every letter of every
// script, a joiner inside a word (joining) and a backslash too: an
// ordinary value prints as it always did.
func Shown(s string) string {
	return escaped(s, false)
}

// Prose is a message Jhon wrote as the terminal gets it: Shown, but for
// its line ends and tabs, which are the message's own.
func Prose(s string) string {
	return escaped(s, true)
}

// Words is w for a message's words: each write reaches w as Prose. A
// write is escaped whole, so a writer that splits a character between two
// writes (never fmt's) gets its bytes escaped.
func Words(w io.Writer) io.Writer { return words{w} }

type words struct{ w io.Writer }

func (w words) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.w, Prose(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Code is Line framed in backquotes, as a message shows a command; the
// words of Untypable are not framed.
func Code(cmd string, values ...string) string {
	if v, bad := Unfit(values...); bad {
		return Untypable(v)
	}
	return "`" + cmd + "`"
}
