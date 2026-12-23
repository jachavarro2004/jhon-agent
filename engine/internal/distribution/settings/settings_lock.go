package settings

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

const lockPrefix = ".jhon-settings-"

// ErrBusy reports contention on a coordination file.
var ErrBusy = errors.New("settings are busy with another change or rollback; retry")

// LockFile acquires a stable, caller-named coordination file without waiting.
// The file remains in place after the returned function releases the lock.
func LockFile(path string) (func(), error) {
	return takeSettingsLock(path, true)
}

// LockExistingFile uses the same lock and file validation without creating
// coordination metadata. An absent file returns a no-op unlock.
func LockExistingFile(path string) (func(), error) {
	unlock, err := takeSettingsLock(path, false)
	if errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	}
	return unlock, err
}

// SettingsLock holds the named entry (which editors atomically replace) and
// each final-component symlink target (which editors read). Directory aliases
// share the same lock files. Close only after publishing or restoring.
//
// Lock files are never removed, including after contention. An absent settings
// directory uses the nearest existing parent, without creating the directory;
// future callers still check ancestor locks after that directory appears.
type SettingsLock struct {
	path, entry string
	null        bool
	release     []func()
}

func (l *SettingsLock) Close() {
	for i := len(l.release) - 1; i >= 0; i-- {
		l.release[i]()
	}
	l.release = nil
}

// Setup's staged copy belongs to one synchronous callback and is never the
// shared settings resource. Don't create shared locks in its private directory.
var privateSettings sync.Map

// Lock coordinates Jhon writers and rollback, without requiring an install.
func Lock(path string) (*SettingsLock, error) {
	return lockSettings(path, nil)
}

// LockForRead normally coordinates like Lock. A reader that can establish
// safety independently of the settings contents may use existing locks only
// if the resource is hard-linked or its directory cannot host a new lock.
// This policy never bypasses an existing lock or any lock failure.
func LockForRead(path string, safeWithoutLock func() bool) (*SettingsLock, error) {
	return lockSettings(path, safeWithoutLock)
}

func lockSettings(path string, safeWithoutLock func() bool) (*SettingsLock, error) {
	l := &SettingsLock{path: path, entry: path}
	if _, private := privateSettings.Load(path); private {
		return l, nil
	}
	resources, err := settingsResources(path)
	if err != nil {
		return nil, fmt.Errorf("cannot lock settings %s: %w", path, err)
	}
	l.entry = resources[0]
	target := resources[len(resources)-1]
	info, err := os.Stat(target)
	if err == nil && info.Mode()&os.ModeCharDevice != 0 {
		if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, null) {
			l.null = true
			return l, nil
		}
	}
	existingOnly := safeWithoutLock != nil && lockConstrained(resources, info) && safeWithoutLock()
	if err := l.acquire(resources, existingOnly); err != nil {
		l.Close()
		if errors.Is(err, ErrBusy) {
			return nil, err
		}
		return nil, fmt.Errorf("cannot lock settings %s: %w", path, err)
	}
	return l, nil
}

func lockConstrained(resources []string, target os.FileInfo) bool {
	if target != nil && target.Mode().IsRegular() && multiplyLinked(target) {
		return true
	}
	for _, resource := range resources {
		err := writableSettingsParent(resource)
		if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) {
			return true
		}
	}
	return false
}

func (l *SettingsLock) acquire(resources []string, existingOnly bool) error {
	held := map[string]bool{}
	for _, resource := range resources {
		candidates, err := settingsLockNames(resource)
		if err != nil {
			return err
		}
		found := false
		for _, candidate := range candidates {
			if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			if err := l.take(candidate, false, held); err != nil {
				return err
			}
			found = true
		}
		if !found && !existingOnly {
			if err := l.take(candidates[0], true, held); err != nil {
				return err
			}
		}
	}
	// Another caller may have scanned immediately before we created an
	// anchor (for example while the destination's parent was being made).
	// Never enter with an unheld candidate; both callers check after taking.
	current, err := settingsResources(l.path)
	if err != nil || !slices.Equal(resources, current) {
		return errSettingsChanged
	}
	for _, resource := range resources {
		candidates, err := settingsLockNames(resource)
		if err != nil {
			return err
		}
		for _, candidate := range candidates {
			if held[candidate] {
				continue
			}
			if _, err := os.Lstat(candidate); !errors.Is(err, os.ErrNotExist) {
				if err != nil {
					return err
				}
				return ErrBusy
			}
		}
	}
	// Hard-link names cannot remain aliases after atomic replacement.
	// Refuse ambiguous resources rather than locking just one of the names.
	info, err := os.Lstat(resources[len(resources)-1])
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !existingOnly && info != nil && info.Mode().IsRegular() && multiplyLinked(info) {
		return errors.New("settings file has multiple hard links")
	}
	return nil
}

