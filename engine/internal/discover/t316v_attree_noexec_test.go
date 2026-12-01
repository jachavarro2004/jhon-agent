package discover

// T316 verifier (adversarial round): the tree ProjectsAtCommit materializes
// has no .git, so a base whose root holds HEAD, refs/, objects/ and a config
// is an implicit bare repository to the git that discovery runs there
// (vcs.State: rev-parse --is-inside-work-tree, rev-parse HEAD^{commit}). With
// core.worktree, a partial-clone promisor and remote.<name>.uploadpack, that
// rev-parse lazily fetches and runs the uploadpack program: repository
// content executed by a full run. Nothing from the materialized tree may run.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestT316VMaterializedBaseRunsNothing(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "RAN")
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	files := map[string]string{
		"HEAD":            "ref: refs/heads/main\n",
		"refs/heads/main": strings.Repeat("1", 40) + "\n",
		"objects/info/x":  "",
		"config": "[core]\n\trepositoryformatversion = 1\n\tbare = false\n\tworktree = .\n[extensions]\n\tpartialClone = origin\n" +
			"[remote \"origin\"]\n\turl = " + filepath.Join(root, "nowhere") + "\n\tpromisor = true\n\tuploadpack = touch '" + marker + "'; false\n",
		"docs/index.md": "# Docs\n",
	}
	for p, s := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "base")
	if _, err := ProjectsAtCommit(root, git("rev-parse", "HEAD")); err != nil {
		t.Logf("ProjectsAtCommit: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program named by the base tree's own git config ran while its tree was discovered")
	}
}
