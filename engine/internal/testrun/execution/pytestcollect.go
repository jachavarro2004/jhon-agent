package execution

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/toml"
)

// pytestConfigNames are the files pytest reads its configuration from, in
// the order it tries them in each folder, the nearest folder first
// (_pytest/config/findpaths.py locate_config, pytest 9).
var pytestConfigNames = []string{"pytest.toml", ".pytest.toml", "pytest.ini", ".pytest.ini", "pyproject.toml", "tox.ini", "setup.cfg"}

// pytestDefaultNorecurse is pytest's own norecursedirs.
var pytestDefaultNorecurse = []string{"*.egg", ".*", "_darcs", "build", "CVS", "dist", "node_modules", "venv", "{arch}"}

// pytestDefaultFiles is pytest's own python_files.
var pytestDefaultFiles = []string{"test_*.py", "*_test.py"}

// pytestHooks are what a conftest.py can change collection with, which no
// configuration file shows: a project whose conftest names one is not read.
var pytestHooks = []string{"collect_ignore", "pytest_ignore_collect", "pytest_collect_file", "pytest_collect_directory", "pytest_pycollect_makemodule", "pytest_collection_modifyitems"}

// pytestValue is a pytest configuration value: an ini value or a
// pyproject.toml string as written (one item), or a pyproject.toml list.
type pytestValue struct {
	items []string
	list  bool
}

// pytestConfig is the pytest configuration of a run started in dir, read
// from the nearest of pytestConfigNames that holds one, up to top: its
// values and
// the folder that holds it ("" when none does, pytest's defaults). ok is
// false when it cannot be read as pytest reads it: a file that does not
// parse, pytest.toml or [tool.pytest]'s native TOML mode, or a setup.cfg
// whose [pytest] section pytest refuses.
func pytestConfig(top, dir string) (cfg map[string]pytestValue, at string, ok bool) {
	for d := dir; ; d = filepath.Dir(d) {
		for _, name := range pytestConfigNames {
			file := filepath.Join(d, name)
			b, err := boundedfile.ReadFile(file)
			if err != nil {
				continue
			}
			cfg, found, ok := pytestConfigOf(name, string(b))
			if !ok {
				return nil, "", false
			}
			if found {
				return cfg, d, true
			}
		}
		if rel, err := filepath.Rel(top, d); err != nil || rel == "." || strings.HasPrefix(rel, "..") || d == filepath.Dir(d) {
			return map[string]pytestValue{}, "", true
		}
	}
}

// pytestConfigOf is the pytest configuration a file named name holds, and
// whether it holds one (pytestConfig).
func pytestConfigOf(name, src string) (cfg map[string]pytestValue, found, ok bool) {
	switch name {
	case "pytest.toml", ".pytest.toml":
		return nil, true, false
	case "pyproject.toml":
		doc, err := toml.Parse(src)
		if err != nil {
			return nil, false, false
		}
		tool := toml.TableAt(doc, "tool", "pytest")
		if tool == nil {
			return nil, false, true
		}
		if len(tool.Keys()) > 1 || len(tool.Keys()) == 1 && tool.Keys()[0] != "ini_options" {
			return nil, true, false
		}
		opts := toml.TableAt(doc, "tool", "pytest", "ini_options")
		if opts == nil {
			return nil, false, true
		}
		cfg = map[string]pytestValue{}
		for _, k := range opts.Keys() {
			v, _ := opts.Get(k)
			switch v := v.(type) {
			case []toml.Value:
				l := pytestValue{list: true}
				for _, e := range v {
					l.items = append(l.items, fmt.Sprint(e))
				}
				cfg[k] = l
			case *toml.Table:
				return nil, true, false
			default:
				cfg[k] = pytestValue{items: []string{fmt.Sprint(v)}}
			}
		}
		return cfg, true, true
	}
	sections, err := parseIni(src)
	if err != nil {
		return nil, false, false
	}
	section := "pytest"
	switch name {
	case "setup.cfg":
		if _, bad := sections["pytest"]; bad {
			return nil, true, false
		}
		section = "tool:pytest"
	}
	values, has := sections[section]
	if !has {
		if name == "pytest.ini" || name == ".pytest.ini" {
			return map[string]pytestValue{}, true, true
		}
		return nil, false, true
	}
	cfg = map[string]pytestValue{}
	for k, v := range values {
		cfg[k] = pytestValue{items: []string{v}}
	}
	return cfg, true, true
}

