package ldd

// T315 (L212 A5): a pyproject.toml key chosen by the repository was put
// unchecked into the test command Jhon infers for a uv project,
// `uv run --extra <name> pytest`, which `jhon executions run` gives to
// `sh -c`. A key holding `;` added a command of its own. Every program the
// line could run here is a stub that only records its arguments.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// recorder is a directory of stubs, one per name, each appending its name
// and arguments to log and doing nothing else.
func recorder(t *testing.T, log string, names ...string) string {
	t.Helper()
	dir := temp(t)
	for _, n := range names {
		script := "#!/bin/sh\nprintf '%s' " + n + " >> '" + log + "'\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> '" + log + "'; done\necho >> '" + log + "'\n"
		if err := os.WriteFile(filepath.Join(dir, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestShellKeyInAnExtraNeverRuns(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"pyproject.toml":               "[project]\nname = \"a\"\n\n[project.optional-dependencies]\n\"t;touch${IFS}MARK9;:\" = [\"pytest\"]\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
		"uv.lock":                      "version = 1\n",
		"openspec/changes/c1/tasks.md": "- [ ] t\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "project")
	log := filepath.Join(temp(t), "ran.log")
	stubs := recorder(t, log, "uv", "touch", "pytest")
	env := support.Env("PATH=" + stubs + string(os.PathListSeparator) + os.Getenv("PATH"))
	run := func(args ...string) support.Result {
		t.Helper()
		return support.Jhon(t, root, env, args...)
	}
	why := `which is not a valid extra name .*; no command is inferred; set test_command_override for this project in openspec/config\.yaml`

	discovered := run("init")
	equal(t, discovered.Code, 0, discovered.Out())
	noMatch(t, discovered.Out(), `uv run --extra t;`, "init shows no such command")
	match(t, discovered.Stdout, why, "init says why there is no command")

	status := run("status", "--json")
	equal(t, status.Code, 0, status.Out())
	noMatch(t, status.Out(), `uv run --extra t;`, "status shows no such command")
	match(t, status.Stdout, `would need --extra with the name of \[project\.optional-dependencies\]`, "status says why there is no command")

	dry := run("executions", "run", "c1", "--dry-run")
	equal(t, dry.Code, 0, dry.Out())
	noMatch(t, dry.Out(), `uv run`, "the dry run shows no uv command")
	match(t, dry.Stdout, `(?m)^note\s+not run, unknown: \.$`, "the dry run says the project is not run")

	full := run("executions", "run", "c1")
	noMatch(t, full.Out(), `uv run`, "the run shows no uv command")
	ran := ""
	if b, err := os.ReadFile(log); err == nil {
		ran = string(b)
	}
	equal(t, ran, "", "no stub ran: "+strings.TrimSpace(ran))
	equal(t, exists(filepath.Join(root, "MARK9")), false, "no file was planted")
}
