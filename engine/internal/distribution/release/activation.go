package release

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// projectionBackup keeps only install targets, in memory for this attempt.
// Missing ancestor directories are removed last and only if empty.
type projectionBackup struct {
	entries []projectionEntry
	parents []string
	seen    map[string]bool
	bytes   int64
}

type projectionEntry struct {
	path, link   string
	info         os.FileInfo // nil when absent
	tree         bool
	data         []byte
	linkIfAbsent string
	keepInode    bool
}

// beforeInstallMigration saves only the absence of a modern install record.
// Locate still uses the session package's one migration and trust policy.
func beforeInstallMigration(home string) *projectionBackup {
	path := session.InstallPath(home)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return nil
	}
	b, _ := saveTargets([]render.RecoveryTarget{{Path: path}})
	return b
}

type installRecordBackup struct {
	*projectionBackup
	legacyTarget string
	legacyBefore os.FileInfo
	legacyErr    error
}

func saveInstallRecords(prepared *preparedInstallRecord) (*installRecordBackup, error) {
	home := profiles.HomeDir()
	modern := session.InstallPath(home)
	legacy := filepath.Join(home, session.LegacyInstallRecord)
	link, err := os.Readlink(legacy)
	var targets []render.RecoveryTarget
	if prepared == nil {
		targets = append(targets, render.RecoveryTarget{Path: modern})
	} else if prepared.path != modern {
		return nil, fmt.Errorf("prepared install record %s does not match %s", prepared.path, modern)
	}
	// A prepared modern record was absent before sync. Restoring its
	// migrated bytes here would replace the inode that preparation owns,
	// and could overwrite an unrelated replacement at that path.
	targets = append(targets, render.RecoveryTarget{Path: legacy, ReplaceLink: err == nil})
	b, saveErr := saveTargets(targets)
	if saveErr != nil {
		return nil, saveErr
	}
	records := &installRecordBackup{projectionBackup: b}
	if err == nil {
		// A modern install does not use this path. Preserve the link, not
		// whatever private file it might alias. For an old writer, detect
		// an actual write-through and report that it could not be undone.
		if !filepath.IsAbs(link) {
			// Keep the link's relative components for the filesystem to
			// resolve (filepath.Join would clean them lexically).
			link = filepath.Dir(legacy) + string(os.PathSeparator) + link
		}
		records.legacyTarget = link
		records.legacyBefore, records.legacyErr = os.Stat(link)
	}
	if prepared != nil {
		if err := prepared.begin(); err != nil {
			return nil, fmt.Errorf("%s: %w", modern, err)
		}
	}
	return records, nil
}

func (b *installRecordBackup) restoreWith(report recoveryReporter) {
	b.projectionBackup.restoreWith(report)
	if path := b.legacyTarget; path != "" {
		now, err := os.Stat(path)
		switch {
		case os.IsNotExist(b.legacyErr) && os.IsNotExist(err):
			return
		case b.legacyErr == nil && err == nil && os.SameFile(b.legacyBefore, now) &&
			b.legacyBefore.Mode() == now.Mode() && b.legacyBefore.Size() == now.Size() &&
			b.legacyBefore.ModTime().Equal(now.ModTime()):
			return
		}
		report(path, errors.New("legacy install record link target changed or could not be checked; its contents were not copied"))
	}
}

func saveProjections(release, source string) (*projectionBackup, error) {
	targets, err := render.RecoveryTargets(release, sourceOf(release, source))
	if err != nil {
		return nil, err
	}
	// Old installers can fetch the shell even after projection failed.
	if !HasShell(release) {
		targets = append(targets, render.RecoveryTarget{Path: filepath.Join(release, render.ShellDir), Tree: true, ReplaceLink: true})
	}
	return saveTargets(targets)
}

func saveTargets(targets []render.RecoveryTarget) (*projectionBackup, error) {
	b := &projectionBackup{seen: make(map[string]bool)}
	// Incoming agent names can overlap a previous ownership record. Check
	// write-through targets first, so a record cannot bypass the link check.
	for _, link := range []bool{false, true} {
		for _, target := range targets {
			if target.ReplaceLink == link {
				if err := b.save(target); err != nil {
					return nil, fmt.Errorf("%s: %w", target.Path, err)
				}
			}
		}
	}
	return b, nil
}

