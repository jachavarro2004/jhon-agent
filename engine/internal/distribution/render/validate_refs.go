package render

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// repoMarkdown is the validation surface, derived, never hand-picked:
// everything in the repository, plus every SKILL.md an agent body reads.
func (e *engine) repoMarkdown() []string {
	out := []string{filepath.Join(e.prose, "orchestrator.md")}
	if exists(filepath.Join(e.root, "README.md")) {
		out = append(out, filepath.Join(e.root, "README.md"))
	}
	// A generated body on disk may be stale or absent; validation reads
	// the expansion itself.
	generated := e.generatedBodies()
	for _, dir := range repoDirs {
		abs := filepath.Join(e.prose, dir)
		for _, f := range readDir(abs) {
			if p := filepath.Join(abs, f.Name()); strings.HasSuffix(f.Name(), ".md") && !generated.Has(p) {
				out = append(out, p)
			}
		}
	}
	out = append(out, generated.Keys()...)
	for _, name := range e.releaseCommands() {
		out = append(out, filepath.Join(e.pluginSkills(), name, "SKILL.md"))
	}
	for _, skill := range e.ownedSkills() {
		from := filepath.Join(e.prose, "skills", skill)
		for _, rel := range walk(from) {
			if strings.HasSuffix(rel, ".md") {
				out = append(out, filepath.Join(from, rel))
			}
		}
	}
	return out
}

// joinPath is path.join: a trailing slash on the last part is kept.
func joinPath(parts ...string) string {
	p := filepath.Join(parts...)
	if last := parts[len(parts)-1]; strings.HasSuffix(last, "/") && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

var ownSkillRef = lazyregexp.New(`^\.(?:claude|agents)/skills/([a-z0-9-]+)(/` + jscompat.Dot + `*)?$`)

// resolveRef resolves a documented path to a real one. The source's legacy paths
// (`~/dev/jhon/...`, formerly `~/.agents/jhon/...`) and the active release (`~/.local/share/jhon/
// current/...`) both name this repository, and `~/.claude/skills/<name>` or
// `~/.agents/skills/<name>` a skill it owns, so they resolve against the
// root rather than $HOME.
func (e *engine) resolveRef(ref string) string {
	if !strings.HasPrefix(ref, "~/") {
		// The prose's references are relative to prose/; a path into the
		// rest of the tree names its top directory.
		if top, _, _ := strings.Cut(ref, "/"); slices.Contains(treeDirs, top) {
			return joinPath(e.root, ref)
		}
		return joinPath(e.prose, ref)
	}
	rest := ref[2:]
	if own := ownSkillRef.FindStringSubmatch(rest); own != nil && exists(filepath.Join(e.prose, "skills", own[1])) {
		return joinPath(e.prose, "skills", own[1], own[2])
	}
	switch {
	case strings.HasPrefix(rest, "dev/jhon/"):
		return joinPath(e.root, rest[len("dev/jhon/"):])
	case strings.HasPrefix(rest, ".agents/jhon/"): // the source's place before L207
		return joinPath(e.root, rest[len(".agents/jhon/"):])
	case rest == ".local/share/jhon/current" || rest == "dev/jhon" || rest == ".agents/jhon":
		return e.root
	case strings.HasPrefix(rest, ".local/share/jhon/current/"):
		return joinPath(e.root, rest[len(".local/share/jhon/current/"):])
	}
	return joinPath(e.home, rest)
}

// lines is src split at "\n", as String.prototype.split("\n").
func lines(src string) []string { return strings.Split(src, "\n") }

// hasLine is a `^line$` test under the m flag: whether some line of src,
// split at every JavaScript line terminator, is exactly line.
func hasLine(src, line string) bool {
	return slices.Contains(strings.FieldsFunc(src, func(r rune) bool {
		return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
	}), line)
}

// slashCommands are the `/ldd…` and `/jhon-ldd…` tokens of a line that
// start a word: (?<=^|[\s`("'[]) emulated, as RE2 has no lookbehind.
func slashCommands(line string) []string {
	var out []string
	for from := 0; from < len(line); {
		m := slashCommand.FindStringSubmatchIndex(line[from:])
		if m == nil {
			break
		}
		start := from + m[0]
		prev, _ := utf8.DecodeLastRuneInString(line[:start])
		if start == 0 || jscompat.IsSpace(prev) || strings.ContainsRune("`(\"'[", prev) {
			out = append(out, line[from+m[2]:from+m[3]])
			from += m[1]
		} else {
			from = start + 1
		}
	}
	return out
}

// anchor is a sentence a file must state, as a pattern over its text with
// whitespace flattened.
type anchor struct{ file, pattern, what string }

// anchors reports each anchor its file does not state.
func anchors(add func(string, int, string, string), rule string, flat func(string) string, list []anchor, root string) {
	for _, a := range list {
		file := filepath.Join(root, a.file)
		if !regexp.MustCompile(a.pattern).MatchString(flat(file)) {
			add(file, 0, rule, "does not state "+a.what)
		}
	}
}
