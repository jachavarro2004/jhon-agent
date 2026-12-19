package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// link points p.Link at version's program, through the folder that holds
// the link (os.Root): a new link is made beside it and moved over it
// atomically, and only while p.Link is absent or jhon's link to a version
// (ours). Where the system can (Linux, swap), the move itself never
// replaces anything else: a file or a link swapped in between the check
// and the move is swapped back, left as it is, and refuses it.
func (t Tool) link(p Place, version string) error {
	return t.linkTo(p, t.program(p, version), nil)
}

// A tracked change requires the exact observed entry (nil means absent),
// rather than any managed link. stage may retain the inode; validate checks
// the release at publication, after staging and the before-link hook.
type linkChange struct {
	dir       dirAt
	before    os.FileInfo
	stage     func(*os.Root, string, os.FileInfo) error
	validate  func() error
	published bool
}

// A tracked link failure may leave staged or displaced entries. Do not
// append the ordinary "nothing was changed" claim to such a failure.
type trackedLinkError struct{ error }

func (e *trackedLinkError) Unwrap() error { return e.error }

func removeOwnedLink(r *os.Root, name, path string, owned os.FileInfo) error {
	if owned == nil || !sameLink(r, name, owned) {
		return fmt.Errorf("%s: link ownership changed; not removed", path)
	}
	if err := r.Remove(name); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func sameLink(r *os.Root, name string, want os.FileInfo) bool {
	got, err := r.Lstat(name)
	if want == nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && os.SameFile(got, want) && got.ModTime().Equal(want.ModTime())
}

func (t Tool) linkTo(p Place, target string, change *linkChange) (retErr error) {
	dir, name := filepath.Dir(p.Link), filepath.Base(p.Link)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := fmt.Sprintf(".%s.jhon-%d.tmp", name, os.Getpid())
	changed := fmt.Errorf("%s link changed; it was left as it is", p.Link)
	var staged os.FileInfo
	if change != nil {
		if why := change.dir.notOpened(dir, r); why != "" {
			return errors.New(why)
		}
		if !sameLink(r, name, change.before) {
			return changed
		}
		tmp = fmt.Sprintf(".%s.jhon-%d-%d.tmp", name, os.Getpid(), time.Now().UnixNano())
	} else if fi, err := r.Lstat(tmp); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		r.Remove(tmp)
	}
	if err := r.Symlink(target, tmp); err != nil {
		return err
	}
	var owned os.FileInfo
	cleanup := change != nil
	defer func() {
		if cleanup {
			if err := removeOwnedLink(r, tmp, filepath.Join(dir, tmp), owned); err != nil {
				retErr = &trackedLinkError{errors.Join(retErr, err)}
			}
		}
	}()
	if change != nil {
		staged, err = r.Lstat(tmp)
		if err != nil {
			return err
		}
		if got, err := r.Readlink(tmp); err != nil || got != target || !sameLink(r, tmp, staged) {
			return fmt.Errorf("staged tool link changed: %s", filepath.Join(dir, tmp))
		}
		owned = staged
		if change.stage != nil {
			if err := change.stage(r, tmp, staged); err != nil {
				return err
			}
		}
	}
	foreign := func() error {
		_, why := t.linkState(p)
		if why == "" {
			why = p.Link + " is not jhon's link to a " + t.Binary + " release"
		}
		return errors.New(became(why))
	}
	ownsName := func(n string) bool {
		target, err := r.Readlink(n)
		_, ok := t.ours(p, target)
		return err == nil && ok
	}
	if _, why := t.linkState(p); why != "" {
		if change == nil {
			r.Remove(tmp)
		}
		return errors.New(became(why))
	}
	if hookBeforeLink != nil {
		hookBeforeLink()
	}
	if change != nil {
		if change.validate != nil {
			if err := change.validate(); err != nil {
				return err
			}
		}
		if !sameLink(r, tmp, staged) {
			return fmt.Errorf("staged tool link changed: %s", filepath.Join(dir, tmp))
		}
		if why := change.dir.notOpened(dir, r); why != "" {
			return errors.New(why)
		}
	}
	switch err := swapIn(r, tmp, name); {
	case err == nil:
		// tmp now holds what was at name: ours, or put back.
		if change == nil && ownsName(tmp) {
			r.Remove(tmp)
			return nil
		}
		if change != nil {
			cleanup = false // the displaced entry is not yet known to be ours
			if change.before != nil && sameLink(r, tmp, change.before) {
				owned, cleanup, change.published = change.before, true, true
				return nil
			}
		}
		if hookBeforeSwapBack != nil {
			hookBeforeSwapBack()
		}
		if change != nil && !sameLink(r, name, staged) {
			return &trackedLinkError{fmt.Errorf("%w; displaced entry is at %s", changed, filepath.Join(dir, tmp))}
		}
		if err := swapIn(r, tmp, name); err != nil {
			// What was swapped in stays at tmp: said where (T247).
			failure := fmt.Errorf("%s was replaced during the install and could not be put back: it is at %s (%v)", p.Link, filepath.Join(dir, tmp), err)
			if change != nil {
				return &trackedLinkError{failure}
			}
			return failure
		}
		if change != nil {
			owned, cleanup = staged, true
			return changed
		}
		r.Remove(tmp)
		return foreign()
	case errors.Is(err, errAbsent):
		if change != nil {
			if change.before != nil {
				return changed
			}
			err := r.Link(tmp, name) // atomic no-replace, including on systems without swapIn
			change.published = err == nil
			return err
		}
		if err := placeNew(r, tmp, name); err != nil {
			r.Remove(tmp)
			if errors.Is(err, os.ErrExist) {
				return foreign()
			}
			return err
		}
		return nil
	case errors.Is(err, errNoSwap):
		if change != nil {
			if change.before == nil {
				err := r.Link(tmp, name)
				change.published = err == nil
				return err
			}
			// No atomic exchange: don't weaken the exact-entry guard or
			// leave the command temporarily unlinked during replacement.
			return fmt.Errorf("cannot replace %s safely: %w", p.Link, err)
		}
		// No atomic swap here: the check stands for the move.
		if _, why := t.linkState(p); why != "" {
			r.Remove(tmp)
			return errors.New(became(why))
		}
		return r.Rename(tmp, name)
	default:
		if change == nil {
			r.Remove(tmp)
		}
		return err
	}
}

// errAbsent is swapIn's answer when nothing is at the name; errNoSwap when
// the system cannot swap two names.
var (
	errAbsent = errors.New("nothing to swap with")
	errNoSwap = errors.New("no atomic swap")
)
