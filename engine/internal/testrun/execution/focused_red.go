package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Only append node IDs to a direct test invocation. In particular a shell
// pipeline, wrapper, or command naming other tests is not such a runner.
var focusedRunner = regexp.MustCompile(`^(?:pytest|python3? -m pytest|uv run(?: --(?:extra|group|with) [a-zA-Z0-9_.-]+| --(?:no-project|frozen|locked|all-extras))* pytest)$`)

func FocusedRunner(command string) bool { return focusedRunner.MatchString(command) }

// FocusedOwner resolves a workspace-relative path to its deepest project,
// without applying a particular runner's test naming rules.
func FocusedOwner(id string, projects []string) string {
	file, _, _ := strings.Cut(id, "::")
	if !filepath.IsLocal(file) || filepath.Clean(file) != file || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return ""
	}
	p := owner(file, projects)
	if p == "" && slices.Contains(projects, ".") {
		p = "."
	}
	return p
}

// FocusedCase requires a changed, regular test module. Pytest itself must
// confirm the complete node ID, including parameters, before tests run.
func FocusedCase(root, p, id string, changed []string) (string, bool) {
	file, test, has := strings.Cut(id, "::")
	rel, err := filepath.Rel(p, file)
	if !has || test == "" || err != nil || !slices.Contains(OwnTests(root, p, changed), rel) {
		return "", false
	}
	// Pytest expands @argfiles even after the option terminator.
	if strings.HasPrefix(rel, "@") {
		return "", false
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	abs := filepath.Join(base, file)
	real, err := filepath.EvalSymlinks(abs)
	if err != nil || real != abs {
		return "", false
	}
	st, err := os.Stat(abs)
	return rel + "::" + test, err == nil && st.Mode().IsRegular()
}

// Compare whole node IDs, never prefixes. A class, missing case, or a
// parametrized function without its variant must not run every child.
func FocusedCollected(output string, nodes []string) bool {
	var got []string
	count := fmt.Sprintf("%d tests collected in ", len(nodes))
	if len(nodes) == 1 {
		count = "1 test collected in "
	}
	for line := range strings.SplitSeq(output, "\n") {
		if strings.Contains(line, "::") {
			got = append(got, line)
		}
	}
	slices.Sort(got)
	return slices.Equal(got, slices.Sorted(slices.Values(nodes))) && strings.HasPrefix(output[strings.LastIndex(output, "\n")+1:], count)
}

// FocusedFailures needs exit 1 (checked by the caller), pytest's final
// summary accounting for every named case, and exactly its FAILED entries.
// FailedTests also accepts ERROR and clips IDs at whitespace: neither is
// safe evidence of the requested parameter's actual test failure.
func FocusedFailures(output string, w *Watch, nodes []string) []string {
	if w.Refusal() != "" || !w.summary || w.errors != 0 || w.failed == 0 || w.passed+w.failed != len(nodes) {
		return nil
	}
	var failures []string
	header := strings.LastIndex(output, "short test summary info")
	if header == -1 {
		return nil
	}
	for line := range strings.SplitSeq(output[header:], "\n") {
		if strings.HasPrefix(line, "ERROR ") {
			return nil
		}
		value, ok := strings.CutPrefix(line, "FAILED ")
		if !ok {
			continue
		}
		match := ""
		for _, id := range nodes {
			if value == id || strings.HasPrefix(value, id+" - ") {
				if match != "" {
					return nil
				}
				match = id
			}
		}
		if match == "" || slices.Contains(failures, match) {
			return nil
		}
		// An uncaught service/driver exception is also printed as FAILED.
		// Only credit an assertion, not an arbitrary exception from the
		// test body that the environment-refusal detector did not recognize.
		reason, hasReason := strings.CutPrefix(value, match+" - ")
		assertion := strings.HasPrefix(reason, "assert ") || reason == "AssertionError" ||
			strings.HasPrefix(reason, "AssertionError: ") || strings.HasPrefix(reason, "Failed: DID NOT RAISE ")
		if !hasReason || !assertion {
			return nil
		}
		failures = append(failures, match)
	}
	if len(failures) != w.failed {
		return nil
	}
	return failures
}
