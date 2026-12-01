//go:build !windows

package release

// T308 verifier probe: publishURL's refusal tells the owner to run
// `git config --unset <key>` for a url.<base>.insteadOf key from the
// repository's own configuration, which the refusal itself says may be a
// sandboxed command's. Typed in fish, bash, zsh or sh, it must run git on
// exactly that key and nothing else.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

func TestT308vPublishUnsetLineIsLiteralInEveryShell(t *testing.T) {
	src := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", src).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	cfg := filepath.Join(src, ".git", "config")
	b, _ := os.ReadFile(cfg)
	b = append(b, []byte("[remote \"origin\"]\n\turl = https://example.invalid/o/r.git\n[url \"x;touch${IFS}MARK1;:\"]\n\tpushInsteadOf = https://\n")...)
	if err := os.WriteFile(cfg, b, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, refused := publishURL(src, "origin")
	t.Logf("refusal: %q", refused)
	line := shells.Cut(t, refused, "git config --unset ", ")")
	// The key as git config names it (section and variable lower-cased,
	// the subsection as written), not as the line quotes it.
	key := "url.x;touch${IFS}MARK1;:.pushinsteadof"
	if !strings.HasPrefix(line, "git config --unset ") {
		t.Fatalf("no unset line in %q", refused)
	}
	shells.Literal(t, line, [][]string{{"git", "config", "--unset", key}}, shells.Options{Stubs: []string{"git"}})
}
