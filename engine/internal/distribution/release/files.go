package release

import (
	"fmt"
	"os"
	"path/filepath"
)

// stageFile copies src into a file beside dst and returns its path, for the
// caller to rename over dst (so a running program keeps the binary it
// started from) or remove. On an error nothing is left beside dst.
func stageFile(src, dst string, mode os.FileMode) (string, error) {
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	return stageBytes(b, dst, mode)
}

// stageBytes is stageFile of the bytes b.
func stageBytes(b []byte, dst string, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", dst, os.Getpid())
	if err := os.WriteFile(tmp, b, mode); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// renameStaged renames each staged file (stageFile's, with its target) over
// its target, in order; on an error the ones not yet renamed are removed.
func renameStaged(staged [][2]string) error {
	for i, s := range staged {
		if err := os.Rename(s[0], s[1]); err != nil {
			removeStaged(staged[i:])
			return err
		}
	}
	return nil
}

// removeStaged removes the staged files.
func removeStaged(staged [][2]string) {
	for _, s := range staged {
		os.Remove(s[0])
	}
}

// cacheDir is XDG_CACHE_HOME when absolute, ~/.cache otherwise.
func cacheDir() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" || !filepath.IsAbs(cache) {
		cache = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return cache
}
