package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// PrepareRollback refuses an incompatible snapshot without creating a lock
// file. The caller keeps the lock through activation so an at-risk target
// cannot see a newly incompatible edit. A target confirmed to recognize the
// key may read a resource that cannot be safely locked for writing.
func (k Kept) PrepareRollback() (recheck func() error, unlock func(), err error) {
	path := settings.Path()
	probe := sync.OnceValues(func() (bool, bool) { return rendererDashboardSupport(k.Dir) })
	if err := k.checkRollbackSettings(path, probe); err != nil {
		return nil, nil, err
	}
	lock, err := settings.LockForRead(path, func() bool {
		supports, _ := probe()
		return supports
	})
	if err != nil {
		return nil, nil, err
	}
	before := readRollbackSettingsState(path)
	if err := k.checkRollbackSettings(path, probe); err != nil {
		lock.Close()
		return nil, nil, err
	}
	return func() error {
		live := readRollbackSettingsState(path)
		if !before.same(live) {
			return errors.New("the settings file changed while preparing rollback; retry")
		}
		return k.checkRollbackSettings(path, probe)
	}, lock.Close, nil
}

type rollbackSettingsState struct {
	info os.FileInfo
	sum  string // empty when absent, /dev/null, or not readable
}

func readRollbackSettingsState(path string) rollbackSettingsState {
	info, err := os.Stat(path)
	s := rollbackSettingsState{info: info}
	if err != nil || !info.Mode().IsRegular() {
		return s
	}
	// Read through the boundedfile regular-file opener, so an editor
	// replacing the resource with a FIFO cannot block the recheck.
	f, err := boundedfile.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err == nil {
		s.sum = string(h.Sum(nil))
	}
	return s
}

func (a rollbackSettingsState) same(b rollbackSettingsState) bool {
	if a.info == nil || b.info == nil {
		return a.info == nil && b.info == nil
	}
	return os.SameFile(a.info, b.info) && a.info.Mode() == b.info.Mode() &&
		a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime()) && a.sum == b.sum
}

// LockRollback serializes retained activation and rollback of its tools even
// when callers use different settings resources. Call only after successful
// read-only preflight.
func (r Roots) LockRollback() (func(), error) {
	return r.lockRollback(settings.LockFile)
}

// LockExistingRollback detects an activation without creating a lock during
// preflight or a tool-only rollback.
func (r Roots) LockExistingRollback() (func(), error) {
	return r.lockRollback(settings.LockExistingFile)
}

func (r Roots) lockRollback(lock func(string) (func(), error)) (func(), error) {
	unlock, err := lock(filepath.Join(r.Share, ".jhon-rollback.lock"))
	if errors.Is(err, settings.ErrBusy) {
		return nil, errors.New("installation is busy with another rollback; retry")
	}
	if err != nil {
		return nil, fmt.Errorf("cannot lock the installation for rollback: %w", err)
	}
	return unlock, nil
}

func (k Kept) checkRollbackSettings(path string, probe func() (supports, rejects bool)) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	const unchanged = "; the current installation was not changed"
	if err == nil && info.Mode()&os.ModeCharDevice != 0 {
		// The actual null device is an intentionally empty settings source,
		// including for our own capability probes. No other device is read.
		if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, null) {
			return nil
		}
	}
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("cannot read the settings file for rollback to jhon %s%s", k.Version, unchanged)
	}
	present, err := settings.HasDashboardSetting(path)
	if err == nil && !present {
		return nil
	}
	supports, rejects := probe()
	switch {
	case supports:
		return nil
	case err != nil:
		return fmt.Errorf("cannot determine whether the settings file contains %s for jhon %s%s", settings.Dashboard, k.Version, unchanged)
	case rejects:
		return fmt.Errorf("cannot roll back to jhon %s: it does not recognize %s%s", k.Version, settings.Dashboard, unchanged)
	default:
		return fmt.Errorf("cannot verify that jhon %s recognizes %s%s", k.Version, settings.Dashboard, unchanged)
	}
}

// Probe the target rather than comparing versions: retained development builds
// are stamped differently. An existing empty settings source keeps the probe
// away from owner settings and prevents the settings command from migrating.
func rendererDashboardSupport(release string) (supports, rejects bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(release, Binary), "settings", "get", settings.Dashboard)
	cmd.Dir = release
	cmd.Env = append(releaseProbeEnv(), "JHON_ROOT="+release, "JHON_SETTINGS="+os.DevNull,
		"GIT_DIR="+os.DevNull, "JHON_IN_SANDBOX=1")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	answer := strings.TrimSpace(string(out))
	if err == nil {
		return answer == "true" || answer == "false", false
	}
	var exit *exec.ExitError
	return false, errors.As(err, &exit) && exit.ExitCode() == 2 && answer ==
		"jhon settings: "+settings.Dashboard+": unknown key (jhon settings list shows every key)"
}

// Old binaries must not consume the owner's queued records during probes.
func releaseProbeEnv() []string {
	return append(os.Environ(), "JHON_ENGRAM="+filepath.Join(os.DevNull, integrations.Engram), "JHON_TELEMETRY=off")
}
