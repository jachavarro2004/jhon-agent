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

// cacheDir is XDG_CACHE_HOME when absolute, ~/.cache otherwise.
func cacheDir() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" || !filepath.IsAbs(cache) {
		cache = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return cache
}
