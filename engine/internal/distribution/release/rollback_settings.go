package release

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
)

type rollbackSettings struct {
	path, ownerPath string
	ownerInfo       os.FileInfo
}

// checkOwner guards recovery planning against concurrent owner edits: the
// parent and the legacy renderer must make the same projection decisions.
func (s *rollbackSettings) checkOwner() error {
	if s == nil {
		return nil
	}
	info, err := os.Stat(s.ownerPath)
	if err != nil || !os.SameFile(s.ownerInfo, info) || info.Size() != s.ownerInfo.Size() ||
		!info.ModTime().Equal(s.ownerInfo.ModTime()) {
		return errors.New("owner settings changed during rollback; retry with the new settings")
	}
	return nil
}

// rollbackRendererSettings supplies a private snapshot only when removing the
// dashboard key would preserve a valid document and the retained binary
// specifically rejects that key. The owner file and the parent's recovery
// decisions are not redirected. The activation removes the snapshot.
func rollbackRendererSettings(release string) (*rollbackSettings, error) {
	ownerPath := settings.Path()
	ownerInfo, err := os.Stat(ownerPath)
	if err != nil || !ownerInfo.Mode().IsRegular() {
		return nil, nil // do not substitute for an absent or unreadable document
	}
	view, err := settings.LegacyDashboardView(ownerPath)
	if err != nil || view == nil || !rendererRejectsDashboard(release) {
		return nil, err
	}
	f, err := os.CreateTemp("", "jhon-rollback-settings-*.toml")
	if err != nil {
		return nil, err
	}
	_, writeErr := f.Write(view)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return nil, errors.Join(err, os.Remove(f.Name()))
	}
	return &rollbackSettings{path: f.Name(), ownerPath: ownerPath, ownerInfo: ownerInfo}, nil
}

// Probe the target rather than comparing versions: retained development builds
// are stamped differently, and can be older or newer than the schema change.
// An existing empty settings source keeps the probe away from owner settings
// and prevents the settings command from attempting a migration.
func rendererRejectsDashboard(release string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(release, Binary), "settings", "get", settings.Dashboard)
	cmd.Dir = release
	cmd.Env = append(os.Environ(), "JHON_ROOT="+release, "JHON_SETTINGS="+os.DevNull,
		"GIT_DIR="+os.DevNull, "JHON_ENGRAM=/dev/null/"+integrations.Engram, "JHON_TELEMETRY=off")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 2 && strings.TrimSpace(string(out)) ==
		"jhon settings: "+settings.Dashboard+": unknown key (jhon settings list shows every key)"
}
