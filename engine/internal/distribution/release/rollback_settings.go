package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
)

// LockDashboardSettings excludes cooperating dashboard writers and rollback
// using the existing installation directory. It does not create a lock file.
// A dashboard writer can proceed without a lock if there is no installation;
// a rollback to an already selected release must acquire it.
func (r Roots) LockDashboardSettings() (func(), error) {
	fd, err := syscall.Open(r.Share, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot lock dashboard settings: %w", err)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = syscall.Close(fd)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("dashboard settings are busy with another change or rollback; retry")
		}
		return nil, fmt.Errorf("cannot lock dashboard settings: %w", err)
	}
	return func() { _ = syscall.Close(fd) }, nil
}

// PrepareRollback takes the lock before reading owner settings. The caller
// must keep it through activation and invoke it before Locate can migrate.
func (r Roots) PrepareRollback(k Kept) (func(), error) {
	unlock, err := r.LockDashboardSettings()
	if err != nil {
		return nil, err
	}
	if err := k.checkRollbackSettings(); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (k Kept) checkRollbackSettings() error {
	path := settings.Path()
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
	supports, rejects := rendererDashboardSupport(k.Dir)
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
		"GIT_DIR="+os.DevNull)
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
