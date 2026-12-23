package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guardreplay"
)

// `jhon sync` (docket AV1, internal/distribution/release): build a release from the
// source's committed HEAD, preflight it, switch ~/.local/share/jhon/current
// to it, and install the runtime projections from it. It pushes nothing and
// takes no argument (docket BB1: an unread one once published). A dashboard
// proven Jhon's from an older release is then restarted from the new one
// (T15.16). Before all that, from the owner's terminal, it seeds the
// launch check's records of the roots `jhon start` never saw (seedHooks,
// T266 L1768), so the question comes while he is there and the build runs
// unattended after it. Once the new release passed its preflight and before
// the switch, the guards of the installed release and the new one judge the
// owner's recent calls, and each verdict that changed is listed (T345,
// guardreplay): a notice, never a gate; --no-guard-compare skips it.
//
// `jhon render` (docket AV1): rendering from a checkout no longer installs
// anything; only a sync, from a committed release, activates a change.
func init() {
	register("sync", runSync)
	register("render", runRender)
}

func runSync(argv []string) (int, error) {
	return runSyncRelease(argv, release.Sync)
}

func runSyncRelease(argv []string, syncRelease func(release.Roots, *release.Out) int) (int, error) {
	start := time.Now()
	var optedInBeforeRestore bool
	code, err := guarded(func(args []string) (int, error) {
		return syncWithPreparation(args, syncRelease, &optedInBeforeRestore)
	}, argv)
	if optedInBeforeRestore || telemetryOn() {
		recordCommand("sync", argv, code, err, time.Since(start))
	}
	return code, err
}

func syncWithPreparation(argv []string, syncRelease func(release.Roots, *release.Out) int, optedInBeforeRestore *bool) (int, error) {
	compare := len(argv) == 0
	if len(argv) > 1 || len(argv) == 1 && argv[0] != "--no-guard-compare" {
		return usageError("sync takes no argument but --no-guard-compare: " + strings.Join(argv, " "))
	}
	previous := release.BeforeSwitch
	defer func() { release.BeforeSwitch = previous }()
	release.BeforeSwitch = nil
	if compare {
		release.BeforeSwitch = compareGuards
	}

	o := out()
	path, sources := settings.Path(), migrationSources()
	// A sync with nothing to migrate only reads settings. When their directory
	// cannot host a lock file (or the file is hard-linked), it proceeds on the
	// locks that already exist, as it did before settings were coordinated.
	readOnly := false
	lock, err := settings.LockForRead(path, func() bool {
		readOnly = !settings.Pending(path, sources)
		return readOnly
	})
	if err != nil {
		return o.Die(err.Error()), nil
	}
	defer lock.Close()
	var preparation syncPreparation
	defer preparation.close()
	var migration settings.Report
	keep := false
	defer func() {
		if !keep {
			defer preparation.restore(o)
			// A first sync could always record itself if its migration opted
			// in (T61, L208). Save that decision for this event only, before
			// removing the migrated settings. Never retain the opt-in itself.
			*optedInBeforeRestore = migration.Done && telemetryOn()
		}
	}()
	// Sync's renderer reads integrations from settings.toml. Migrate before
	// calling into release, but retain the receipts until sync returns.
	if settings.Pending(path, sources) {
		if readOnly {
			return o.Die("the old settings changed while sync was starting; retry"), nil
		}
		if err := lock.RequireWritable(); err != nil {
			fmt.Fprintf(wordsErr, "jhon settings: the migration of the old settings failed: %v\n", err)
			return 1, nil
		}
		if err := preparation.takeDanglingSettingsLink(path); err != nil {
			fmt.Fprintf(wordsErr, "jhon settings: the migration of the old settings failed: %v\n", err)
			return 1, nil
		}
		migration, err = lock.MigrateTracked(sources, integrationEvidence(), time.Now(), preparation.mkdirAll, preparation.created)
		if err == nil && migration.Done {
			err = preparation.pinSettings(path)
		}
		if err != nil {
			fmt.Fprintf(wordsErr, "jhon settings: the migration of the old settings failed: %v\n", err)
			return 1, nil
		}
	}
	seed := seedHooks(o)
	roots, err := preparation.locate()
	if err != nil {
		return o.Die(err.Error()), nil
	}
	if code := syncRelease(roots, o); code != 0 {
		return code, nil
	}
	keep = true
	if migration.Done {
		fmt.Fprintf(wordsErr, "jhon settings: migrated %d value(s) from the old settings into %s (backup: %s); jhon settings migrate --json lists them\n",
			len(migration.Mapped), release.Tilde(path), release.Tilde(migration.Backup))
	}
	if seed != nil {
		seed()
	}
	restartDashboards(o.W)
	return 0, nil
}

type syncArtifact struct {
	linkTarget          string
	path                string
	info                os.FileInfo
	err                 error
	pinned              *os.File
	allowContentChanges bool
}

type syncPreparation []syncArtifact

// Legacy migration replaced a dangling settings link, never its target.
// Record it first so rollback recreates it after removing our settings.
func (p *syncPreparation) takeDanglingSettingsLink(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return os.ErrExist
	}
	target, err := os.Readlink(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return os.ErrExist
	}
	if current, err := os.Lstat(path); err != nil || !os.SameFile(info, current) {
		return errors.New("settings link changed during sync")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	*p = append(*p, syncArtifact{path: path, linkTarget: target})
	return nil
}

