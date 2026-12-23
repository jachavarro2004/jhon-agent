package settings

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// SetupEdit retains only the settings that a setup attempt published. It
// never restores runtime projections or release files. The caller must Close
// it even if EditForSetup returned both a receipt and an error.
type SetupEdit struct {
	path, dir, name string
	root            *os.Root
	lock            *SettingsLock
	before, after   settingsSnapshot
}

type settingsSnapshot struct {
	file *os.File // pins the identity while we might need to compare it
	info os.FileInfo
	text string
	link string // literal destination for an original settings symlink
}

func (s settingsSnapshot) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
}

// EditForSetup runs the ordinary settings editors on a private copy. A
// rejected edit (even late in a sequence) never publishes partial settings.
func EditForSetup(path string, edit func(string) error) (*SetupEdit, error) {
	// Split without cleaning: a symlink before .. changes its meaning.
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil, &os.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
	} else if name == "" || name == "." || name == ".." {
		// A trailing separator can hide a regular file from Windows Stat.
		if runtime.GOOS == "windows" && name == "" {
			if entry, statErr := os.Stat(filepath.Clean(path)); statErr == nil && !entry.IsDir() {
				return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
			}
		}
		if errors.Is(err, syscall.ENOTDIR) {
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ENOENT}
	}
	// Win32 resolves .. before traversing reparse points. Use that same
	// parent for the rooted operations and the staging path.
	if runtime.GOOS == "windows" {
		dir = filepath.Clean(dir)
	}
	lock, err := Lock(path)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			lock.Close()
		}
	}()
	if err := lock.RequireWritable(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	r := &SetupEdit{path: path, dir: dir, name: name, root: root, lock: lock}
	r.before, err = r.read(r.name)
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("cannot capture settings %s: %w", path, err)
	}
	defer r.before.close()
	source := r.before
	if source.link != "" {
		source, err = r.readLinkSource(source.link)
		if err != nil {
			r.Close()
			return nil, fmt.Errorf("cannot read settings %s: %w", path, err)
		}
		defer source.close()
	}
	err = r.stage(func(staged, relative string) error {
		if source.info != nil {
			if err := writeAtomic(staged, source.text); err != nil {
				return err
			}
		}
		privateSettings.Store(staged, struct{}{})
		defer privateSettings.Delete(staged)
		if err := edit(staged); err != nil {
			return err
		}
		after, err := r.read(relative)
		if err != nil {
			return err
		}
		if after.file == nil {
			return errors.New("no regular settings file was prepared")
		}
		if source.info != nil {
			mode := settingsMode(source.info)
			if r.before.link != "" {
				mode = mode.Perm() // match the ordinary settings editor replacing a symlink
			}
			if err := after.file.Chmod(mode); err != nil {
				after.close()
				return err
			}
			after.info, err = after.file.Stat()
			if err != nil {
				after.close()
				return err
			}
		}
		if err := r.publish(relative, r.before); err != nil {
			after.close()
			return err
		}
		r.after = after
		return nil
	})
	if r.after.info == nil {
		r.Close()
		return nil, err
	}
	keep = true
	return r, err
}

// Restore restores the prior bytes and mode, literal symlink or absence, but only while
// the settings still match the file this attempt published.
func (r *SetupEdit) Restore() error {
	var err error
	if r.before.info == nil {
		if err = r.check(r.after); err == nil {
			err = r.root.Remove(r.name)
		}
	} else {
		err = r.stage(func(staged, relative string) error {
			if r.before.link != "" {
				if err := r.root.Symlink(r.before.link, relative); err != nil {
					return err
				}
			} else {
				if err := writeAtomic(staged, r.before.text); err != nil {
					return err
				}
				if err := r.root.Chmod(relative, settingsMode(r.before.info)); err != nil {
					return err
				}
			}
			return r.publish(relative, r.after)
		})
	}
	if err != nil {
		return fmt.Errorf("cannot restore settings %s: %w", r.path, err)
	}
	return nil
}

func (r *SetupEdit) Close() {
	r.after.close()
	_ = r.root.Close()
	r.lock.Close()
}

func (r *SetupEdit) read(name string) (settingsSnapshot, error) {
	info, err := r.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return settingsSnapshot{}, nil
	}
	if err != nil {
		return settingsSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := r.root.Readlink(name)
		if err != nil {
			return settingsSnapshot{}, err
		}
		now, err := r.root.Lstat(name)
		if err != nil || !os.SameFile(info, now) {
			return settingsSnapshot{}, errSettingsChanged
		}
		return settingsSnapshot{info: info, link: link}, nil
	}
	return readRegularSettings(info, func(flags int) (*os.File, error) {
		return r.root.OpenFile(name, flags, 0)
	})
}