// parseIni reads an ini file as iniconfig does for pytest: sections, `name =
// value` or `name: value`, indented lines continuing a value, comment lines
// opening with `#` or `;`, no inline comments.
func parseIni(src string) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	section, last := "", ""
	sc := bufio.NewScanner(strings.NewReader(src))
	sc.Buffer(make([]byte, 0, 64*1024), maxReaderBytes)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if t := strings.TrimLeft(line, " \t"); t == "" || t[0] == '#' || t[0] == ';' {
			continue
		}
		line = strings.TrimRight(line, " \t\r")
		switch {
		case line[0] == '[':
			head := line
			for _, c := range "#;" {
				head, _, _ = strings.Cut(head, string(c))
				head = strings.TrimRight(head, " \t")
			}
			if !strings.HasSuffix(head, "]") || len(head) < 3 {
				return nil, fmt.Errorf("line %d: a section header", n)
			}
			section, last = head[1:len(head)-1], ""
			if _, dup := out[section]; dup {
				return nil, fmt.Errorf("line %d: duplicate section", n)
			}
			out[section] = map[string]string{}
		case line[0] == ' ' || line[0] == '\t':
			if section == "" || last == "" {
				return nil, fmt.Errorf("line %d: an unexpected continuation", n)
			}
			if v := out[section][last]; v != "" {
				out[section][last] = v + "\n" + strings.TrimSpace(line)
			} else {
				out[section][last] = strings.TrimSpace(line)
			}
		default:
			name, value, eq := strings.Cut(line, "=")
			if !eq || strings.Contains(name, ":") {
				name, value, eq = strings.Cut(line, ":")
			}
			if !eq || section == "" {
				return nil, fmt.Errorf("line %d: an unexpected line", n)
			}
			last = strings.TrimSpace(name)
			if _, dup := out[section][last]; dup {
				return nil, fmt.Errorf("line %d: duplicate name", n)
			}
			out[section][last] = strings.TrimSpace(value)
		}
	}
	return out, sc.Err()
}

// args is an `args` value as pytest reads it: a list as its items, a string
// split as a POSIX shell splits it (shlex.split). ok is false for an
// unterminated quote.
func (v pytestValue) args() ([]string, bool) {
	if v.list {
		return v.items, true
	}
	var out []string
	for _, s := range v.items {
		w, ok := shlexSplit(s)
		if !ok {
			return nil, false
		}
		out = append(out, w...)
	}
	return out, true
}

