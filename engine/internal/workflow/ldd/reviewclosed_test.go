package ldd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A finding's stable key (T350 R3): identical lines of one file are told
// apart by their occurrence; a closed key never drops a severe finding.

const twoReturns = "package a\n\nfunc A() error {\n\tif err := f(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc B() error {\n\tif err := f(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n"

// keyRepo is a repository whose one commit holds files, and that commit.
func keyRepo(t *testing.T, files map[string]string) (top, commit string) {
	t.Helper()
	top = gitRepoT(t)
	for p, s := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(top, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, top, "add", "-A")
	gitT(t, top, "commit", "-q", "-m", "c")
	head, _ := gitReads(nil).git(top, "rev-parse", "HEAD")
	return top, strings.TrimSpace(head)
}

func closedOn(top, commit, location string) string {
	return "# Prism review: c1\n\nreviewed: " + commit + "\n\n## Closed\n\n- " + FindingKey(top, commit, location) + " [safety-1] WARNING " + location + " (accepted): x | claim: y\n"
}

func TestFindingKeyTellsIdenticalLinesApart(t *testing.T) {
	top, c := keyRepo(t, map[string]string{"a.go": twoReturns})
	for _, pair := range [][2]string{{"a.go:4", "a.go:11"}, {"a.go:5", "a.go:12"}, {"a.go:6", "a.go:13"}, {"a.go:4-5", "a.go:11-12"}} {
		if FindingKey(top, c, pair[0]) == FindingKey(top, c, pair[1]) {
			t.Errorf("%s and %s, identical lines, share a key", pair[0], pair[1])
		}
	}
	if FindingKey(top, c, "a.go:12") != FindingKey(top, "", "a.go:12") {
		t.Error("the same tree's bytes give another key")
	}
	// A warning closed on A's `return err` drops no new warning on B's.
	r := Reduction{Information: []Finding{{ID: "s-1", Severity: "WARNING", Location: "a.go:12"}}}
	if n := DropClosed(top, c, &r, closedOn(top, c, "a.go:5")); n != 0 || len(r.Information) != 1 {
		t.Errorf("a warning on another identical line is dropped: %d", n)
	}
	// An identical line added above changes the occurrence: the finding comes back.
	k := FindingKey(top, c, "a.go:12")
	if err := os.WriteFile(filepath.Join(top, "a.go"), []byte(strings.Replace(twoReturns, "func A", "func Z() error {\n\tif err := f(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc A", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if FindingKey(top, "", "a.go:18") == k {
		t.Error("an identical line added above keeps the key")
	}
}

func TestDropClosedNeverDropsASevereFollowUp(t *testing.T) {
	top, c := keyRepo(t, map[string]string{"src/app.py": "def total(xs):\n    return sum(xs)\n"})
	prior := closedOn(top, c, "src/app.py:2")
	for _, sev := range []string{"CRITICAL", "BLOCKER"} {
		r := Reduction{FollowUps: []Finding{{ID: "s-1", Severity: sev, Location: "src/app.py:2", CausalDisposition: "pre_existing"}},
			Information: []Finding{{ID: "s-2", Severity: "WARNING", Location: "src/app.py:2"}}}
		if n := DropClosed(top, c, &r, prior); n != 1 || len(r.FollowUps) != 1 || len(r.Information) != 0 {
			t.Errorf("%s follow-up: dropped %d, left %v %v", sev, n, r.FollowUps, r.Information)
		}
	}
}