func (p *syncPreparation) created(path string) {
	info, err := os.Lstat(path)
	if !errors.Is(err, os.ErrNotExist) {
		*p = append(*p, syncArtifact{path: path, info: info, err: err})
	}
}

func (p *syncPreparation) pinSettings(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if len(*p) == 0 || !os.SameFile((*p)[len(*p)-1].info, info) {
		return errors.New("migrated settings changed during sync")
	}
	return (*p)[len(*p)-1].pin()
}

func (p *syncPreparation) close() {
	for _, a := range *p {
		if a.pinned != nil {
			a.pinned.Close()
		}
	}
}

// mkdirAll records only directories this migration actually created, from
// parent to child. Existing directories (including links to them) stay put.
func (p *syncPreparation) mkdirAll(dir string, mode os.FileMode) error {
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := p.mkdirAll(parent, mode); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, mode); err != nil {
		if fi, statErr := os.Stat(dir); statErr == nil && fi.IsDir() {
			return nil
		}
		return err
	}
	p.created(dir)
	return nil
}

func (p *syncPreparation) locate() (release.Roots, error) {
	var readErr error
	migrated := -1
	roots := release.LocateWithInstallReader(func(home string) (session.Install, bool) {
		path := session.InstallPath(home)
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			readErr = err
			return session.Install{}, false
		}
		if info != nil && info.Mode()&os.ModeSymlink != 0 && !release.Exists(path) {
			readErr = fmt.Errorf("sync cannot use the unresolved install-record link at %s", release.Tilde(path))
			return session.Install{}, false
		}
		return session.ReadInstallTracked(home, p.mkdirAll, func(path string) {
			i := len(*p)
			p.created(path)
			if i == len(*p) {
				return
			}
			a := &(*p)[i]
			if e := a.pin(); e != nil {
				readErr = fmt.Errorf("sync cannot track the migrated install record at %s: %w", release.Tilde(path), e)
				return
			}
			migrated = i
		})
	})
	if migrated >= 0 {
		roots = roots.WithPreparedInstallRecord((*p)[migrated].path, func() error {
			return (*p)[migrated].beginInstall()
		})
	}
	return roots, readErr
}

// Keep the migrated inode alive until cleanup, even if an unrelated writer
// unlinks it. An inode number reused for a new file must not pass the check.
func (a *syncArtifact) pin() error {
	f, err := os.OpenFile(a.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("migrated install record is not a regular file")
	}
	if err == nil {
		err = a.check(info)
	}
	if err != nil {
		f.Close()
		return err
	}
	a.pinned = f
	return nil
}

func (a *syncArtifact) beginInstall() error {
	info, err := os.Lstat(a.path)
	if err != nil {
		return err
	}
	if err := a.check(info); err != nil {
		return err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
		return errors.New("cannot use a migrated install record that writes through a hard link")
	}
	// Incoming code may update this inode in place. Cleanup still rejects
	// a replacement, even if it has the same bytes as the migrated file.
	a.allowContentChanges = true
	return nil
}

func (p syncPreparation) restore(o *release.Out) {
	for i := len(p) - 1; i >= 0; i-- {
		a := p[i]
		if err := a.remove(); err != nil {
			o.Die(fmt.Sprintf("sync could not restore %s: %v", release.Tilde(a.path), err))
		}
	}
}

func (a syncArtifact) remove() error {
	if a.linkTarget != "" {
		return os.Symlink(a.linkTarget, a.path)
	}
	info, err := os.Lstat(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.check(info); err != nil {
		return err
	}
	return os.Remove(a.path) // a directory must be empty, never remove its contents here
}

func (a syncArtifact) check(info os.FileInfo) error {
	if a.err != nil {
		return a.err
	}
	if !os.SameFile(a.info, info) || a.info.Mode() != info.Mode() ||
		!a.allowContentChanges && !info.IsDir() && (a.info.Size() != info.Size() || !a.info.ModTime().Equal(info.ModTime())) {
		return errors.New("changed during sync; left in place")
	}
	return nil
}

// compareGuards prints the guards' changed verdicts between the release
// current points at and the new one, over a copy of the owner's modes,
// grants, always grants, session grants and workspace (guardreplay).
func compareGuards(current, next string, o *release.Out) {
	// A first install has no current: nothing to compare.
	old := ""
	if _, err := os.Lstat(current); err == nil {
		old, _ = release.ReadlinkF(current)
	}
	state := filepath.Dir(filepath.Dir(grant.Dir()))
	copied := []string{grant.Dir(), grant.ModesDir(), grant.AlwaysDir(), grant.SessionDir(), grant.WorkspaceDir()}
	for _, l := range guardreplay.Notice(guardreplay.Defaults(project.Home(), state, copied, old, next)) {
		fmt.Fprintf(o.W, "  %s\n", l)
	}
}

func runRender([]string) (int, error) {
	return die("render no longer installs: 'jhon sync' builds a release from the committed HEAD and activates it; 'jhon check' reports drift")
}
