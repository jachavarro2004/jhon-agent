//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// hostileNamesRoot is a new folder for hostile names, with its real path.
func hostileNamesRoot(t *testing.T) string {
	t.Helper()
	return evalDir(t, t.TempDir())
}

// T308: doctor's command for a planted file (L149 A5) takes the file's
// path, the repository's top and the branch from the repository a
// sandboxed command can write; typed in fish, bash, zsh or sh, each runs
// rm, git or printf on exactly those values and nothing else.
func TestDoctorsFixForAPlantedFileIsLiteralInEveryShell(t *testing.T) {
	root := hostileNamesRoot(t)
	for i, n := range shells.Hostile {
		top := filepath.Join(root, "p"+string(rune('a'+i)), n)
		gitDir := filepath.Join(top, ".git")
		if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads"), 0o755); err != nil {
			t.Fatal(err)
		}
		// The only branch, so HEAD's fix names it.
		if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		for file, end := range map[string]string{
			"HEAD":   " (git finds no repository without a HEAD)",
			"config": " (it writes a default config",
			"index":  " (it rebuilds the index from HEAD",
			"ORIG":   "",
		} {
			p := filepath.Join(gitDir, file)
			fix := plantedFix(p)
			line := fix
			if end != "" {
				line = shells.Cut(t, fix, "rm ", end)
			}
			want := [][]string{{"rm", p}}
			switch file {
			case "config":
				want = append(want, []string{"git", "-C", top, "init", "-q"})
			case "index":
				want = append(want, []string{"git", "-C", top, "reset", "-q"})
			}
			_ = os.Remove(p)
			shells.Literal(t, line, want, shells.Options{Stubs: []string{"rm", "git"}, Watch: []string{root}})
			if file == "HEAD" {
				if b, err := os.ReadFile(p); err != nil || string(b) != "ref: refs/heads/"+n+"\n" {
					t.Errorf("typing %q wrote %q into HEAD (%v), not the branch %q", line, b, err, n)
				}
			}
		}
	}
}

