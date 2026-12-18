package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

var errClaudeMarkdownChanged = errors.New("linked CLAUDE.md target changed before it could be saved")

// Check before calling the incoming renderer: older releases can open this
// path without checking its type. Do not inspect its contents here, or apply
// recovery's planned-write restrictions to a file the renderer may leave alone.
func checkClaudeMarkdownPreflight() error {
	if on, _ := settings.RuntimeOn("claude-code"); !on {
		return nil
	}
	// The renderer uses HOME, not CLAUDE_CONFIG_DIR, for this projection.
	path := filepath.Join(profiles.HomeDir(), ".claude", "CLAUDE.md")
	if _, err := statClaudeMarkdown(path); err != nil {
		// The renderer skips a genuine cycle because it cannot open it.
		// Let recovery keep its original EvalSymlinks error for that case.
		if errors.Is(err, syscall.ELOOP) && claudeMarkdownLinkCycle(path) {
			_, err = statClaudeMarkdown(path)
			if err == nil || errors.Is(err, syscall.ELOOP) {
				return nil
			}
		}
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// ELOOP can also mean a long but acyclic chain, which could lead to a
// non-regular file. Prove a cycle by finding a link still being expanded,
// rather than using either the kernel's or EvalSymlinks' hop limit as proof.
// This metadata-only walk runs only after ELOOP and fails closed on doubt.
func claudeMarkdownLinkCycle(path string) bool {
	path, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	const root = string(os.PathSeparator)
	active := make(map[string]os.FileInfo)
	budget := 255
	cycle := false
	var walk func(string, string) string
	walk = func(dir, rel string) string {
		if filepath.IsAbs(rel) {
			dir = root
		}
		parts := strings.Split(rel, root)
		for i, part := range parts {
			switch part {
			case "", ".":
				continue
			case "..":
				dir = filepath.Dir(dir)
				continue
			}
			next := filepath.Join(dir, part)
			fi, err := os.Lstat(next)
			if err != nil {
				return ""
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				if prior := active[next]; prior != nil {
					cycle = os.SameFile(prior, fi)
					return ""
				}
				if budget == 0 {
					return ""
				}
				budget--
				target, err := os.Readlink(next)
				if err != nil {
					return ""
				}
				active[next] = fi
				dir = walk(dir, target)
				delete(active, next)
				if dir == "" {
					return ""
				}
				if i < len(parts)-1 {
					// The link must reach a directory before we walk its suffix.
					if resolved, err := os.Lstat(dir); err != nil || !resolved.IsDir() {
						return ""
					}
				}
				continue
			}
			if i < len(parts)-1 && !fi.IsDir() {
				return ""
			}
			dir = next
		}
		return dir
	}
	walk(root, path)
	return cycle
}

// Stat the path the renderer opens, including symlinks in its parents and
// at the leaf. A missing or dangling file is not created by the renderer.
func statClaudeMarkdown(path string) (os.FileInfo, error) {
	fi, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("CLAUDE.md must resolve to a regular file")
	}
	return fi, nil
}

func verifyClaudeMarkdownFile(f *boundedfile.File, path string, expected os.FileInfo) (*boundedfile.File, error) {
	opened, err := f.Stat()
	if err == nil && (f.Real != path || !os.SameFile(expected, opened)) {
		err = errClaudeMarkdownChanged
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
