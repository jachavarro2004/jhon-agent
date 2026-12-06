package guards

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// These are hook payloads only: no command in the table is executed.
func TestInspectionGrammar(t *testing.T) {
	dir, state, cfg := realTemp(t), realTemp(t), realTemp(t)
	const text = "a,one\nb,two\nc,three\nd,four\n"
	support.Write(t, dir, map[string]string{"lines.txt": text, "fixture.pem": ""})
	symlink(t, "fixture.pem", filepath.Join(dir, "alias.txt"))
	support.Write(t, cfg, map[string]string{"settings.toml": "schema = 1\n\n[sandbox]\nmode = \"off\"\n"})
	// A home of its own: with the developer's, a hook run moves his install
	// record into this state folder (session.ReadInstall), which the check
	// below would read as a write of the inspection.
	env := support.Env("HOME="+realTemp(t), "JHON_SETTINGS="+filepath.Join(cfg, "settings.toml"), "XDG_STATE_HOME="+state)
	const (
		awkRefusal = "awk: its program can write a file (print > f), run a command (print | cmd, system(), cmd | getline) or read another file, and the guard does not prove a program never does. Instead: " + pageFix + ", and filter with grep, cut or sort"
		assignment = "the assignment of PAGE: a name in the environment, or an uppercase shell variable, changes what the next program reads or which program runs. Instead: use a lowercase name that is not set in the environment"
		credential = " holds credentials, which the owner handles: no agent reads, edits, or deletes it. Use a template such as .env.example for the expected fields; ask the owner to configure the credential without sharing its value. Instead: use the credential as one, through the program's own option or variable for it (ssh -i, scp -i, curl --cert or --key, docker --env-file, a tool's --profile), never as a file it reads, copies or sends; a template such as .env.example is sent like any file; or the owner runs the line himself"
	)
	for _, tc := range []struct{ name, command, why string }{
		{"sed_page", "sed -n '2,4p' lines.txt", ""},
		{"sed_print_number_quit", "sed -n '2=;3p;4q' lines.txt", ""},
		{"sed_stdin", "cat lines.txt | sed -n '2p'", ""},
		{"awk_print", "awk '{print}' lines.txt", ""},
		{"awk_fields", `awk -F , '{print $1, $2}' lines.txt`, ""},
		{"awk_rows", "awk 'NR>=2 && NR<=4' lines.txt", ""},
		{"awk_stdin", `cat lines.txt | awk '{print $1}'`, ""},
		{"uppercase", "PAGE=2; head -n 2 lines.txt", assignment},
		{"lowercase", "page=2; head -n 2 lines.txt", ""},
		{"unknown_script", "awk '{next}' lines.txt", awkRefusal},
		{"option", "awk --help '{print}'", awkRefusal},
		{"late_option", "awk '{print}' lines.txt --help", awkRefusal},
		{"separator", "awk -F . '{print}' lines.txt", awkRefusal},
		{"filename_assignment", "awk '{print}' label=demo lines.txt", awkRefusal},
		{"filename_pattern", "awk '{print}' *.txt", awkRefusal},
		{"indirect", "printf '%s\\n' lines.txt | xargs awk '{print}'", awkRefusal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspectionReadGrammarAssertInspection(t, env, dir, tc.command, tc.why)
		})
	}
	for _, file := range []string{"fixture.pem", "alias.txt"} {
		for _, paths := range []string{file + " lines.txt", "lines.txt " + file} {
			t.Run(paths, func(t *testing.T) {
				why := "awk " + file + ": " + file + credential
				inspectionReadGrammarAssertInspection(t, env, dir, "awk '{print}' "+paths, why)
			})
		}
	}
	if got := support.Read(t, filepath.Join(dir, "lines.txt")); got != text {
		t.Errorf("fixture contents changed: %q", got)
	}
	for path, want := range map[string][]string{dir: {"alias.txt", "fixture.pem", "lines.txt"}, state: {}} {
		entries, err := os.ReadDir(path)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if !slices.Equal(names, want) {
			t.Errorf("entries in %s: %v, want %v", path, names, want)
		}
	}
}

func inspectionReadGrammarAssertInspection(t *testing.T, env []string, dir, command, why string) {
	t.Helper()
	payload := map[string]any{"tool_name": "Bash", "cwd": dir, "tool_input": cmd(command), "permission_mode": "bypassPermissions"}
	want := support.Result{}
	if why != "" {
		want.Code = 2
		want.Stderr = "inspect-guard: " + why + "\n"
	}
	for _, call := range []struct {
		name string
		args []string
	}{
		{"inspect-guard", nil},
		{"pre-tool", []string{"--agent", "*", "inspect-guard", "safety-guard"}},
	} {
		if got := hook(t, env, call.name, call.args, payload); got != want {
			t.Errorf("%s: exit/stdout/stderr = %d/%q/%q, want %d/%q/%q", call.name, got.Code, got.Stdout, got.Stderr, want.Code, want.Stdout, want.Stderr)
		}
	}
}