// T308: doctor's find for a stalled git read names the repository's top;
// typed in each shell it is one find over exactly that folder.
func TestDoctorsFindIsLiteralInEveryShell(t *testing.T) {
	root := hostileNamesRoot(t)
	for i, n := range shells.Hostile {
		dir := filepath.Join(root, "f"+string(rune('a'+i)), n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		shells.Literal(t, findPlanted(dir),
			[][]string{{"find", dir, "(", "-type", "p", "-o", "-type", "s", "-o", "-type", "b", "-o", "-type", "c", ")", "-print"}},
			shells.Options{Stubs: []string{"find"}, Watch: []string{root}})
	}
}

// T308: doctor's rm of a stale git lock names a path under the repository's
// git folder; typed in each shell it removes exactly that file.
func TestDoctorsStaleLockRmIsLiteralInEveryShell(t *testing.T) {
	root := hostileNamesRoot(t)
	old := time.Now().Add(-time.Hour)
	for i, n := range shells.Hostile {
		top := filepath.Join(root, "l"+string(rune('a'+i)), n)
		if out, err := exec.Command("git", "init", "-q", top).CombinedOutput(); err != nil {
			t.Fatalf("git init %q: %v %s", top, err, out)
		}
		lock := filepath.Join(top, ".git", "index.lock")
		if err := os.WriteFile(lock, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(lock, old, old); err != nil {
			t.Fatal(err)
		}
		got := staleLocks(top, time.Now())
		if len(got) != 1 {
			t.Fatalf("%q: staleLocks = %q, want one line", n, got)
		}
		_, line, ok := strings.Cut(got[0], "; close whatever runs git there, then: ")
		if !ok {
			t.Fatalf("no rm in %q", got[0])
		}
		shells.Literal(t, line, [][]string{{"rm", lock}}, shells.Options{Stubs: []string{"rm"}, Watch: []string{root}})
	}
}

// T308: `jhon executions run <change> --repo <member>` for a member that
// has not joined names the primary's path in the join the owner runs.
func TestTheRepoRunsJoinLineIsLiteralInEveryShell(t *testing.T) {
	base := hostileNamesRoot(t)
	src, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_ROOT", src)
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("JHON_SETTINGS", filepath.Join(base, "settings.toml"))
	for i, n := range shells.Hostile {
		dir := filepath.Join(base, "w"+string(rune('a'+i)), n)
		app, web := filepath.Join(dir, "app"), filepath.Join(dir, "web")
		for _, r := range []string{app, web} {
			if out, err := exec.Command("git", "init", "-q", r).CombinedOutput(); err != nil {
				t.Fatalf("git init %q: %v %s", r, err, out)
			}
		}
		if err := os.MkdirAll(filepath.Join(app, "openspec"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(app, "openspec", "config.yaml"), []byte("workspace:\n  web: ../web\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := captureAll(t, []string{"executions", "run", "add-login", "--repo", "web", "--root", app})
		if code != 2 {
			t.Fatalf("%q: exit %d, stderr %q", n, code, stderr)
		}
		shells.Literal(t, shells.Cut(t, stderr, "jhon workspace join ", "` in it"), [][]string{{"jhon", "workspace", "join", app}},
			shells.Options{Stubs: []string{"jhon"}, Watch: []string{base}})
	}
}

// A1 of the T308 round: a planted file whose path holds a carriage return
// gets no command line (it would draw the rest over it); the fix names
// the path in words, escaped.
func TestDoctorGivesNoLineForAPathThatCannotBeTypedSafely(t *testing.T) {
	for _, n := range shells.Untypable {
		for _, p := range []string{"/home/owner/" + n + "/.git/config", "/home/owner/" + n + "/x"} {
			fix := plantedFix(p)
			if strings.Contains(fix, n) || !strings.Contains(fix, typed.Untypable(p)) {
				t.Errorf("plantedFix(%q) = %q", p, fix)
			}
		}
		if got := findPlanted("/nonexistent/t308/" + n); strings.Contains(got, n) || !strings.Contains(got, typed.Untypable("/nonexistent/t308/"+n)) {
			t.Errorf("findPlanted = %q", got)
		}
	}
}

// T308 PRESERVE: for an ordinary path doctor prints its commands as it did.
func TestDoctorsLinesForAnOrdinaryPathAreUnchanged(t *testing.T) {
	p := "/home/owner/proj/.git/config"
	if got, want := plantedFix(p), "rm /home/owner/proj/.git/config && git -C /home/owner/proj init -q (it writes a default config and keeps everything else; add the remotes back with `git remote add`)"; got != want {
		t.Errorf("plantedFix = %q\nwant %q", got, want)
	}
	if got, want := findPlanted("/nonexistent/t308/proj"), `find /nonexistent/t308/proj \( -type p -o -type s -o -type b -o -type c \) -print`; got != want {
		t.Errorf("findPlanted = %q\nwant %q", got, want)
	}
}

// T308 verifier probe: `jhon executions forget <project>`, which the
// executions notes tell the owner to run (mostlyFailedNote, unheldWhy),
// names a project folder the repository chooses; typed in fish, bash, zsh
// or sh, it must run jhon on exactly that folder and nothing else.

func TestExecutionsForgetLineIsLiteralInEveryShell(t *testing.T) {
	t.Setenv("JHON_ROOT", repoRoot(t))
	for _, n := range []string{"semi;touch MARK4", "a&&touch MARK5", "$HOME$(touch MARK1)", "sp ace"} {
		root := hostileNamesRoot(t)
		dir := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname = \"x\"\n\n[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tests", "test_x.py"), []byte("def test_x():\n    assert True\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		resolved, err := discover.ProjectsFor(root)
		if err != nil {
			t.Fatal(err)
		}
		p := ""
		for _, rp := range resolved.Projects {
			if rp.Path == n || filepath.Base(rp.Path) == n {
				p = rp.Path
			}
		}
		if p == "" {
			t.Fatalf("discovery did not find the project in %q: %+v", n, resolved.Projects)
		}
		for name, msg := range map[string]string{
			"mostlyFailedNote": mostlyFailedNote(p, execution.Reach{}),
			"unheldWhy":        unheldWhy(p, execution.Unheld{}),
		} {
			line := shells.Cut(t, msg, "jhon executions forget ", "`")
			t.Logf("%s prints %q", name, line)
			shells.Literal(t, line, [][]string{{"jhon", "executions", "forget", p}}, shells.Options{Stubs: []string{"jhon"}, Dir: root})
		}
	}
}

// T317 (L219): the dry run's `sh -c <command>`, typed in fish, bash, zsh or
// sh in the project's folder, runs sh with exactly the command Jhon runs
// (execution.RunOne: `sh -c <command>`), whatever quote, backslash, `$(…)`
// or `;` the command holds, and nothing else.
func TestTheDryRunsLineRunsWhatJhonRuns(t *testing.T) {
	commands := append([]string{
		"go test ./...",
		"! gofmt -l . | grep .",
		"echo 'it''s' \"$HOME\" \\; done",
		`pytest -k 'not slow' tests\ dir`,
		"npm test -- --grep 'a|b'",
	}, shells.Hostile...)
	for _, c := range commands {
		shells.Literal(t, dryRunLine(c), [][]string{{"sh", "-c", c}}, shells.Options{Stubs: []string{"sh"}})
	}
}

// T317: a command with neither a quote nor a backslash shows as it did,
// `sh -c '<command>'`; one holding a control or format character gets no
// line, only words that name it escaped.
func TestTheDryRunsLineOfAnOrdinaryCommandIsUnchanged(t *testing.T) {
	for _, c := range []string{"go test ./...", "! gofmt -l . | grep .", "uv run --extra dev pytest", "npm test", "ñ 日本 🙂"} {
		if got, want := dryRunLine(c), "sh -c '"+c+"'"; got != want {
			t.Errorf("dryRunLine(%q) = %q, want %q", c, got, want)
		}
	}
	for _, c := range shells.Untypable {
		got := dryRunLine(c)
		if strings.HasPrefix(got, "sh -c") || got != typed.Untypable(c) {
			t.Errorf("dryRunLine(%q) = %q, want no line but %q", c, got, typed.Untypable(c))
		}
	}
}