func (b *projectionBackup) save(t render.RecoveryTarget) error {
	if b.seen[t.Path] {
		return nil
	}
	b.seen[t.Path] = true
	if len(b.seen) > 8192 {
		return errors.New("too many projection entries")
	}
	if t.MarkdownHome != "" {
		return b.saveClaudeMarkdown(t.Path, t.MarkdownHome)
	}
	e := projectionEntry{path: t.Path, tree: t.Tree}
	fi, err := os.Lstat(e.path)
	if t.LinkIfAbsent != "" {
		if os.IsNotExist(err) {
			e.linkIfAbsent = t.LinkIfAbsent
			b.entries = append(b.entries, e)
			return nil
		}
		return err // already there: never snapshot credential contents
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = nil
		for p := filepath.Dir(e.path); !b.seen[p]; p = filepath.Dir(p) {
			if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				break
			}
			b.seen[p] = true
			b.parents = append(b.parents, p)
		}
	case err != nil:
		return err
	case fi.Mode()&os.ModeSymlink != 0:
		if !t.ReplaceLink {
			return errors.New("cannot back up a projection that writes through a symbolic link")
		}
		e.link, err = os.Readlink(e.path)
	case fi.Mode().IsRegular():
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 && !t.ReplaceLink {
			return errors.New("cannot back up a projection that writes through a hard link")
		}
		e.data, err = boundedfile.Read(e.path, min(boundedfile.FileLimit, boundedfile.CommitTreeLimit-b.bytes), boundedfile.NoFollow)
		b.bytes += int64(len(e.data))
	case !fi.IsDir():
		return errors.New("not a regular file, directory or symbolic link")
	}
	if err != nil {
		return err
	}
	e.info = fi
	b.entries = append(b.entries, e)
	if fi == nil || !fi.IsDir() || !t.Tree {
		return nil
	}
	return filepath.WalkDir(e.path, func(path string, _ os.DirEntry, err error) error {
		if err != nil || path == e.path {
			return err
		}
		if err := b.save(render.RecoveryTarget{Path: path, ReplaceLink: true}); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return nil
	})
}

