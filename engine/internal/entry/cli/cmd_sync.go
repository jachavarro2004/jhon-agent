package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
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

	// Sync reads the integrations from settings.toml: migrate the old
	// settings first, or a first sync would read telemetry as off.
	autoMigrate(settings.Path())
	o := out()
	seed := seedHooks(o)
	code := syncRelease(release.Locate(), o)
	if code == 0 {
		if seed != nil {
			seed()
		}
		restartDashboards(o.W)
	}
	return code, nil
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