// shlexSplit is Python's shlex.split(s) in POSIX mode.
func shlexSplit(s string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	in, quote := false, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`\n", s[i+1]) >= 0 {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, in = c, true
		case c == '\\':
			if i+1 >= len(s) {
				return nil, false
			}
			i++
			cur.WriteByte(s[i])
			in = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		case c == '#' && !in:
			// shlex.split's comments: the rest of the line.
			for i < len(s) && s[i] != '\n' {
				i++
			}
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if in {
		out = append(out, cur.String())
	}
	return out, true
}

// fnmatchRe is Python's fnmatch.translate(pattern), case-sensitive as on
// POSIX: `*` matches any run of characters, `/` included.
func fnmatchRe(pattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`^(?s:`)
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			b.WriteString(`.*`)
		case '?':
			b.WriteString(`.`)
		case '[':
			j := i + 1
			if j < len(pattern) && pattern[j] == '!' {
				j++
			}
			if j < len(pattern) && pattern[j] == ']' {
				j++
			}
			for j < len(pattern) && pattern[j] != ']' {
				j++
			}
			if j >= len(pattern) {
				b.WriteString(`\[`)
				continue
			}
			class := pattern[i+1 : j]
			class = strings.ReplaceAll(class, `\`, `\\`)
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			} else if strings.HasPrefix(class, "^") {
				class = `\` + class
			}
			b.WriteString("[" + class + "]")
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`)$`)
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile(`^$.`)
	}
	return re
}

// fnmatchEx is pytest's fnmatch_ex: a pattern with no `/` matches the
// path's last element, any other the whole path, a relative pattern under
// any folder.
func fnmatchEx(pattern, abs string) bool {
	name := filepath.Base(abs)
	if strings.Contains(pattern, "/") {
		name = abs
		if !filepath.IsAbs(pattern) {
			pattern = "*/" + pattern
		}
	}
	return fnmatchRe(pattern).MatchString(name)
}

// pytestCollection is what pytest collects in a run started in a project's
// folder (pytestCollected).
type pytestCollection struct {
	roots, norecurse, files []string
	ignore, ignoreGlob      []string
	venv                    bool
}

// pytestCollected calls fn with each test module pytest collects in a run
// started in dir (absolute), by the project's own configuration
// (pytestConfig, then PYTEST_ADDOPTS): from testpaths when it names any, else
// dir; never into a folder norecursedirs (pytest's own by default) matches,
// `__pycache__`, a virtual environment, or a path `--ignore` or
// `--ignore-glob` names in addopts; only files python_files matches. skip are
// folders never entered (the projects nested in it with tests of their
// own). ok is false, and fn is never called, when the configuration cannot
// be read, or names what changes collection beyond that (`-m`, `-k`,
// `--deselect`, `-o`, `-c`, `--pyargs`, an argument of its own, a conftest
// that ignores or makes files): the caller then counts nothing (T291, L75
// B3).
//
// testpaths is followed as the configuration says, though pytest reads it
// only when it starts in its rootdir: a module outside testpaths is then
// counted collected by none, so the count can only be lower.
func pytestCollected(top, dir string, skip map[string]bool, fn func(abs string)) bool {
	cfg, at, ok := pytestConfig(top, dir)
	if !ok {
		return false
	}
	c := pytestCollection{norecurse: pytestDefaultNorecurse, files: pytestDefaultFiles}
	arg := func(key string) ([]string, bool) {
		v, set := cfg[key]
		if !set {
			return nil, true
		}
		return v.args()
	}
	if v, ok := arg("norecursedirs"); !ok {
		return false
	} else if _, set := cfg["norecursedirs"]; set {
		c.norecurse = v
	}
	if v, ok := arg("python_files"); !ok {
		return false
	} else if _, set := cfg["python_files"]; set {
		c.files = v
	}
	opts, ok := arg("addopts")
	if !ok {
		return false
	}
	if env := os.Getenv("PYTEST_ADDOPTS"); env != "" {
		w, ok := shlexSplit(env)
		if !ok {
			return false
		}
		opts = append(opts, w...)
	}
	if !c.readOpts(dir, opts) {
		return false
	}
	paths, ok := arg("testpaths")
	if !ok {
		return false
	}
	base := cmpOr(at, dir)
	for _, p := range paths {
		matches, _ := filepath.Glob(filepath.Join(base, p))
		for _, m := range matches {
			if rel, err := filepath.Rel(dir, m); err == nil && !strings.HasPrefix(rel, "..") {
				c.roots = append(c.roots, m)
			}
		}
	}
	if len(c.roots) == 0 {
		c.roots = []string{dir}
	}
	// A conftest between dir and the rootdir applies too.
	for d := dir; ; d = filepath.Dir(d) {
		if conftestCollects(filepath.Join(d, "conftest.py")) {
			return false
		}
		if rel, err := filepath.Rel(top, d); err != nil || rel == "." || strings.HasPrefix(rel, "..") || d == filepath.Dir(d) {
			break
		}
	}
	var modules []string
	for _, r := range c.roots {
		read := true
		_ = filepath.WalkDir(r, func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if c.ignored(p) {
				if e.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if e.IsDir() {
				if p != r && (e.Name() == "__pycache__" || skip[p] || !c.venv && inVenv(p) || c.norecursed(p)) {
					return filepath.SkipDir
				}
				return nil
			}
			if e.Name() == "conftest.py" && conftestCollects(p) {
				read = false
				return filepath.SkipAll
			}
			if strings.HasSuffix(e.Name(), ".py") && c.matches(p) {
				modules = append(modules, p)
			}
			return nil
		})
		if !read {
			return false
		}
	}
	seen := map[string]bool{}
	for _, m := range modules {
		if !seen[m] {
			seen[m] = true
			fn(m)
		}
	}
	return true
}

// cmpOr is a, or b when a is "".
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// readOpts reads addopts (opts, relative paths taken from dir, where pytest
// starts): --ignore, --ignore-glob and --collect-in-virtualenv; false for
// any option or argument that changes what is collected otherwise. A word
// that follows an option with no `=` is taken for that option's value.
func (c *pytestCollection) readOpts(dir string, opts []string) bool {
	refused := map[string]bool{"-m": true, "-k": true, "--deselect": true, "-o": true, "--override-ini": true, "-c": true, "--config-file": true, "--pyargs": true, "--rootdir": true, "--confcutdir": true, "--noconftest": true}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(dir, p)
	}
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		name, value, eq := strings.Cut(o, "=")
		switch {
		case !strings.HasPrefix(o, "-"):
			if i == 0 || strings.Contains(opts[i-1], "=") || !strings.HasPrefix(opts[i-1], "-") {
				return false
			}
		case refused[name] || strings.HasPrefix(o, "-m") && len(o) > 2 && !strings.HasPrefix(o, "--") || strings.HasPrefix(o, "-k") && !strings.HasPrefix(o, "--") && len(o) > 2:
			return false
		case name == "--ignore" || name == "--ignore-glob":
			if !eq {
				if i+1 >= len(opts) {
					return false
				}
				i++
				value = opts[i]
			}
			if name == "--ignore" {
				c.ignore = append(c.ignore, abs(value))
			} else {
				c.ignoreGlob = append(c.ignoreGlob, abs(value))
			}
		case o == "--collect-in-virtualenv":
			c.venv = true
		}
	}
	return true
}

// ignored is whether --ignore or --ignore-glob leaves the path p out.
func (c *pytestCollection) ignored(p string) bool {
	for _, i := range c.ignore {
		if p == i {
			return true
		}
	}
	for _, g := range c.ignoreGlob {
		if fnmatchRe(g).MatchString(p) {
			return true
		}
	}
	return false
}

// norecursed is whether norecursedirs keeps pytest out of the folder p.
func (c *pytestCollection) norecursed(p string) bool {
	for _, pat := range c.norecurse {
		if fnmatchEx(pat, p) {
			return true
		}
	}
	return false
}

// matches is whether python_files takes the file p for a test module.
func (c *pytestCollection) matches(p string) bool {
	for _, pat := range c.files {
		if fnmatchEx(pat, p) {
			return true
		}
	}
	return false
}

// inVenv is pytest's _in_venv: the folder p holds pyvenv.cfg or
// conda-meta/history.
func inVenv(p string) bool {
	for _, f := range []string{"pyvenv.cfg", "conda-meta/history"} {
		if st, err := os.Stat(filepath.Join(p, f)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// conftestCollects is whether the conftest.py at file names a hook or
// variable that changes what pytest collects (pytestHooks).
func conftestCollects(file string) bool {
	b, err := boundedfile.ReadFile(file)
	if err != nil {
		return false
	}
	src := string(b)
	for _, h := range pytestHooks {
		if strings.Contains(src, h) {
			return true
		}
	}
	return false
}
