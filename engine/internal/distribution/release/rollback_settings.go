package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
)

// CheckRollbackSettings is a read-only gate for a kept release. Call it
// before resolving activation roots: Locate can migrate the install record.
func (k Kept) CheckRollbackSettings() error {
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
	cmd.Env = append(os.Environ(), "JHON_ROOT="+release, "JHON_SETTINGS="+os.DevNull,
		"GIT_DIR="+os.DevNull, "JHON_ENGRAM=/dev/null/"+integrations.Engram, "JHON_TELEMETRY=off")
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