func (l *SettingsLock) take(path string, create bool, held map[string]bool) error {
	if held[path] {
		return nil
	}
	unlock, err := takeSettingsLock(path, create)
	if err != nil {
		return err
	}
	l.release = append(l.release, unlock)
	held[path] = true
	return nil
}

// settingsLockNames puts the deepest existing directory first. The relative
// path is hashed both to bound the filename and to keep resources distinct.
func settingsLockNames(resource string) ([]string, error) {
	var candidates []string
	for dir := filepath.Dir(resource); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err == nil && info.IsDir() {
			rel, err := filepath.Rel(dir, resource)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, filepath.Join(dir, fmt.Sprintf("%s%x.lock", lockPrefix, sha256.Sum256([]byte(rel)))))
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		} else if info != nil {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
		if filepath.Dir(dir) == dir {
			return candidates, nil
		}
	}
}

// settingsResources resolves directory symlinks and walks the final symlink
// chain, retaining the entry names even when the last target is missing.
func settingsResources(path string) ([]string, error) {
	var resources []string
	for range 40 {
		dir, name := filepath.Split(path)
		if name == "" || name == "." || name == ".." || strings.HasPrefix(name, lockPrefix) && strings.HasSuffix(name, ".lock") {
			return nil, fmt.Errorf("not a settings file: %s", path)
		}
		parent, err := resolveSettingsDir(dir)
		if err != nil {
			return nil, err
		}
		entry := filepath.Join(parent, name)
		if slices.Contains(resources, entry) {
			break
		}
		resources = append(resources, entry)
		next, err := os.Readlink(entry)
		if err != nil {
			info, statErr := os.Lstat(entry)
			if errors.Is(statErr, os.ErrNotExist) || statErr == nil && info.Mode()&os.ModeSymlink == 0 {
				return resources, nil
			}
			return nil, err
		}
		path = next
		if !filepath.IsAbs(path) {
			path = parent + string(filepath.Separator) + path
		}
	}
	return nil, errors.New("too many settings symlinks")
}

func resolveSettingsDir(path string) (string, error) {
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		path = cwd + string(filepath.Separator) + path
	}
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	dir, name := filepath.Split(strings.TrimRightFunc(path, func(r rune) bool {
		return r < 128 && os.IsPathSeparator(byte(r))
	}))
	parent, err := resolveSettingsDir(dir)
	if err != nil {
		return "", err
	}
	entry := filepath.Join(parent, name)
	// Do not treat an unresolved directory symlink as a missing directory.
	if info, err := os.Lstat(entry); err == nil && !info.IsDir() {
		return "", fmt.Errorf("%s is not a resolved directory", entry)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return entry, nil
}

func (l *SettingsLock) requireReadable() error {
	if l.null {
		return nil
	}
	if info, err := os.Stat(l.entry); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s: settings path is not a regular file", l.path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RequireWritable checks the destination before making backups or changing
// installation state. Ordinary reads and the /dev/null probe do not call it.
func (l *SettingsLock) RequireWritable() error {
	if l.null {
		return &os.PathError{Op: "write settings", Path: l.path, Err: os.ErrPermission}
	}
	if info, err := os.Stat(l.entry); err == nil {
		if !info.Mode().IsRegular() {
			return &os.PathError{Op: "write settings", Path: l.path, Err: os.ErrPermission}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writableSettingsParent(l.entry); err != nil {
		return &os.PathError{Op: "write settings", Path: l.path, Err: err}
	}
	return nil
}

// Atomic replacement changes the directory entry, not the old file's bytes.
func writableSettingsParent(entry string) error {
	for dir := filepath.Dir(entry); ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir); err == nil {
			return settingsDirectoryWritable(dir)
		} else if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			return err
		}
	}
}
