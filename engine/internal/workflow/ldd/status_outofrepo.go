package ldd

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// ── out-of-repo edit targets ────────────────────────────────────────────────

var (
	urlScheme  = lazyregexp.New(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)
	fileShaped = lazyregexp.New(`[^.]\.[\w-]+$`)
)

// EditCandidate is whether a backticked token is an edit-target candidate
// (docket AC1): a token the scope guard resolves at all. It is one when it
// starts with `~`, `./`, or `../`; when it is absolute and exists on disk
// (symlinks followed); or when it is relative and has file shape, a segment
// with an extension or a first segment that exists at the repository root.
// A URL, and an absolute token that is not on disk, such as the HTTP route
// `/health`, are not. The accepted limitation: an absolute target that does
// not exist yet is not detected. exists is the seam tests replace (nil:
// project.Exists).
func EditCandidate(token, repo string, exists func(string) bool) bool {
	if exists == nil {
		exists = project.Exists
	}
	if urlScheme.MatchString(token) {
		return false
	}
	if strings.HasPrefix(token, "~") || strings.HasPrefix(token, "./") || strings.HasPrefix(token, "../") {
		return true
	}
	if strings.HasPrefix(token, "/") {
		return exists(token)
	}
	segments := slices.DeleteFunc(strings.Split(token, "/"), func(s string) bool { return s == "" })
	return slices.ContainsFunc(segments, fileShaped.MatchString) || (len(segments) > 0 && exists(filepath.Join(repo, segments[0])))
}

// OutsideRepo is whether a candidate resolves outside the repository: `~`
// is the home directory, anything else is relative to repo.
func OutsideRepo(token, repo string) bool {
	var abs string
	if strings.HasPrefix(token, "~") {
		abs = filepath.Join(project.Home(), token[1:])
	} else {
		abs = project.Resolve(repo, token)
	}
	rel, err := filepath.Rel(repo, abs)
	return err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel)
}

var taskToken = lazyregexp.New("(?i)`([^`" + jscompat.SpaceChars + "]+)`(" + jscompat.Space + `*\(read-only\))?`)

// outOfRepo are the backticked edit-target candidates in a task line that
// resolve outside the repository, reported as a note (the write guard is
// the limit). A token followed by `(read-only)` is an input, not an edit
// target.
func outOfRepo(task, repo string) []string {
	var out []string
	for _, m := range taskToken.FindAllStringSubmatch(task, -1) {
		if m[2] != "" || !EditCandidate(m[1], repo, nil) {
			continue
		}
		if OutsideRepo(m[1], repo) {
			out = append(out, m[1])
		}
	}
	return out
}
