package render

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The binary sets Commands from internal/entry/cli, which this package cannot
// import; its tests read the same names from the registrations there.
func init() {
	Commands = func() []string {
		names := []string{"help", "hook"}
		files, _ := filepath.Glob(cliCommandFiles())
		for _, f := range files {
			src, _ := os.ReadFile(f)
			for _, m := range registered.FindAllSubmatch(src, -1) {
				names = append(names, string(m[1]))
			}
		}
		return names
	}
}

// cliCommandFiles is the glob of the files that register cli's commands.
func cliCommandFiles() string {
	return filepath.Join(repo, "engine", "internal", "entry", "cli", "cmd_*.go")
}

// The command names come from cli's files: a glob that finds none would
// leave only help and hook, and every command check would pass on nothing.
func TestTheCommandNamesAreReadFromCliFiles(t *testing.T) {
	if files, _ := filepath.Glob(cliCommandFiles()); len(files) == 0 {
		t.Fatalf("no file matches %s", cliCommandFiles())
	}
}

var registered = regexp.MustCompile(`register\("([a-z-]+)"`)
