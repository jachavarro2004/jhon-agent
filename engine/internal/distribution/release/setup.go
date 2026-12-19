package release

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

// SetupRoots finds the active release without migrating an install record
// just to show the wizard. The install attempt resolves the source later.
func SetupRoots() Roots {
	return LocateWithInstallReader(func(string) (session.Install, bool) { return session.Install{}, false })
}

// SetupVersion asks only the active binary, not the executable that opened
// the wizard or the other releases kept on disk.
func (r Roots) SetupVersion(fallback string) string {
	if _, ver := stamp(filepath.Join(r.Share, "current")); ver != "" {
		return ver
	}
	return fallback
}

// BeginSetupInstall captures the state a direct InstallTo can change. Call
// Finish on every outcome, even when preparation itself returns an error.
// Setup does not publish a release or change current.
func BeginSetupInstall(current string) (*ActivationTransaction, string, error) {
	root, err := filepath.EvalSymlinks(current)
	if err != nil {
		return nil, "", err
	}
	before, err := os.Stat(root)
	if err != nil {
		return nil, "", err
	}
	records, err := saveInstallRecords(nil)
	if err != nil {
		return nil, "", fmt.Errorf("cannot save install records: %w", err)
	}
	tx := &ActivationTransaction{started: true, undo: records.restoreWith}
	// Resolving the source may migrate the legacy record even if no
	// renderer runs. The setup backup already owns any such change.
	r := LocateWithInstallReader(session.ReadInstall)
	projections, err := saveProjections(root, r.Source)
	if err != nil {
		return tx, "", fmt.Errorf("cannot save runtime projections: %w", err)
	}
	tx.undo = func(report recoveryReporter) {
		if err := expectRelease(root, before); err != nil {
			report(root, err)
			projections.restoreOutside(root, report)
		} else {
			projections.restoreWith(report)
		}
		records.restoreWith(report)
	}
	return tx, r.Source, expectRelease(current, before)
}
