package guard

import (
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// A credentials file handed to a command word the guard cannot read (T228
// R6, S10): the word may be cat, so each of its operands that reaches a
// credentials file is refused as a listed reader's is (credentialReads,
// T271), by its name where it is not there, beside what any program is
// refused for a file that is (credentialHanded, T287 F1). A word that names
// no file, a template, an option's value and a glob the line quotes (the
// program's own pattern, quotedGlob) stay as they are.

// unreadReads are the refusals of the credentials files among argv's
// operands, argv[0] a command word the guard cannot read, but those have
// refused as content.
func unreadReads(p shellparse.Program, argv []string, ctx *Ctx, vars map[string]string, st *State, have []Finding) []Finding {
	raw := ""
	if p.Raw != nil {
		raw = *p.Raw
	}
	// A file that is there is credentialHanded's, which follows links: only
	// a word that may name one where it is not is read here, by its name,
	// a glob that names one, or a path into a home credentials folder (a
	// line of thousands of words reads none of the others).
	var words []string
	for _, w := range argv[1:] {
		if strings.HasPrefix(w, "-") || CredentialFile(w) || CredentialGlob(w) || strings.ContainsAny(w, "/~") {
			words = append(words, w)
		}
	}
	var out []Finding
	for _, f := range credentialReads(p, "cat", words, ctx, vars, st) {
		word := strings.TrimPrefix(f.What, "cat ")
		if quotedGlob(raw, word) || slices.ContainsFunc(have, func(h Finding) bool { return h.Content && strings.HasSuffix(h.What, " "+word) }) {
			continue
		}
		f.What = argv[0] + " " + word
		out = append(out, behind(argv[0], "", []Finding{f})...)
	}
	return out
}
