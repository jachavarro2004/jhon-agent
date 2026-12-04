package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// Only the classifier runs: every delivery line is a single opaque CLI argument.
func TestT330PRBodyProfile(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "project")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(support.Env("HOME="+home, "JHON_TELEMETRY=off"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	check := func(name, line, want string) {
		t.Run(name, func(t *testing.T) {
			r := support.Jhon(t, proj, env, "sandbox", "profile", "--project", proj, "--", line)
			if r.Code != 0 || r.Stdout != want+"\n" || r.Stderr != "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q, empty stderr", r.Code, r.Stdout, r.Stderr, want+"\n")
			}
		})
	}
	const markdown = "\"Use \\`example\\` and \\$5\""
	for _, verb := range []string{"create", "edit"} {
		prefix := "gh pr " + verb + " "
		check(verb+"/plain", prefix+"--body Notes", "unsandboxed")
		check(verb+"/single", prefix+"--body 'Use `example` and $5'", "unsandboxed")
		check(verb+"/escaped", prefix+"--body "+markdown, "unsandboxed")
		check(verb+"/attached-after-title", prefix+`--title "Example change" --body=`+markdown, "unsandboxed")
		check(verb+"/multiline", prefix+"--body \"# Notes\nUse \\`example\\` and \\$5\"", "unsandboxed")
		check(verb+"/parameter", prefix+`--body "Release $SAMPLE"`, "work")
		check(verb+"/command-substitution", prefix+`--body="$(printf sample)"`, "work")
		check(verb+"/file", prefix+"--body-file notes.md", "work")
		check(verb+"/file-override", prefix+"--body "+markdown+" --body-file=notes.md", "work")
		check(verb+"/short-file", prefix+"-F notes.md", "work")
		check(verb+"/unrelated-title", prefix+"--body Notes --title "+markdown, "work")
	}
	check("create/after-label", "gh pr create --label documentation --body "+markdown, "unsandboxed")
	check("edit/after-reviewer", "gh pr edit 42 --add-reviewer example-user --body "+markdown, "unsandboxed")
	check("create/concatenated-body", "gh pr create --body "+markdown+"' on Linux'", "unsandboxed")
	check("create/after-unrecognized-option", "gh pr create --milestone Backlog --body "+markdown, "work")
	check("create/label-with-file-override", "gh pr create --label documentation --body "+markdown+" --body-file notes.md", "work")
	check("edit/reviewer-with-short-file-option", "gh pr edit 42 --add-reviewer example-user --body "+markdown+" -F notes.md", "work")
	check("edit/selector", "gh pr edit 42 --body "+markdown, "unsandboxed")
	check("sibling/pr-comment-literal", "gh pr comment 42 --body 'Use `example` and $5'", "unsandboxed")
	check("sibling/pr-comment-escaped", "gh pr comment 42 --body "+markdown, "work")
	check("sibling/issue-create-escaped", "gh issue create --body "+markdown, "work")
	check("sibling/issue-edit-escaped", "gh issue edit 42 --body "+markdown, "work")
}
