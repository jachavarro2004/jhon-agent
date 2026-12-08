package executions

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T318 second look (verifier, /var/tmp/t318v/r2 states s03, s08): A1 reads
// `--affected <label>` by the default ref's full name, and the worker's log
// says messages keep the short label; the no-merge-base error did not: on
// 4b88d43 "the base 'main' has no merge base with HEAD", on the candidate
// "the base 'refs/heads/main' has no merge base with HEAD".
func TestVerifyAffectedLabelKeepsItsWords(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true")
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "--orphan", "pages")
	support.Git(t, root, "commit", "-q", "-m", "pages")
	r := lddtest.JhonGit(t, root, "executions", "run", "--affected", "main")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Match(t, r.Stderr, `the base 'main' has no merge base with HEAD; nothing was run or written`)
}