// Inspect only CLAUDE.md's actual regular Markdown target, using the same
// write decision as the renderer. Canonical paths also handle a linked
// parent directory; only a planned write needs a recoverable destination.
func (b *projectionBackup) saveClaudeMarkdown(path, home string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	resolved, resolveErr := filepath.EvalSymlinks(path)
	if resolveErr != nil && !os.IsNotExist(resolveErr) {
		return resolveErr // retain the renderer-independent capture diagnostic
	}
	fi, err := statClaudeMarkdown(path)
	if err != nil || fi == nil {
		return err
	}
	if resolveErr != nil {
		return resolveErr // only skip absence if the original path is also absent
	}
	data, err := readLinkedMarkdown(resolved, fi, min(boundedfile.FileLimit, boundedfile.CommitTreeLimit-b.bytes))
	if err != nil || !render.ClaudeMdNeedsWrite(data) {
		return err
	}
	owner, owned := fi.Sys().(*syscall.Stat_t)
	if !owned || int(owner.Uid) != os.Geteuid() || !strings.EqualFold(filepath.Ext(resolved), ".md") {
		return errors.New("CLAUDE.md must resolve to a regular Markdown file owned by this user")
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(home, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("linked CLAUDE.md must point to a Markdown file within HOME")
	}
	if owner.Nlink > 1 {
		return errors.New("cannot back up a projection that writes through a hard link")
	}
	if link, err := os.Readlink(path); err == nil {
		linkInfo, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if linkInfo.Mode()&os.ModeSymlink == 0 {
			return errors.New("CLAUDE.md link changed before it could be saved")
		}
		b.entries = append(b.entries, projectionEntry{path: path, link: link, info: linkInfo})
	}
	b.seen[resolved] = true
	b.bytes += int64(len(data))
	b.entries = append(b.entries, projectionEntry{path: resolved, info: fi, data: data, keepInode: true})
	return nil
}

func readLinkedMarkdown(path string, fi os.FileInfo, limit int64) ([]byte, error) {
	f, err := openClaudeMarkdown(path, fi)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := f.Size
	if size <= limit {
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil || int64(len(data)) <= limit {
			return data, err
		}
		// The file grew. As with an initially oversized file, only a
		// managed write needs to fit within the backup budget.
		grown, err := f.Stat()
		if err != nil {
			return nil, err
		}
		size = grown.Size()
	}
	writes, err := streamedClaudeMdNeedsWrite(io.NewSectionReader(f, 0, size))
	if err != nil || !writes {
		return nil, err
	}
	return nil, errors.New("linked CLAUDE.md exceeds the recovery size limit")
}

// For an oversized file retain only the literal markers in order. The
// renderer selects a write only for one ordered pair; duplicates cannot
// select a write, and the fixed buffer also handles markers across reads.
func streamedClaudeMdNeedsWrite(src io.Reader) (bool, error) {
	const start, end = "<!-- jhon:start -->", "<!-- jhon:end -->"
	r := bufio.NewReader(src)
	var markers []byte
	for {
		_, err := r.ReadSlice('<')
		switch err {
		case io.EOF:
			return render.ClaudeMdNeedsWrite(markers), nil
		case bufio.ErrBufferFull:
			continue
		case nil:
		default:
			return false, err
		}
		prefix, err := r.Peek(max(len(start), len(end)) - 1)
		if err != nil && err != io.EOF {
			return false, err
		}
		for _, marker := range [...]string{start, end} {
			if bytes.HasPrefix(prefix, []byte(marker[1:])) {
				if bytes.Contains(markers, []byte(marker)) {
					return false, nil
				}
				markers = append(markers, marker...)
			}
		}
	}
}

func (b *projectionBackup) restore(o *Out) bool {
	return b.restoreWith(func(path string, err error) { recoveryError(o, path, err) })
}

func (b *projectionBackup) restoreWith(report recoveryReporter) bool {
	return b.restoreOutside("", report)
}

// If a delayed recovery finds a replacement release directory, leave its
// contents alone while still restoring the projections outside that release.
func (b *projectionBackup) restoreOutside(release string, report recoveryReporter) bool {
	skip := func(path string) bool {
		return release != "" && (path == release || strings.HasPrefix(path, release+string(os.PathSeparator)))
	}
	ok := true
	failed := func(path string, err error) { report(path, err); ok = false }
	for _, e := range b.entries {
		if skip(e.path) {
			continue
		}
		if err := e.restore(); err != nil {
			failed(e.path, err)
		}
	}
	// Only shell/ and recorded legacy skills are saved as entire trees.
	for _, e := range b.entries {
		if skip(e.path) || !e.tree || e.info == nil || !e.info.IsDir() {
			continue
		}
		if err := filepath.WalkDir(e.path, func(path string, d os.DirEntry, err error) error {
			if err != nil || b.seen[path] {
				return err
			}
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}); err != nil {
			failed(e.path, err)
		}
	}
	// The deepest missing ancestors must go before their parents.
	slices.SortFunc(b.parents, func(a, b string) int { return len(b) - len(a) })
	for _, path := range b.parents {
		if skip(path) {
			continue
		}
		if err := removeAbsent(path, false); err != nil {
			failed(path, err)
		}
	}
	return ok
}

func recoveryError(o *Out, path string, err error) {
	o.Die(fmt.Sprintf("activation recovery incomplete: cannot restore %s: %v", path, err))
}

func removeAbsent(path string, tree bool) error {
	if tree {
		return os.RemoveAll(path)
	}
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (e projectionEntry) restore() error {
	if e.linkIfAbsent != "" {
		got, err := os.Readlink(e.path)
		if os.IsNotExist(err) || errors.Is(err, syscall.EINVAL) || (err == nil && got != e.linkIfAbsent) {
			return nil // absent, not a link, or not the link we would have installed
		}
		if err != nil {
			return err
		}
		return syscall.Unlink(e.path)
	}
	if e.info == nil {
		return removeAbsent(e.path, e.tree)
	}
	mode := e.info.Mode()
	fi, err := os.Lstat(e.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if e.keepInode && (fi == nil || !os.SameFile(e.info, fi)) {
		return errors.New("linked CLAUDE.md target was replaced")
	}
	if mode.IsDir() {
		if fi != nil && fi.IsDir() {
			if fi.Mode() == mode {
				return nil
			}
			return os.Chmod(e.path, mode)
		}
		if fi != nil {
			if err := os.Remove(e.path); err != nil {
				return err
			}
		}
		if err := os.Mkdir(e.path, mode.Perm()); err != nil {
			return err
		}
		return os.Chmod(e.path, mode)
	}
	if e.tree && fi != nil && fi.IsDir() {
		if err := os.RemoveAll(e.path); err != nil {
			return err
		}
	}
	if mode&os.ModeSymlink != 0 {
		if link, err := os.Readlink(e.path); err == nil && link == e.link {
			return nil
		}
		return Activate(e.link, e.path)
	}
	if fi != nil && fi.Mode() == mode {
		if data, err := boundedfile.Read(e.path, int64(len(e.data)), boundedfile.NoFollow); err == nil && bytes.Equal(e.data, data) {
			return nil
		}
	}
	f, err := os.CreateTemp(filepath.Dir(e.path), ".jhon-recover-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(e.data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), e.path)
}
