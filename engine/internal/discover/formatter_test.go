package discover

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestFormatterIsTheOwningProjectsOwnFormatter(t *testing.T) {
	root := tree(t, map[string]string{
		"svc/go.mod":                     "module example.com/svc\n",
		"svc/a.go":                       "",
		"svc/README.md":                  "",
		"rs/Cargo.toml":                  "[package]\nname = \"rs\"\nedition = \"2021\"\n",
		"rs/src/lib.rs":                  "",
		"old/Cargo.toml":                 "[package]\nname = \"old\"\n",
		"old/src/lib.rs":                 "",
		"py/pyproject.toml":              "[project]\nname = \"py\"\n\n[tool.ruff]\n",
		"py/uv.lock":                     "",
		"py/app.py":                      "",
		"bare/pyproject.toml":            "[project]\nname = \"bare\"\n",
		"bare/app.py":                    "",
		"web/package.json":               `{"name": "web"}`,
		"web/node_modules/.bin/prettier": "",
		"web/src/a.ts":                   "",
		"plain/package.json":             `{"name": "plain"}`,
		"plain/a.js":                     "",
		"loose.go":                       "",
	})
	for file, want := range map[string]*Formatter{
		"svc/a.go":       {Dir: "svc", Argv: []string{"gofmt", "-w", "a.go"}, Tool: "gofmt"},
		"svc/README.md":  nil,
		"rs/src/lib.rs":  {Dir: "rs", Argv: []string{"rustfmt", "--edition", "2021", "src/lib.rs"}, Tool: "rustfmt"},
		"old/src/lib.rs": {Dir: "old", Argv: []string{"rustfmt", "--edition", "2015", "src/lib.rs"}, Tool: "rustfmt"},
		"py/app.py":      {Dir: "py", Argv: []string{"uv", "run", "ruff", "format", "app.py"}, Tool: "ruff"},
		"bare/app.py":    nil,
		"web/src/a.ts":   {Dir: "web", Argv: []string{filepath.Join(root, "web", "node_modules", ".bin", "prettier"), "--write", "src/a.ts"}, Tool: "prettier"},
		"plain/a.js":     nil,
		"loose.go":       nil,
	} {
		got := FormatterFor(filepath.Join(root, file))
		if got != nil {
			rel, _ := filepath.Rel(root, got.Dir)
			got.Dir = rel
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", file, got, want)
		}
	}
}

// T276: MayFormat and FormatterFor read one table. In a project that states
// every formatter Jhon knows (go.mod, Cargo.toml, ruff in pyproject.toml,
// package.json with prettier installed), FormatterFor names one for a file
// exactly when MayFormat says one could: a formatter's extension added to
// FormatterFor and not to MayFormat (or the other way) fails here, and pi
// would skip format-edit for a file its project formats.
func TestMayFormatIsExactlyTheExtensionsFormatterForFormats(t *testing.T) {
	root := tree(t, map[string]string{
		"all/go.mod":                     "module example.com/all\n",
		"all/Cargo.toml":                 "[package]\nname = \"all\"\nedition = \"2021\"\n",
		"all/pyproject.toml":             "[project]\nname = \"all\"\n\n[tool.ruff]\n",
		"all/uv.lock":                    "",
		"all/package.json":               `{"name": "all"}`,
		"all/node_modules/.bin/prettier": "",
	})
	others := []string{"", ".md", ".txt", ".json", ".yaml", ".yml", ".toml", ".mod", ".sum", ".lock", ".c", ".h", ".cc", ".java", ".kt", ".rb",
		".sh", ".css", ".scss", ".html", ".vue", ".svelte", ".swift", ".php", ".sql", ".proto", ".tf", ".pyi", ".pyw", ".ipynb", ".graphql"}
	exts := slices.Clone(others)
	for _, r := range formatRules {
		exts = append(exts, r.exts...)
	}
	formatted := 0
	for _, ext := range exts {
		file := filepath.Join(root, "all", "src", "x"+ext)
		got := FormatterFor(file) != nil
		if got != MayFormat(file) {
			t.Errorf("x%s: FormatterFor names a formatter: %v; MayFormat: %v", ext, got, MayFormat(file))
		}
		if got {
			formatted++
		}
	}
	if formatted != len(exts)-len(others) {
		t.Errorf("%d extensions formatted in the project that states every formatter; want each of formatRules' %d", formatted, len(exts)-len(others))
	}
	// Whatever the project holds, MayFormat is the extension alone.
	for _, file := range []string{"/nowhere/a.go", "/nowhere/b.md", "relative/c.ts"} {
		want := filepath.Ext(file) != ".md"
		if MayFormat(file) != want {
			t.Errorf("MayFormat(%s) = %v, want %v", file, MayFormat(file), want)
		}
	}
}
