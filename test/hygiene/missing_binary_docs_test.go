package hygiene

// T301 verifier (B2): with onFailure "block" a missing release binary
// blocks every Claude Code tool call. The docs and the CHANGELOG say
// `jhon sync` puts it back, but the plugin's hooks run
// <share>/current/build/jhon and the `jhon` on PATH (~/.local/bin/jhon) is a
// link to that same file (render linkCli): with it missing, `jhon sync`
// cannot run. The fix named must be one that runs without that binary
// (install.sh, or a build from the source checkout).

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTheMissingBinaryFixInTheDocsRunsWithoutIt(t *testing.T) {
	root := filepath.Join("..", "..")
	space := regexp.MustCompile(`\s+`)
	for _, f := range []string{"docs/safety-guard.md", "CHANGELOG.md"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		text := space.ReplaceAllString(string(b), " ")
		i := strings.Index(text, "missing jhon binary")
		if i < 0 {
			continue
		}
		end := min(len(text), i+400)
		s := text[i:end]
		if strings.Contains(s, "jhon sync") && !strings.Contains(s, "install.sh") && !strings.Contains(s, "go build") && !strings.Contains(s, "go run") {
			t.Errorf("%s: the fix for a missing jhon binary is `jhon sync`, which is that binary: %q", f, s)
		}
	}
}
