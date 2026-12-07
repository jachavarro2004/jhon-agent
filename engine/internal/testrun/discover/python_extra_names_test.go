package discover

import (
	"strings"
	"testing"
)

// T315: an extra or a dependency group is named in the inferred
// `uv run --extra|--group <name> pytest`, a line `jhon executions run` gives
// to `sh -c`. A name that is not a valid Python package-style name (the
// grammar uv and the packaging specifications accept) is never put in that
// line: no command is inferred, and the source says why and what the owner
// sets instead.

// uvExtra is a uv project whose one extra, name, lists pytest.
func uvExtra(name string) map[string]string {
	return map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[project.optional-dependencies]\n" + name + " = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	}
}

// uvOnlyGroup is a uv project whose one dependency group, name, lists pytest.
func uvOnlyGroup(name string) map[string]string {
	return map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[dependency-groups]\n" + name + " = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	}
}

// invalidNames are TOML keys (as written in the file) that hold no valid
// name: a shell command, an option, uv's own list separator, a blank, a
// non-ASCII letter, an empty key, and an edge that is not a letter or digit.
var invalidNames = []struct{ key, raw string }{
	{`"t;touch${IFS}MARK9;:"`, "t;touch${IFS}MARK9;:"},
	{`"x$(touch MARK9)"`, "x$(touch MARK9)"},
	{`"x` + "`touch MARK9`" + `"`, "x`touch MARK9`"},
	{`"--all-extras"`, "--all-extras"},
	{`"-x"`, "-x"},
	{`"a,b"`, "a,b"},
	{`"a b"`, "a b"},
	{`"tést"`, "tést"},
	{`""`, ""},
	{`"dev-"`, "dev-"},
	{`"_dev"`, "_dev"},
	{`"a\nb"`, "a\nb"},
}

func TestInvalidExtraOrGroupNameIsNeverInTheCommand(t *testing.T) {
	for _, n := range invalidNames {
		for kind, files := range map[string]map[string]string{"extra": uvExtra(n.key), "group": uvOnlyGroup(n.key)} {
			p := py(t, files)
			if p.TestCommand != nil {
				t.Errorf("%s %q: command %q, want none", kind, n.raw, *p.TestCommand)
				continue
			}
			if p.TestCommandSource == nil {
				t.Errorf("%s %q: no source, want why", kind, n.raw)
				continue
			}
			src := *p.TestCommandSource
			expectMatch(t, kind+" "+n.key+": source", src, `not a valid `+kind+` name`)
			expectMatch(t, kind+" "+n.key+": source", src, `no command is inferred; set test_command_override for this project in openspec/config\.yaml`)
			if strings.ContainsAny(src, "\n\r") {
				t.Errorf("%s %q: source %q is more than one line", kind, n.raw, src)
			}
			if p.Testability != Unknown() {
				t.Errorf("%s %q: testability %s, want %s", kind, n.raw, p.Testability, Unknown())
			}
		}
	}
}

// The reproduction of L212 A5, word for word: the source names the key, quoted
// so it reads as a value, and nowhere as a command.
func TestShellKeyInAnExtraIsNamedNotRun(t *testing.T) {
	p := py(t, uvExtra(`"t;touch${IFS}MARK9;:"`))
	want := `pyproject.toml pytest configuration; uv (uv.lock) would need --extra with the name of [project.optional-dependencies]."t;touch${IFS}MARK9;:", which is not a valid extra name (ASCII letters, digits, '.', '_' and '-', starting and ending with a letter or digit); no command is inferred; set test_command_override for this project in openspec/config.yaml`
	if p.TestCommand != nil || deref(p.TestCommandSource) != want {
		t.Errorf("command %v, source\n %v\nwant none and\n %s", deref(p.TestCommand), deref(p.TestCommandSource), want)
	}
}

