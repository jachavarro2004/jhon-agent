package ldd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T278 (phase2-guards, v0-1-release L1763): a job runner reads the result
// of `jhon executions run` from the records JHON_EXECUTIONS_REPORT names
// (the shell's background jobs). A member's run (--repo) is recorded under
// repos.<name> of the primary's record, so its line names that entry, tab
// separated: read as the primary's own run, which a member's first run
// leaves absent, a passing run that exited 0 was told as "recorded a
// failure (0 of 0 failed)". A unit's run that selects nothing writes no
// record, so it names none.
func TestT278ExecutionsReportNamesTheEntryTheRunWrote(t *testing.T) {
	t.Parallel()
	f := workspaceFixture(t)
	abs, err := filepath.EvalSymlinks(filepath.Join(f.app, "ldd", "changes", "c"))
	if err != nil {
		t.Fatal(err)
	}
	abs = filepath.Join(abs, "execution-record.json")
	reportOf := func(dir string, args ...string) (support.Result, string) {
		t.Helper()
		report := filepath.Join(temp(t), "report")
		r := support.Jhon(t, dir, append(f.env, "JHON_EXECUTIONS_REPORT="+report), args...)
		b, err := os.ReadFile(report)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return r, string(b)
	}
	named := func(report string) (path, entry string) {
		t.Helper()
		line := strings.TrimSuffix(report, "\n")
		path, entry, _ = strings.Cut(line, "\t")
		if p, err := filepath.EvalSymlinks(path); err == nil {
			path = p
		}
		return path, entry
	}

	// The member's run, from the primary and from the member: its entry.
	for _, dir := range []string{f.app, f.lib} {
		r, report := reportOf(dir, "executions", "run", "c", "--repo", "lib")
		equal(t, r.Code, 0, r.Out())
		path, entry := named(report)
		equal(t, path, abs, report)
		equal(t, entry, "repos.lib", report)
		equal(t, strings.Count(report, "\n"), 1, report)
	}

	// A unit's run of nothing leaves the record as the last run wrote it:
	// it wrote no record, so it names none.
	r, report := reportOf(f.app, "executions", "run", "c", "--affected")
	equal(t, r.Code, 0, r.Out())
	match(t, r.Stdout, `no project selected; the record is left as the last run wrote it`)
	equal(t, report, "", "a run that wrote no record names one")

	// The primary's own run names its record as before: the path alone.
	r, report = reportOf(f.app, "executions", "run", "c")
	equal(t, r.Code, 0, r.Out())
	path, entry := named(report)
	equal(t, path, abs, report)
	equal(t, entry, "", report)
}
