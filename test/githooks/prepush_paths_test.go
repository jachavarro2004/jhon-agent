package githooks

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// The pre-push hook runs the guards' comparison when a push changes one of
// the paths after `--` in its `git diff --name-only` filter. A path that no
// longer exists only stops the comparison from running, with no error: each
// must be a folder of this repository.
func TestThePrePushComparisonFilterNamesExistingFolders(t *testing.T) {
	hook, err := os.ReadFile(filepath.Join(support.Root(), "tools", "git-hooks", "pre-push"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`git diff --name-only "\$tagc" "\$main" -- ([^)"]+)\)`).FindSubmatch(hook)
	if m == nil {
		t.Fatal("tools/git-hooks/pre-push has no `git diff --name-only \"$tagc\" \"$main\" -- <paths>` filter")
	}
	paths := strings.Fields(string(m[1]))
	if len(paths) == 0 {
		t.Fatal("the filter names no path")
	}
	for _, p := range paths {
		if st, err := os.Stat(filepath.Join(support.Root(), p)); err != nil || !st.IsDir() {
			t.Errorf("the filter names %s, which is not a folder of this repository", p)
		}
	}
}