// Like settings.Set, setup reads the chosen symlink's target as the source,
// but publishes to the symlink's directory entry, never to its target.
func (r *SetupEdit) readLinkSource(link string) (settingsSnapshot, error) {
	if !filepath.IsAbs(link) {
		// Resolve before cleaning: a literal segment before .. can be a symlink.
		link = r.dir + string(filepath.Separator) + link
	}
	path, err := filepath.EvalSymlinks(link)
	if errors.Is(err, os.ErrNotExist) {
		return settingsSnapshot{}, nil
	}
	if err != nil {
		return settingsSnapshot{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return settingsSnapshot{}, err
	}
	return readRegularSettings(info, func(flags int) (*os.File, error) {
		return os.OpenFile(path, flags, 0)
	})
}

func readRegularSettings(info os.FileInfo, open func(int) (*os.File, error)) (settingsSnapshot, error) {
	if !info.Mode().IsRegular() {
		return settingsSnapshot{}, errors.New("settings path is not a regular file")
	}
	f, err := open(os.O_RDONLY | setupReadFlags)
	if err != nil {
		return settingsSnapshot{}, err
	}
	opened, err := f.Stat()
	if err == nil && os.SameFile(info, opened) {
		var data []byte
		data, err = io.ReadAll(f)
		if err == nil {
			return settingsSnapshot{file: f, info: opened, text: string(data)}, nil
		}
	} else if err == nil {
		err = errSettingsChanged
	}
	_ = f.Close()
	return settingsSnapshot{}, err
}

var errSettingsChanged = errors.New("file changed; it was left as it is")

func settingsMode(fi os.FileInfo) os.FileMode {
	return fi.Mode().Perm() | fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)
}

func (r *SetupEdit) checkDir() error {
	current, err := os.Stat(r.dir)
	opened, rootErr := r.root.Stat(".")
	if err != nil || rootErr != nil || !os.SameFile(current, opened) {
		return errSettingsChanged
	}
	return nil
}

func (r *SetupEdit) check(want settingsSnapshot) error {
	now, err := r.read(r.name)
	defer now.close()
	if err != nil || (want.info == nil) != (now.info == nil) {
		return errSettingsChanged
	}
	if want.info != nil && (!os.SameFile(want.info, now.info) || want.info.Mode() != now.info.Mode() || want.text != now.text || want.link != now.link) {
		return errSettingsChanged
	}
	return r.checkDir()
}

func (r *SetupEdit) publish(relative string, want settingsSnapshot) error {
	if err := r.check(want); err != nil {
		return err
	}
	if want.info == nil {
		// Do not replace a file created since the check.
		return r.root.Link(relative, r.name)
	}
	return r.root.Rename(relative, r.name)
}

func (r *SetupEdit) stage(edit func(staged, relative string) error) (err error) {
	if err := r.checkDir(); err != nil {
		return err
	}
	// The editor joins paths inside the staging directory. Resolve the
	// parent first so those joins cannot redirect writes by cleaning "..".
	parent, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(parent)
	opened, rootErr := r.root.Stat(".")
	if err != nil || rootErr != nil || !os.SameFile(info, opened) {
		return errSettingsChanged
	}
	dir, err := os.MkdirTemp(parent, ".setup-settings-")
	if err != nil {
		return err
	}
	base := filepath.Base(dir)
	work, err := r.root.OpenRoot(base)
	if err != nil {
		return fmt.Errorf("cannot open settings edit directory %s: %w", dir, err)
	}
	defer work.Close()
	workInfo, err := work.Stat(".")
	if err != nil {
		return fmt.Errorf("cannot inspect settings edit directory %s: %w", dir, err)
	}
	staged := filepath.Join(dir, r.name)
	relative := filepath.Join(base, r.name)
	defer func() {
		report := func(cleanup error) {
			if cleanup == nil || errors.Is(cleanup, os.ErrNotExist) {
				return
			}
			problem := fmt.Errorf("cannot clean up settings edit: %w", cleanup)
			if err == nil {
				err = problem
			} else {
				err = errors.Join(err, problem)
			}
		}
		report(work.Remove(r.name))
		info, statErr := r.root.Lstat(base)
		if statErr != nil {
			report(statErr)
		} else if !os.SameFile(workInfo, info) {
			report(fmt.Errorf("%s: %w", dir, errSettingsChanged))
		} else {
			report(r.root.Remove(base))
		}
	}()
	if err := edit(staged, relative); err != nil {
		// Keep user-facing edit errors about the actual settings path.
		var fileErr *FileError
		if errors.As(err, &fileErr) && fileErr.Path == staged {
			return &FileError{Path: r.path, Problems: fileErr.Problems}
		}
		if message := strings.ReplaceAll(err.Error(), staged, r.path); message != err.Error() {
			return errors.New(message)
		}
		return err
	}
	return nil
}
