package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// ToolRecovery tracks one install or rollback. Capture it before starting
// the operation, Restore on a later reported failure, and Close on every
// exit. It owns only the command link, not releases, data or settings.
// Its methods must not be called concurrently.
type ToolRecovery struct {
	t                                Tool
	p                                Place
	bin, share, shareParent          dirAt
	before, installed                os.FileInfo
	prior, version, digest           string
	root                             *os.Root
	pin                              *os.File
	witness                          string
	used, published, closed, unowned bool
	cleanupTried                     bool
}

// CaptureToolRecovery remembers the literal prior symlink and its verified
// digest. A legacy or missing record does not block an install or rollback,
// but recovery will report that it cannot safely relink that prior release.
func CaptureToolRecovery(t Tool, p Place) (*ToolRecovery, error) {
	r := &ToolRecovery{t: t, p: p, bin: lookDir(filepath.Dir(p.Link)), share: lookDir(p.Dir), shareParent: lookDir(filepath.Dir(p.Dir))}
	in := t.installed(p, func(Place, string) bool { return false })
	if in.Dev || in.Foreign != "" {
		r.unowned = true
		return r, nil
	}
	fi, err := os.Lstat(p.Link)
	if errors.Is(err, os.ErrNotExist) && in.Active == "" {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	prior, err := os.Readlink(p.Link)
	if err != nil {
		return nil, err
	}
	if v, ok := t.ours(p, prior); !ok || v != in.Active {
		return nil, fmt.Errorf("%s link changed during capture", p.Link)
	}
	r.before, r.prior, r.version = fi, prior, in.Active
	if r.priorNamesProgram() {
		r.digest = t.recoveryDigest(p, r.version)
	}
	return r, nil
}

// InstallTool installs normally while recording the exact link it publishes.
func (r *ToolRecovery) InstallTool(ctx context.Context, c *Client, jhon string) (ToolResult, error) {
	if err := r.begin(); err != nil {
		return ToolResult{}, err
	}
	// Use the ordinary verification decision for an intact active install.
	// Any actual link change still requires publish's stricter verification.
	return c.installTool(ctx, r.t, r.p, jhon, false, r.t.verified, r.publish)
}

// RollbackTool selects the usual predecessor while recording the exact link
// it publishes. Restore will undo this switch, not select another version.
func (r *ToolRecovery) RollbackTool() (string, string, error) {
	if err := r.begin(); err != nil {
		return "", "", err
	}
	return rollbackTool(r.t, r.p, r.verified, r.publish)
}

func (r *ToolRecovery) begin() error {
	if r.used || r.closed {
		return errors.New("tool recovery already used or closed")
	}
	r.used = true
	return nil
}

func (r *ToolRecovery) publish(p Place, version string) error {
	if r.unowned {
		return errors.New("tool place was unmanaged at capture")
	}
	if err := r.checkShare(); err != nil {
		return err
	}
	want := r.t.recoveryDigest(p, version)
	if want == "" {
		return errors.New("release is not verified")
	}
	r.share, r.shareParent = lookDir(p.Dir), lookDir(filepath.Dir(p.Dir))
	change := &linkChange{dir: r.bin, before: r.before, stage: r.retain, validate: func() error {
		if err := r.checkShare(); err != nil {
			return err
		}
		if r.t.recoveryDigest(p, version) != want {
			return errors.New("release is not verified")
		}
		return r.checkReceipt()
	}}
	err := r.t.linkTo(p, r.t.program(p, version), change)
	r.published = change.published
	if err != nil && r.root != nil {
		// The receipt still needs Close even if the command link never moved.
		return &trackedLinkError{err}
	}
	return err
}

// Retain a hard link to the staged symlink, not its target. Holding the
// inode until Close prevents unlink/recreate from ever reusing its identity.
func (r *ToolRecovery) retain(parent *os.Root, stage string, fi os.FileInfo) error {
	root, err := parent.OpenRoot(".")
	if err != nil {
		return err
	}
	witness := stage + ".held"
	if err := root.Link(stage, witness); err != nil {
		root.Close()
		return err
	}
	r.root, r.witness, r.installed = root, witness, fi
	r.bin = lookDir(filepath.Dir(r.p.Link))
	if why := r.bin.notOpened(filepath.Dir(r.p.Link), root); why != "" {
		return errors.New(why)
	}
	if !sameLink(root, witness, fi) {
		return errors.New("staged tool link changed")
	}
	return nil
}

// Restore undoes this operation's link publication only. In particular, an
// unverified prior link is never restored, even if the same release has
// since been repaired. Errors identify a link that could not be recovered.
func (r *ToolRecovery) Restore() error {
	if !r.published {
		return nil
	}
	if err := r.restore(); err != nil {
		return fmt.Errorf("cannot restore %s: %w", r.p.Link, err)
	}
	r.published = false
	return nil
}

func (r *ToolRecovery) restore() error {
	if r.closed {
		return errors.New("tool recovery is closed")
	}
	p, t := r.p, r.t
	dir, name := filepath.Dir(p.Link), filepath.Base(p.Link)
	if why := r.bin.notOpened(dir, r.root); why != "" {
		return errors.New(why)
	}
	if !sameLink(r.root, name, r.installed) || r.checkReceipt() != nil {
		return errors.New("link changed; it was left as it is")
	}
	if err := r.checkShare(); err != nil {
		return err
	}
	if r.before != nil {
		validate := func() error {
			if err := r.checkShare(); err != nil {
				return err
			}
			if r.digest == "" || r.digest != t.recoveryDigest(p, r.version) || !r.priorNamesProgram() {
				return fmt.Errorf("prior release is not verified: %s", r.version)
			}
			return r.checkReceipt()
		}
		if err := validate(); err != nil {
			return err
		}
		change := &linkChange{dir: r.bin, before: r.installed, validate: validate}
		err := t.linkTo(p, r.prior, change)
		if change.published {
			r.published = false // the switch can succeed even if staging cleanup does not
		}
		return err
	}
	// Move first, then check what moved. Never unlink an entry read from the
	// command name; if it changed, put it back without overwriting a newcomer.
	moved := r.witness + ".removed"
	if err := placeNew(r.root, name, moved); err != nil {
		return err
	}
	if !sameLink(r.root, moved, r.installed) {
		if err := placeNew(r.root, moved, name); err != nil {
			return fmt.Errorf("link changed; displaced entry is at %s: %w", filepath.Join(dir, moved), err)
		}
		return errors.New("link changed; it was left as it is")
	}
	r.published = false
	if err := removeOwnedLink(r.root, moved, filepath.Join(dir, moved), r.installed); err != nil {
		return fmt.Errorf("link removed but could not clean up %s: %w", filepath.Join(dir, moved), err)
	}
	return nil
}

func (r *ToolRecovery) checkShare() error {
	p := r.p
	for _, why := range []string{r.shareParent.swapped(filepath.Dir(p.Dir)), r.share.swapped(p.Dir)} {
		if why != "" {
			return errors.New(why)
		}
	}
	if _, err := os.Lstat(filepath.Join(p.Dir, ".git")); err == nil {
		return ErrDevelopmentTool
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (r *ToolRecovery) priorNamesProgram() bool {
	target := r.prior
	if !filepath.IsAbs(target) {
		// Do not clean away any components before resolving the literal link.
		target = filepath.Dir(r.p.Link) + string(os.PathSeparator) + target
	}
	fi, err := os.Stat(target)
	program, perr := os.Lstat(r.t.program(r.p, r.version))
	return err == nil && perr == nil && os.SameFile(fi, program)
}

// Cleanup removes the named witness while keeping the published link's inode
// pinned until Close. A batch can still restore this link if a later receipt
// fails cleanup. It must call Close whether or not Cleanup succeeds.
func (r *ToolRecovery) Cleanup() error {
	if r.root == nil || r.cleanupTried {
		return nil
	}
	if err := r.checkReceipt(); err != nil {
		r.cleanupTried = true // the missing or foreign witness must not be removed
		return err
	}
	// Open the symlink itself, not the program. This flag is O_PATH on
	// Linux (Root adds O_NOFOLLOW), and O_SYMLINK on Darwin.
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return errors.New("cannot pin a tool link for batch cleanup on " + runtime.GOOS)
	}
	const openLink = 0x200000
	pin, err := r.root.OpenFile(r.witness, openLink|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	if info, err := pin.Stat(); err != nil || !os.SameFile(info, r.installed) {
		pin.Close()
		return fmt.Errorf("tool recovery receipt changed: %s", filepath.Join(filepath.Dir(r.p.Link), r.witness))
	}
	if err := r.removeWitness(); err != nil {
		pin.Close()
		return err
	}
	r.pin = pin
	return nil
}

// Close discards the receipt without changing the command link. Check its
// error as well as Restore's; a failed cleanup is reported, not hidden.
func (r *ToolRecovery) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	if r.root == nil {
		return nil
	}
	defer r.root.Close()
	if r.pin != nil {
		defer r.pin.Close()
	}
	return r.removeWitness()
}

func (r *ToolRecovery) removeWitness() error {
	if r.cleanupTried {
		return nil
	}
	r.cleanupTried = true
	if err := r.checkReceipt(); err != nil {
		return err
	}
	return removeOwnedLink(r.root, r.witness, filepath.Join(filepath.Dir(r.p.Link), r.witness), r.installed)
}

func (r *ToolRecovery) checkReceipt() error {
	if r.pin == nil && !sameLink(r.root, r.witness, r.installed) {
		return fmt.Errorf("tool recovery receipt changed: %s", filepath.Join(filepath.Dir(r.p.Link), r.witness))
	}
	return nil
}

func (r *ToolRecovery) verified(p Place, version string) bool {
	return r.t.recoveryDigest(p, version) != ""
}

// Compare the existing record with the existing tree digest, without trusting
// a symlink in place of the version, record directory, record or program.
func (t Tool) recoveryDigest(p Place, version string) string {
	fi, err := os.Lstat(p.Dir)
	if err != nil || !fi.IsDir() {
		return ""
	}
	r, err := os.OpenRoot(p.Dir)
	if err != nil {
		return ""
	}
	defer r.Close()
	if opened, err := r.Stat("."); err != nil || !os.SameFile(opened, fi) {
		return ""
	}
	for _, dir := range []string{version, filepath.Join(version, "bin"), verifiedDir} {
		if i, err := r.Lstat(dir); err != nil || !i.IsDir() {
			return ""
		}
	}
	if i, err := r.Lstat(filepath.Join(version, "bin", t.Binary)); err != nil || !i.Mode().IsRegular() || i.Mode().Perm()&0o100 == 0 {
		return ""
	}
	record := filepath.Join(verifiedDir, version)
	i, err := r.Lstat(record)
	if err != nil || !i.Mode().IsRegular() {
		return ""
	}
	f, err := r.OpenFile(record, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(i, opened) {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || len(data) == 128 {
		return ""
	}
	digest, err := treeDigest(r.FS(), version)
	if err != nil || digest != strings.TrimSpace(string(data)) {
		return ""
	}
	return digest
}
