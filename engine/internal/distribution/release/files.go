package release

import (
	"errors"
	"fmt"
	"io/fs"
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

// rename is os.Rename, by which replaceAll renames: a test fails one
// replacement through it.
var rename = os.Rename

// kept is what a target held before replaceAll replaced it: none (old is
// ""), a copy at old of the file it held, or what it held moved aside to old;
// replaced, once the staged entry was renamed over it.
type kept struct {
	target, old     string
	moved, replaced bool
}

// replaceAll renames each staged entry (a file stageFile or stageBytes
// wrote, or a folder on its target's filesystem; each with its target) over
// its target, in order, as one step (T233 S15). Before each rename what the
// target holds is kept beside it, at <target>.<pid>.old: a regular file as a
// copy with its mode, so the rename still replaces the target at once and a
// running program keeps the binary it started from; anything else (a folder)
// moved aside. When a rename fails, every target already replaced gets back
// what it held (one that held nothing is removed), the staged entries not
// renamed are removed, and the error is returned, with every put-back that
// failed, its target and where what it held lies. On success the kept
// copies are removed.
//
// The entry whose rename failed is in held on purpose, appended before its
// rename: a folder keep moved aside is put back that way; a regular file
// was never replaced, and putBack only removes its copy (T233 S34).
func replaceAll(staged [][2]string) error {
	held, err := replaceKeeping(staged)
	discardKept(held)
	return err
}

// replaceKeeping keeps the previous set until its caller commits or puts it
// back. A failure during replacement already restores that set.
func replaceKeeping(staged [][2]string) ([]kept, error) {
	var held []kept
	for i, s := range staged {
		k, err := keep(s[1])
		if err == nil {
			held = append(held, k)
			err = rename(s[0], s[1])
		}
		if err != nil {
			removeStaged(staged[i:])
			return nil, putBack(held, err)
		}
		held[len(held)-1].replaced = true
	}
	return held, nil
}

func discardKept(held []kept) {
	for _, k := range held {
		if k.old != "" {
			os.RemoveAll(k.old)
		}
	}
}

// keep keeps what target holds at <target>.<pid>.old, for replaceAll: a
// regular file copied with its mode, anything else moved aside; nothing for
// a target that is not there. On an error nothing is left at old.
func keep(target string) (kept, error) {
	fi, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return kept{target: target}, nil
	}
	if err != nil {
		return kept{}, err
	}
	old := fmt.Sprintf("%s.%d.old", target, os.Getpid())
	if err := os.RemoveAll(old); err != nil {
		return kept{}, err
	}
	if !fi.Mode().IsRegular() {
		return kept{target: target, old: old, moved: true}, rename(target, old)
	}
	b, err := os.ReadFile(target)
	if err == nil {
		err = os.WriteFile(old, b, fi.Mode().Perm())
	}
	if err == nil {
		err = os.Chmod(old, fi.Mode().Perm())
	}
	if err != nil {
		os.Remove(old)
		return kept{}, err
	}
	return kept{target: target, old: old}, nil
}

// putBack gives each target in held, last first, what it held, and returns
// err with every put-back that failed. A target that still holds it, never
// replaced and not moved aside, keeps it: only its copy, if any, is removed.
func putBack(held []kept, err error) error {
	for i := len(held) - 1; i >= 0; i-- {
		k := held[i]
		if !k.replaced && !k.moved {
			if k.old != "" {
				os.Remove(k.old)
			}
			continue
		}
		if k.old == "" {
			if rerr := os.RemoveAll(k.target); rerr != nil {
				err = withRecoveryError(err, fmt.Errorf("cannot remove %s, which held nothing: %w", k.target, rerr))
			}
			continue
		}
		if k.moved {
			os.RemoveAll(k.target)
		}
		if rerr := rename(k.old, k.target); rerr != nil {
			err = withRecoveryError(err, fmt.Errorf("cannot put back %s, what it held lies at %s: %w", k.target, k.old, rerr))
		}
	}
	return err
}

func withRecoveryError(original, recovery error) error {
	if original == nil {
		return recovery
	}
	return fmt.Errorf("%w; %v", original, recovery)
}

// removeStaged removes the staged entries.
func removeStaged(staged [][2]string) {
	for _, s := range staged {
		os.RemoveAll(s[0])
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
