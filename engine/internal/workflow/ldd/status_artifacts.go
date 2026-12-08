package ldd

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/requirements"
)

// ── text helpers ────────────────────────────────────────────────────────────

func unfenced(src string) []requirements.Line {
	return slices.DeleteFunc(requirements.MarkdownLines(src), func(l requirements.Line) bool { return l.Fenced })
}

var placeholder = lazyregexp.New(`\b(?:TBD|TODO|FIXME)\b|<[^<>` + jscompat.SpaceChars + `][^<>\n]*>`)

// emptySections are the level-two-and-deeper sections with no content line
// before the next heading of equal or higher level.
func emptySections(src string) []string {
	lines := requirements.MarkdownLines(src)
	var out []string
	for i, l := range lines {
		h := requirements.HeadingOf(l)
		if h == nil || h.Level < 2 {
			continue
		}
		content := false
		for _, next := range lines[i+1:] {
			n := requirements.HeadingOf(next)
			if n != nil && n.Level <= h.Level {
				break
			}
			if n == nil && jscompat.Trim(next.Text) != "" {
				content = true
				break
			}
		}
		if !content {
			out = append(out, h.Text)
		}
	}
	return out
}

// section is the body of a level-two section by exact title, or nil.
func section(src, title string) []requirements.Line {
	lines := requirements.MarkdownLines(src)
	at := slices.IndexFunc(lines, func(l requirements.Line) bool {
		h := requirements.HeadingOf(l)
		return h != nil && h.Level == 2 && h.Text == title
	})
	if at < 0 {
		return nil
	}
	var out []requirements.Line
	for _, l := range lines[at+1:] {
		if h := requirements.HeadingOf(l); h != nil && h.Level <= 2 {
			break
		}
		out = append(out, l)
	}
	return out
}

var (
	itemLead     = lazyregexp.New(`^[-*][ \t]+`)
	continuation = lazyregexp.New(`^[ \t]+[^` + jscompat.SpaceChars + `]`)
)

// listItems are the top-level list items of a section, each with its indented continuation lines.
func listItems(lines []requirements.Line) []string {
	var items []string
	for _, l := range lines {
		switch {
		case l.Fenced:
		case itemLead.MatchString(l.Text):
			items = append(items, l.Text)
		case len(items) > 0 && continuation.MatchString(l.Text):
			items[len(items)-1] += "\n" + l.Text
		}
	}
	return items
}

// ── artifact states (contracts/ldd.md, "Artifact states") ─────────────

var (
	codeSpan  = lazyregexp.New("`([^`]+)`")
	extension = lazyregexp.New(`\.[A-Za-z][A-Za-z0-9]{0,9}$`)
)

// ExplorationState is done when the exploration names a backticked
// repository path outside fenced code; src nil is a missing file.
func ExplorationState(src *string) string {
	v := sv()
	if src == nil {
		return v.missing
	}
	path := func(t string) bool {
		return strings.IndexFunc(t, jscompat.IsSpace) < 0 && !strings.Contains(t, "://") && (strings.Contains(t, "/") || extension.MatchString(t))
	}
	for _, l := range unfenced(*src) {
		for _, m := range codeSpan.FindAllStringSubmatch(l.Text, -1) {
			if path(jscompat.Trim(m[1])) {
				return v.done
			}
		}
	}
	return v.partial
}

var (
	sourceItem = lazyregexp.New(`^[-*][ \t]+\[(S\d+)\]`)
	sourceRef  = lazyregexp.New(`\[(S\d+)\]`)
)

// ResearchState is done when the research holds a claim and every claim
// cites a source its `## Sources` declares.
func ResearchState(src *string) string {
	v := sv()
	if src == nil {
		return v.missing
	}
	declared := map[string]bool{}
	for _, i := range listItems(section(*src, "Sources")) {
		if m := sourceItem.FindStringSubmatch(i); m != nil {
			declared[m[1]] = true
		}
	}
	claims := listItems(section(*src, "Claims"))
	resolves := func(c string) bool {
		return slices.ContainsFunc(sourceRef.FindAllStringSubmatch(c, -1), func(m []string) bool { return declared[m[1]] })
	}
	if len(claims) > 0 && !slices.ContainsFunc(claims, func(c string) bool { return !resolves(c) }) {
		return v.done
	}
	return v.partial
}

// ProposalState is done when the proposal has `## Why` and `## What
// Changes`, no placeholder outside fences, and no empty section.
func ProposalState(src *string) string {
	v := sv()
	if src == nil {
		return v.missing
	}
	lines := unfenced(*src)
	var titles []string
	for _, l := range lines {
		if h := requirements.HeadingOf(l); h != nil && h.Level == 2 {
			titles = append(titles, h.Text)
		}
	}
	required := slices.Contains(titles, "Why") && slices.Contains(titles, "What Changes")
	held := slices.ContainsFunc(lines, func(l requirements.Line) bool { return placeholder.MatchString(l.Text) }) || len(emptySections(*src)) > 0
	if required && !held {
		return v.done
	}
	return v.partial
}

// specFiles are every `spec.md` under the change's specs/ directory, as
// relative path and text, in JavaScript string order. As readdirSync's
// recursive listing, it does not descend into symlinked directories.
func specFiles(l layout.Layout, dir string) ([][2]string, error) {
	root := filepath.Join(dir, l.DeltaSpecs())
	if !project.Exists(root) {
		return nil, nil
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("ENOTDIR: not a directory, scandir '%s'", root)
	}
	// The trailing separator follows specs/ itself when it is a symlink, as readdirSync does.
	walk := root + string(filepath.Separator)
	var names []string
	err := filepath.WalkDir(walk, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != walk && d.Name() == "spec.md" {
			rel, _ := filepath.Rel(root, p)
			names = append(names, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(names, jscompat.Compare)
	out := make([][2]string, 0, len(names))
	for _, f := range names {
		b, err := boundedfile.ReadFile(filepath.Join(root, f))
		if err != nil {
			return nil, err
		}
		out = append(out, [2]string{f, string(b)})
	}
	return out, nil
}

// SpecsState is done when every spec holds requirements and each has a
// scenario, except those of a heading-only operation (a REMOVED one). The
// error is a contracts/spec-delta.md that cannot be read.
func SpecsState(l layout.Layout, specs []string) (string, error) {
	v := sv()
	if len(specs) == 0 {
		return v.missing, nil
	}
	for _, src := range specs {
		reqs, err := l.Scenarios(src, 0)
		if err != nil {
			return "", err
		}
		if len(reqs) == 0 {
			return v.partial, nil
		}
		if slices.ContainsFunc(reqs, func(r layout.Requirement) bool { return !r.HeadingOnly && len(r.Scenarios) == 0 }) {
			return v.partial, nil
		}
	}
	return v.done, nil
}

var letterOrDigit = lazyregexp.New(`[\p{L}\p{N}]`)

// DesignState is done when the design holds content beyond headings and placeholders.
func DesignState(src *string) string {
	v := sv()
	if src == nil {
		return v.missing
	}
	for _, l := range requirements.MarkdownLines(*src) {
		if requirements.HeadingOf(l) == nil && letterOrDigit.MatchString(placeholder.ReplaceAllString(l.Text, "")) {
			return v.done
		}
	}
	return v.partial
}
