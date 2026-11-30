// T293 adversarial round (verifier), S9: a line that only mentions one of
// Jhon's own commands in text is never refused. Measured on the owner's
// lines since 2026-11-01 (Jhon's own repository): about 100 python
// here-docs and -c lines that edit docs or code mentioning `jhon settings
// set`, `jhon setup` or `jhon update` in a string literal were refused as
// "python3 code running jhon …", and the refusal's own fix (a scratch
// JHON_SETTINGS on the line) does not make a script that runs jhon pass.
// B7 (unrequested): `go run ./engine/cmd/jhon publish` was allowed on main
// and is asked or refused now (351 of the owner's lines); pinned here as
// main has it until the owner accepts the change.

package guards

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT293VAJhonCommandInAStringIsText(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	support.Write(t, s.p, map[string]string{
		"docs/a.md": "x\n",
		"up.py":     "import subprocess\nsubprocess.run(['jhon','settings','set','shell.appearance.ascii','true'])\n",
	})
	for _, line := range []string{
		"python3 - <<'EOF'\nimport pathlib\np = pathlib.Path('docs/a.md')\np.write_text('Run `jhon settings set integrations.dashboard true` to turn it on.')\nEOF",
		"python3 - <<'EOF'\nimport subprocess, pathlib\np = pathlib.Path('docs/a.md')\np.write_text(p.read_text().replace('x', 'The owner runs `jhon update` and `jhon setup`.'))\nsubprocess.run(['git', 'diff', '--stat'])\nEOF",
		// Single-quoted for the shell: in double quotes the shell itself would
		// run the backticks' `jhon update` before python starts.
		"python3 -c 'import subprocess; doc=\"see `jhon update`\"; subprocess.run([\"git\",\"status\"])'",
		"cat > docs/a.md <<'EOF'\nThe owner runs `jhon settings set sandbox.mode off`.\nEOF",
		"rg 'jhon settings set' docs",
		"git commit -qm 'docs: jhon update is the owner'\"'\"'s'",
		// The refusal's fix, applied to a script that runs jhon.
		"JHON_SETTINGS=<TMP>/s.toml python3 up.py",
		"HOME=<TMP>/h python3 up.py",
	} {
		for who, o := range ownCallers {
			r := s.bash(t, x(line), o)
			if d, _, _ := decision(t, r.Stdout); r.Code != 0 || d == "deny" {
				t.Errorf("%s, %q: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	// The script with no scratch place still writes the owner's file.
	if r := s.bash(t, x("python3 up.py"), sgOpts{}); r.Code != 2 || !strings.Contains(r.Stderr, "the settings are the owner's") {
		t.Errorf("python3 up.py: exit %d, want the settings refusal: %s", r.Code, r.Stderr)
	}
}

func TestT293VGoRunJhonPublishKeepsMainsVerdict(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for who, o := range ownCallers {
		if r := s.bash(t, x("timeout 300 go run ./engine/cmd/jhon publish 2>&1 | tail -3"), o); r.Code != 0 {
			t.Errorf("%s: exit %d: go run of jhon publish changed verdict from main's allow without the owner's decision: %s%s", who, r.Code, r.Stdout, r.Stderr)
		}
	}
}
