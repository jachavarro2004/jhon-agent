package discover

import (
	"strings"
	"testing"
)

// T315 verifier probes: names the grammar must refuse (item 1) and TOML
// forms that could carry a name to the command (item 2).
func TestT315vRefusedNames(t *testing.T) {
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

func TestT315vAcceptedNamesKeepCommand(t *testing.T) {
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

func TestT315vTomlForms(t *testing.T) {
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
func TestT315vSourceHasNoBackquote(t *testing.T) {
	for kind, files := range map[string]map[string]string{"extra": uvExtra("\"x`touch MARK9`\""), "group": uvOnlyGroup("\"x`touch MARK9`\"")} {
		src, _ := deref(py(t, files).TestCommandSource).(string)
		if strings.Contains(src, "`") {
			t.Errorf("%s: source carries a backquote: %s", kind, src)
		}
	}
}