// pytest in [project].dependencies needs no extra: the invalid name is left
// out and the command is inferred without it.
func TestInvalidExtraIsLeftOutWhenNotNeeded(t *testing.T) {
	p := py(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\ndependencies = [\"pytest\"]\n\n[project.optional-dependencies]\n\"t;touch${IFS}MARK9;:\" = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	})
	if deref(p.TestCommand) != "uv run pytest" {
		t.Errorf("command %v, want uv run pytest", deref(p.TestCommand))
	}
}

// Several extras or groups list pytest: no command, as before, and an
// invalid name among them is shown quoted, never raw.
func TestInvalidNameAmongSeveralIsQuoted(t *testing.T) {
	p := py(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[project.optional-dependencies]\ndev = [\"pytest\"]\n\"t;touch${IFS}MARK9;:\" = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	})
	if p.TestCommand != nil {
		t.Fatalf("command %q, want none", *p.TestCommand)
	}
	expectMatch(t, "source", deref(p.TestCommandSource).(string), `more than one extra or group \(\[project\.optional-dependencies\]\.dev, \[project\.optional-dependencies\]\."t;touch\$\{IFS\}MARK9;:"\)`)
}

// PRESERVE: an ordinary name, in any of the forms the grammar allows, gives
// exactly the command it gave before T315 (a key with a dot is quoted, or
// TOML reads it as a dotted key).
func TestOrdinaryExtraOrGroupNameKeepsItsCommand(t *testing.T) {
	for _, name := range []string{"dev", "test", "Test_Extra.1", "py3-tests", "x", "9"} {
		key := `"` + name + `"`
		if got := deref(py(t, uvExtra(key)).TestCommand); got != "uv run --extra "+name+" pytest" {
			t.Errorf("extra %s: command %v, want uv run --extra %s pytest", name, got, name)
		}
		if got := deref(py(t, uvOnlyGroup(key)).TestCommand); got != "uv run --group "+name+" pytest" {
			t.Errorf("group %s: command %v, want uv run --group %s pytest", name, got, name)
		}
	}
}

// T315 verifier probes: names the grammar must refuse (item 1) and TOML
// forms that could carry a name to the command (item 2).
func TestRefusedNames(t *testing.T) {
	refused := []string{
		`"."`, `".."`, `"-dev"`, `"--extra"`, `"dev\n"`, `"\ndev"`, `"dev\u0000"`, `"dev\r"`,
		`"ｄｅｖ"`, `"dév"`, `"K"`, `"٣"`, `"𝟗"`, `"dev "`, `" dev"`, `"a/b"`, `"a=b"`,
		`"~dev"`, `"a*"`, `"a?b"`, `"a[b]"`, `"x\u001b[2Kfake"`, `"a\u202eb"`, `"x y"`, `'a;b'`, `'a${IFS}b'`,
		`"a'b"`, `"a\"b"`, `"a\\b"`, `"a|b"`, `"a&b"`, `"a>b"`, `"a#b"`, `"a{b,c}"`, `"a\tb"`,
	}
	for _, key := range refused {
		for kind, files := range map[string]map[string]string{"extra": uvExtra(key), "group": uvOnlyGroup(key)} {
			p := py(t, files)
			if p.TestCommand != nil {
				t.Errorf("%s %s: command %q, want none", kind, key, *p.TestCommand)
				continue
			}
			src, _ := deref(p.TestCommandSource).(string)
			if !strings.Contains(src, "not a valid "+kind+" name") || strings.ContainsAny(src, "\n\r\x1b\x00") || strings.ContainsRune(src, ' ') || strings.ContainsRune(src, '\u202e') {
				t.Errorf("%s %s: source %q", kind, key, src)
			}
		}
	}
}

func TestAcceptedNamesKeepCommand(t *testing.T) {
	for _, name := range []string{"a..b", "A__B", "a-.-b", "0", "Dev", "DEV-1.2_x"} {
		key := `"` + name + `"`
		if got := deref(py(t, uvExtra(key)).TestCommand); got != "uv run --extra "+name+" pytest" {
			t.Errorf("extra %s: %v", name, got)
		}
		if got := deref(py(t, uvOnlyGroup(key)).TestCommand); got != "uv run --group "+name+" pytest" {
			t.Errorf("group %s: %v", name, got)
		}
	}
}

func TestTomlForms(t *testing.T) {
	cases := []struct{ name, pyproject, want string }{
		{"inline table extras", "[project]\nname = \"a\"\noptional-dependencies = { \"t;touch${IFS}M;:\" = [\"pytest\"] }\n", ""},
		{"dotted key under extras", "[project]\nname = \"a\"\n\n[project.optional-dependencies]\nt.\"x;touch M\" = [\"pytest\"]\n", ""},
		{"dotted key at root", "project.name = \"a\"\nproject.optional-dependencies.\"x;touch M\" = [\"pytest\"]\n", ""},
		{"quoted table header", "[project]\nname = \"a\"\n\n[\"dependency-groups\"]\n\"x;touch M\" = [\"pytest\"]\n", ""},
		{"include-group to hostile", "[project]\nname = \"a\"\n\n[dependency-groups]\ndev = [{include-group = \"x;touch M\"}]\n\"x;touch M\" = [\"pytest\"]\n", ""},
		{"include-group from hostile", "[project]\nname = \"a\"\n\n[dependency-groups]\n\"x;touch M\" = [{include-group = \"dev\"}]\ndev = [\"pytest\"]\n", "uv run --group dev pytest"},
		{"tool.uv dev-dependencies", "[project]\nname = \"a\"\n\n[tool.uv]\ndev-dependencies = [\"pytest\"]\ndefault-groups = [\"x;touch M\"]\n", ""},
		{"duplicate key", "[project]\nname = \"a\"\n\n[dependency-groups]\n\"x;touch M\" = [\"pytest\"]\n\"x;touch M\" = [\"pytest\"]\n", ""},
		{"literal key", "[project]\nname = \"a\"\n\n[dependency-groups]\n'x;touch M' = ['pytest']\n", ""},
	}
	for _, c := range cases {
		p := py(t, map[string]string{"pyproject.toml": c.pyproject + pytestConfig, "uv.lock": "version = 1\n"})
		got, _ := deref(p.TestCommand).(string)
		if got != c.want {
			t.Errorf("%s: command %q, want %q (source %v)", c.name, got, c.want, deref(p.TestCommandSource))
		}
		t.Logf("%s: command %q source %v", c.name, got, deref(p.TestCommandSource))
	}
}

// Item 3: the quoted name in the source carries no backquoted span (the
// L212 A3 rule for Untypable's words: a backquote is shown as \x60).
func TestSourceHasNoBackquote(t *testing.T) {
	for kind, files := range map[string]map[string]string{"extra": uvExtra("\"x`touch MARK9`\""), "group": uvOnlyGroup("\"x`touch MARK9`\"")} {
		src, _ := deref(py(t, files).TestCommandSource).(string)
		if strings.Contains(src, "`") {
			t.Errorf("%s: source carries a backquote: %s", kind, src)
		}
	}
}
