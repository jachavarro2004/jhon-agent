package lddtest

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// EvidenceNote is the note a run accepted for its committed tree carries.
const EvidenceNote = `^the last test run tested this tree before its commit`

const (
	SmallBranch = "feat/small-fix"
	SmallChange = "feat-small-fix"
	SmallRecord = ".git/jhon/changes/" + SmallChange + "/execution-record.json"
)

// SmallRepo is a committed root with project `a`, whose tests fail while
// `red` is in the root, on branch feat/small-fix with a code change and no
// folder under openspec/changes/.
func SmallRepo(t *testing.T) string {
	t.Helper()
	root := support.GitRepo(t, Temp(t))
	support.Write(t, root, map[string]string{
		"a/go.mod": "module example.com/a\n",
		"a/a.go":   "package a\n",
		"openspec/config.yaml": "test_command_override:\n  a: \"test ! -f ../red\"\n" +
			"lint_command_override:\n  a: \"true\"\nformat_command_override:\n  a: \"true\"\n",
	})
	Commit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", SmallBranch)
	support.Write(t, root, map[string]string{"a/b.go": "package a\n\nvar B = 1\n", "a/b_test.go": "package a\n"})
	return root
}

func JhonGit(t *testing.T, dir string, args ...string) support.Result {
	t.Helper()
	return support.Jhon(t, dir, support.Env(), args...)
}

func StatusJSON(t *testing.T, dir string, args ...string) map[string]any {
	t.Helper()
	return Object(t, JhonGit(t, dir, append(append([]string{"status"}, args...), "--json")...).Stdout)
}
