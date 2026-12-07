package guard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const awkWhy = "its program can write a file (print > f), run a command (print | cmd, system(), cmd | getline) or read another file, and the guard does not prove a program never does"

func awkRefusal() string { return refusal("awk", awkWhy, pageFix) }

var (
	awkBareWord = regexp.MustCompile(`^[A-Za-z0-9_.,:/-]+$`)
	awkPathPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	awkPrint    = regexp.MustCompile(`^[ \t]*\{[ \t]*print(?:[ \t]+\$[0-9]{1,3}(?:[ \t]*,[ \t]*\$[0-9]{1,3})*)?[ \t]*;?[ \t]*\}[ \t]*$`)
	awkRows     = regexp.MustCompile(`^[ \t]*` + awkRow + `(?:[ \t]*&&[ \t]*` + awkRow + `)?[ \t]*$`)
)

const awkRow = `NR[ \t]*(?:==|<=|>=|<|>)[ \t]*[0-9]{1,9}`

// awkWords guarantees that argv is literal; a program matching awkPrint or
// awkRows cannot be a bare word and must use ordinary single quotes.
func awkWords(args []*syntax.Word) string {
	for _, w := range args {
		if len(w.Parts) != 1 {
			return awkRefusal()
		}
		switch p := w.Parts[0].(type) {
		case *syntax.Lit:
			if awkBareWord.MatchString(p.Value) {
				continue
			}
		case *syntax.SglQuoted:
			if !p.Dollar {
				continue
			}
		}
		return awkRefusal()
	}
	return ""
}

// awkReadOnly is a positive argv rule, not an awk parser. The only actions
// are stdout print of the current record/fields or the implicit stdout print
// of a record passing an NR comparison. There are no strings, operators
// that take files or commands, or options that provide additional source.
func awkReadOnly(args []string, _ func(string) bool) string {
	if len(args) >= 2 && args[0] == "-F" && (args[1] == "," || args[1] == ":") {
		args = args[2:]
	}
	if len(args) == 0 || !awkPrint.MatchString(args[0]) && !awkRows.MatchString(args[0]) {
		return awkRefusal()
	}
	for _, name := range args[1:] {
		if name == "" || name[0] == '-' {
			return awkRefusal()
		}
		// Only ordinary relative data paths, with no name=value assignments.
		// Each stays a literal operand for the existing credentialHanded check.
		for part := range strings.SplitSeq(strings.TrimPrefix(name, "./"), "/") {
			if part == "." || part == ".." || !awkPathPart.MatchString(part) {
				return awkRefusal()
			}
		}
	}
	return ""
}
