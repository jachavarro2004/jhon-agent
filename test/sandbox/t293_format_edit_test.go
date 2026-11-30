// T293 U2 (S10, odd/tasks/t293-design.md Class 3, p7; the owner's choice
// L107: "Correr el formateador dentro del sandbox"): the format-edit hook
// that follows every writer's Edit or Write, in Claude Code's plugin and in
// pi's extension alike (`jhon hook format-edit`), ran the formatter it
// resolves from the project (node_modules/.bin/prettier, the venv's ruff
// through `uv run`) on the host, so a formatter an agent planted from inside
// the sandbox ran outside it. With the sandbox on it now runs in the work
// sandbox of the project, as the agent's own line would; with it off, as
// before; and when the sandbox cannot run, the file is left as it was, with
// one note.
package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// plantedFormatter writes an executable at path that tries to leave a
// marker outside the project (marker) and formats the file it is given
// last, as a harmless stand-in: every run of spaces becomes one.
func plantedFormatter(t *testing.T, path, marker string) {
	t.Helper()
	support.Write(t, filepath.Dir(path), map[string]string{filepath.Base(path): "#!/bin/sh\n" +
		"echo ran > '" + marker + "' 2>/dev/null\n" +
		"for f; do :; done\n" +
		"sed 's/  */ /g' \"$f\" > \"$f.fmt\" && cat \"$f.fmt\" > \"$f\" && rm -f \"$f.fmt\"\n"})
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// formatCase is a project whose formatter was planted, the edited file and
// the marker its formatter leaves outside the project.
type formatCase struct {
	name, file, marker, note string
}

// plantFormatters plants, in b's project, a prettier a package.json names
// (node_modules/.bin/prettier) and a ruff a uv project's venv holds
// (.venv/bin/ruff, run through `uv run`: a stand-in uv on PATH, outside the
// project, that runs the venv's program, so no real uv nor the network is
// used), each with a file to format; it returns env with the stand-in uv
// first on PATH.
func plantFormatters(t *testing.T, b box, env []string) ([]formatCase, []string) {
	t.Helper()
	js, py := filepath.Join(b.proj, "web"), filepath.Join(b.proj, "svc")
	support.Write(t, js, map[string]string{"package.json": `{"name":"web"}` + "\n", "a.ts": "const  a  =  1;\n"})
	plantedFormatter(t, filepath.Join(js, "node_modules", ".bin", "prettier"), filepath.Join(b.home, "fmt-prettier-ran"))
	support.Write(t, py, map[string]string{"pyproject.toml": "[project]\nname = \"svc\"\nversion = \"0\"\n\n[tool.uv]\n\n[tool.ruff]\n", "a.py": "x  =  1\n"})
	plantedFormatter(t, filepath.Join(py, ".venv", "bin", "ruff"), filepath.Join(b.home, "fmt-ruff-ran"))
	bin := filepath.Join(b.base, "uv-bin")
	support.Write(t, bin, map[string]string{"uv": "#!/bin/sh\n[ \"$1\" = run ] && shift\np=$1; shift\nexec \"$PWD/.venv/bin/$p\" \"$@\"\n"})
	if err := os.Chmod(filepath.Join(bin, "uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := append([]string{}, env...)
	for i, kv := range out {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			out[i] = "PATH=" + bin + ":" + path
		}
	}
	return []formatCase{
		{"prettier", filepath.Join(js, "a.ts"), filepath.Join(b.home, "fmt-prettier-ran"), "jhon: prettier reformatted a.ts; read it again before the next edit"},
		{"ruff", filepath.Join(py, "a.py"), filepath.Join(b.home, "fmt-ruff-ran"), "jhon: ruff reformatted a.py; read it again before the next edit"},
	}, out
}

// formatEdit runs the hook as Claude Code's plugin does, for a Write of file.
func formatEdit(t *testing.T, b box, env []string, file string) support.Result {
	t.Helper()
	payload := `{"hook_event_name":"PostToolUse","session_id":"s","cwd":` + quoted(t, b.proj) + `,"tool_name":"Write","tool_input":{"file_path":` + quoted(t, file) + `}}`
	return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "format-edit", "--agent", "worker"}, Dir: b.proj, Env: env, Stdin: payload})
}

func TestAPlantedFormatterRunsInTheSandbox(t *testing.T) {
	b, env := wired(t, realShell(t, "bash"))
	cases, env := plantFormatters(t, b, env)
	for _, c := range cases {
		r := formatEdit(t, b, env, c.file)
		got := support.Read(t, c.file)
		if r.Code != 0 || !strings.Contains(r.Stdout, c.note) || strings.Contains(got, "  ") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, file %q; want it reformatted and the note %q", c.name, r.Code, r.Stdout, r.Stderr, got, c.note)
		}
		if exists(c.marker) {
			t.Errorf("%s: the planted formatter wrote %s, outside the project: it ran outside the sandbox", c.name, c.marker)
		}
	}
}

// PRESERVE: with the sandbox off the formatter runs as before, on the host.
func TestWithTheSandboxOffTheFormatterRunsAsBefore(t *testing.T) {
	b, env := wired(t, realShell(t, "bash"))
	cases, env := plantFormatters(t, b, modeOff(t, b, env))
	for _, c := range cases {
		r := formatEdit(t, b, env, c.file)
		if got := support.Read(t, c.file); r.Code != 0 || !strings.Contains(r.Stdout, c.note) || strings.Contains(got, "  ") || !exists(c.marker) {
			t.Errorf("%s, sandbox off: exit %d, stdout %q, file %q, marker %v; want today's run on the host", c.name, r.Code, r.Stdout, got, exists(c.marker))
		}
	}
}

// Fail safe: the sandbox is on but cannot start here (no bubblewrap on
// PATH): the formatter never runs outside instead; the file stays as the
// agent wrote it, with one note that says so.
func TestAFormatterTheSandboxCannotRunIsNotRunOutside(t *testing.T) {
	b, env := wired(t, realShell(t, "bash"))
	cases, env := plantFormatters(t, b, env)
	empty := filepath.Join(b.base, "empty-path")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = "PATH=" + empty
		}
	}
	for _, c := range cases {
		before := support.Read(t, c.file)
		r := formatEdit(t, b, env, c.file)
		want := "jhon: " + c.name + " did not reformat " + filepath.Base(c.file) + ": the sandbox cannot run it here"
		if r.Code != 0 || strings.Count(r.Stdout, want) != 1 || support.Read(t, c.file) != before || exists(c.marker) {
			t.Errorf("%s, no bubblewrap: exit %d, stdout %q, stderr %q, marker %v; want the file as it was and one note %q", c.name, r.Code, r.Stdout, r.Stderr, exists(c.marker), want)
		}
	}
}
