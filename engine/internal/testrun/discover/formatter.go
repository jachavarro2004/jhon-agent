package discover

// The formatter of an edited file (contracts/ldd.md, "Code checks"):
// the owning project's own formatter, the fixing side of its format check,
// so style is never an agent's call. Only a formatter the project states
// counts: the Go toolchain's gofmt, rustfmt at the crate's edition, ruff
// where it is configured (through the project's uv or poetry), and prettier
// where the project installed it.

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// A Formatter rewrites one file in place: Argv runs in Dir, the owning
// project's directory, and Tool names it.
type Formatter struct {
	Dir  string
	Argv []string
	Tool string
}

var (
	crateEdition = lazyregexp.New(`(?m)^edition\s*=\s*"(\d{4})"`)
	prettierExts = []string{".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"}
)

// owner is the directory of the nearest project holding file, never past a
// repository's root or into a directory discovery excludes; "" when none.
func owner(file string) string {
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		if excluded[filepath.Base(dir)] {
			return ""
		}
		if slices.ContainsFunc(Markers, func(m Marker) bool { return project.Exists(filepath.Join(dir, m.File)) }) {
			return dir
		}
		if isRepo(dir) || dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// formatRule is one formatter FormatterFor knows: the extensions it
// formats, and how the owning project at dir names it for the file at rel
// (nil when the project states none).
type formatRule struct {
	exts []string
	of   func(dir, rel string) *Formatter
}

// formatRules are every formatter FormatterFor knows. FormatterFor and
// MayFormat both read this table, so a formatter's extensions are named in
// one place only.
var formatRules = []formatRule{
	{[]string{".go"}, func(dir, rel string) *Formatter {
		if !project.Exists(filepath.Join(dir, "go.mod")) {
			return nil
		}
		return &Formatter{dir, []string{"gofmt", "-w", rel}, "gofmt"}
	}},
	{[]string{".rs"}, func(dir, rel string) *Formatter {
		if !project.Exists(filepath.Join(dir, "Cargo.toml")) {
			return nil
		}
		src, _ := read(filepath.Join(dir, "Cargo.toml"))
		edition := "2015" // rustfmt's own default, as Cargo's for a crate that names none
		if m := crateEdition.FindStringSubmatch(src); m != nil {
			edition = m[1]
		}
		return &Formatter{dir, []string{"rustfmt", "--edition", edition, rel}, "rustfmt"}
	}},
	{[]string{".py"}, func(dir, rel string) *Formatter {
		if !project.Exists(filepath.Join(dir, "pyproject.toml")) {
			return nil
		}
		for _, c := range checks(dir, dir, []string{"pyproject.toml"}) {
			if c.Kind == formatKind() {
				// The format check is `[<manager> run ]ruff format --check .`.
				argv := strings.Fields(strings.TrimSuffix(c.Command, " --check ."))
				return &Formatter{dir, append(argv, rel), "ruff"}
			}
		}
		return nil
	}},
	{prettierExts, func(dir, rel string) *Formatter {
		if !project.Exists(filepath.Join(dir, "package.json")) {
			return nil
		}
		if bin := filepath.Join(dir, "node_modules", ".bin", "prettier"); project.Exists(bin) {
			return &Formatter{dir, []string{bin, "--write", rel}, "prettier"}
		}
		return nil
	}},
}

// ruleFor is the formatter rule that takes file's extension, or nil.
func ruleFor(file string) *formatRule {
	ext := filepath.Ext(file)
	for i := range formatRules {
		if slices.Contains(formatRules[i].exts, ext) {
			return &formatRules[i]
		}
	}
	return nil
}

// MayFormat is whether FormatterFor could name a formatter for file under
// any project: its extension is one a formatter takes (formatRules). A file
// it is false for is never formatted, whatever exists around it, now or
// after other files are written (T276).
func MayFormat(file string) bool { return ruleFor(file) != nil }

// FormatterFor is the formatter of the file at the absolute path file, or
// nil when its project states none for it.
func FormatterFor(file string) *Formatter {
	rule := ruleFor(file)
	if rule == nil {
		return nil
	}
	dir := owner(file)
	if dir == "" {
		return nil
	}
	rel, err := filepath.Rel(dir, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	return rule.of(dir, rel)
}

// formatKind is `code_check_kind`'s format kind.
func formatKind() string {
	kinds, _ := checkVocab()
	return kinds[1]
}
