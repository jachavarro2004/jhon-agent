package guards

// T343 (L371, L372): route-guard judged `gh pr merge --match-head-commit`
// by comparing the merged commit with every merge record on disk, one `git
// diff` each, so the merge's cost grew with the number of records until the
// watchdog refused it every time (L360). The merged commit's own record is
// now looked for first: the merge is judged with no diff, well within the
// deadline, whatever the records before it.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t343MergeDeadline is the watchdog's deadline the merge runs under, in
// milliseconds: in this repository the comparison's 150 diffs made the
// merge take 2.2 s on a loaded machine (about 14 ms each), so it was refused;
// judged without them it takes about 0.13 s.
const mergeRecordLookupMergeDeadline = "1200"

func TestAMergeWithManyRecordsIsJudgedWithoutADiff(t *testing.T) {
	t.Parallel()
	// Built before the run's own bound starts (t301Run counts from its start).
	support.Bin(t)
	home, p := realTemp(t), realTemp(t)
	support.Git(t, p, "init", "-q")
	mergeRecordLookupWrite(t, filepath.Join(p, "openspec", "config.yaml"), "schema: spec-driven\n")
	mergeRecordLookupWrite(t, filepath.Join(p, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [ ] a\n")
	mergeRecordLookupWrite(t, filepath.Join(p, "src", "a.py"), "X = 1\n")
	support.Git(t, p, "add", "-A")
	support.Git(t, p, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(support.Git(t, p, "rev-parse", "HEAD"))
	support.Git(t, p, "checkout", "-q", "-b", "feat/c")
	mergeRecordLookupWrite(t, filepath.Join(p, "src", "a.py"), "X = 2\n")
	support.Git(t, p, "commit", "-q", "-am", "c")
	head := strings.TrimSpace(support.Git(t, p, "rev-parse", "HEAD"))
	record := func(change, commit string) {
		mergeRecordLookupWrite(t, filepath.Join(p, ".git", "jhon", "changes", change, "delivery.json"), fmt.Sprintf(`{"action":"merge","head_commit":%q}`, commit))
	}
	for i := range 150 {
		record(fmt.Sprintf("c%03d", i), base)
	}
	// The merged commit's own check, read last.
	record("zz-checked", head)

	// A git on PATH that logs each run's arguments.
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH")
	}
	bin := realTemp(t)
	log := filepath.Join(bin, "git.log")
	mergeRecordLookupWrite(t, filepath.Join(bin, "git"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+log+"'\nexec '"+real+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := gatingDeadlineEnv(t, home, "JHON_ROOT="+support.Root(), "JHON_HOOK_DEADLINE_MS="+mergeRecordLookupMergeDeadline, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r, took, hung := gatingDeadlineRun(t, env, bashPayload(t, p, "gh pr merge 12 --squash --match-head-commit "+head, nil), "route-guard", "--agent", "*")
	if hung || r.Code != 0 || r.Stderr != "" || r.Stdout != "" {
		t.Fatalf("exit %d in %v, hung %v, stdout %q, stderr %q; want the merge allowed silently", r.Code, took, hung, r.Stdout, r.Stderr)
	}
	b, _ := os.ReadFile(log)
	diffs := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(" "+l+" ", " diff ") {
			diffs++
		}
	}
	if diffs != 0 {
		t.Errorf("%d git diff run for the merge; want none: the merged commit's own record covers it", diffs)
	}
}

func mergeRecordLookupWrite(t *testing.T, path, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
