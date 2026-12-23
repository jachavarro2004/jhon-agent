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
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// RollbackSettings holds only a file identity and digest, never a copy for
// the renderer or recovery. The settings lock coordinates Jhon's writers;
// the live comparison also detects edits by writers outside that protocol.
type RollbackSettings struct {
	path     string
	before   rollbackSettingsState
	kept     Kept
	probe    func() (supports, rejects bool)
	isolated bool
	only     string // known installer restriction; never a settings override
}

// PrepareRollback refuses incompatible settings before creating lock files.
// A target confirmed to recognize the key may read a resource that cannot
// be safely locked for writing.
func (k Kept) PrepareRollback() (*RollbackSettings, func(), error) {
	path := settings.Path()
	check := &RollbackSettings{path: path, kept: k}
	check.probe = sync.OnceValues(func() (bool, bool) {
		return rendererDashboardSupport(k.Dir, check.isolated)
	})
	if err := check.checkPolicy(); err != nil {
		return nil, nil, err
	}
	lock, err := settings.LockForRead(path, func() bool {
		supports, _ := check.probe()
		return supports
	})
	if err != nil {
		return nil, nil, err
	}
	// Preliminary policy only decides whether it is safe to acquire the
	// lock. Derive the install restriction afresh for the checked document.
	check.only = ""
	check.before = readRollbackSettingsState(path)
	if err := check.CheckBeforeActivation(); err != nil {
		lock.Close()
		return nil, nil, err
	}
	return check, lock.Close, nil
}

// CheckBeforeActivation also checks the runtime footprint: settings can be
// unchanged while a runtime's projections appear during read-only preflight.
func (s *RollbackSettings) CheckBeforeActivation() error {
	if err := s.CheckUnchanged(); err != nil {
		return err
	}
	if err := s.checkPolicy(); err != nil {
		return err
	}
	return s.CheckUnchanged()
}

// CheckUnchanged guards settlement. Do not infer pre-existing runtime files
// from a footprint after activation: an installer may have created it.
func (s *RollbackSettings) CheckUnchanged() error {
	if settings.Path() != s.path || !s.before.same(readRollbackSettingsState(s.path)) {
		return errors.New("the settings file changed while preparing rollback; retry")
	}
	return nil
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

func (s *RollbackSettings) checkPolicy() error {
	k, path := s.kept, s.path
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
	present, disabled, err := settings.ReadRollbackOptions(path)
	if present || err != nil {
		supports, rejects := s.probe()
		switch {
		case supports:
		case err != nil:
			return fmt.Errorf("cannot determine whether the settings file contains %s for jhon %s%s", settings.Dashboard, k.Version, unchanged)
		case rejects:
			return fmt.Errorf("cannot roll back to jhon %s: it does not recognize %s%s", k.Version, settings.Dashboard, unchanged)
		default:
			return fmt.Errorf("cannot verify that jhon %s recognizes %s%s", k.Version, settings.Dashboard, unchanged)
		}
	}
	for _, runtime := range []string{"pi", "claude-code"} {
		key, off := disabled[runtime]
		if !off {
			continue
		}
		// Even an empty footprint can gain files if the owner enables the
		// runtime after the switch. Cap the installer independently of the
		// capability check, and never enlarge its write set on a recheck.
		if s.only == "" {
			s.only = "pi"
			if runtime == "pi" {
				s.only = "claude-code"
			}
		}
		// A dashboard-aware target was already verified above. Without that
		// key, only existing projections warrant probing or refusing.
		if !present && hasRuntimeProjections(runtime) {
			s.isolated = true
			if supports, _ := s.probe(); !supports {
				return fmt.Errorf("cannot roll back to jhon %s: cannot verify that it respects %s = false%s", k.Version, key, unchanged)
			}
		}
	}
	return nil
}

// Only inspect directory entries, never their contents or link targets.
// Detection by PATH (or a bare runtime directory) alone does not put files
// at risk. Treat an inaccessible projection path as potentially occupied.
func hasRuntimeProjections(runtime string) bool {
	home := profiles.HomeDir()
	paths := []string{".pi/jhon"}
	parent := ".pi"
	if runtime == "claude-code" {
		paths = []string{".claude/CLAUDE.md", ".claude/settings.json", ".claude/agents", ".claude/commands"}
		parent = ".claude"
	}
	if fi, err := os.Lstat(filepath.Join(home, parent)); (err == nil && !fi.IsDir()) || (err != nil && !os.IsNotExist(err)) {
		return true
	}
	for _, path := range paths {
		path := filepath.Join(home, path)
		fi, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !fi.IsDir() || occupiedDirectory(path) {
			return true
		}
	}
	return false
}

func occupiedDirectory(path string) bool {
	// OpenRoot opens only a directory, so a concurrent replacement by a
	// special file cannot turn this metadata check into a blocking read.
	dir, err := os.OpenRoot(path)
	if err != nil {
		return true
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return true
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	return err != io.EOF
}

// Probe the target rather than comparing versions: retained development builds
// are stamped differently. An existing empty settings source keeps the probe
// away from owner settings and prevents the settings command from migrating.
func rendererDashboardSupport(release string, isolate bool) (supports, rejects bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(release, Binary), "settings", "get", settings.Dashboard)
	cmd.Dir = release
	cmd.Env = append(releaseProbeEnv(), "JHON_ROOT="+release, "JHON_SOURCE="+release,
		"JHON_SETTINGS="+os.DevNull, "GIT_DIR="+os.DevNull, "JHON_IN_SANDBOX=1")
	if isolate {
		// Even an unidentified renderer that treats an unknown command as
		// install should not receive the owner's install paths for this probe.
		home, err := os.MkdirTemp("", "jhon-rollback-probe-")
		if err != nil {
			return false, false
		}
		defer os.RemoveAll(home)
		cmd.Dir = home
		cmd.Env = append(cmd.Env, "HOME="+home, "XDG_CONFIG_HOME="+home, "XDG_STATE_HOME="+home,
			"XDG_DATA_HOME="+home, "XDG_CACHE_HOME="+home, "JHON_ROOT="+home, "JHON_SOURCE="+home)
	}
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
