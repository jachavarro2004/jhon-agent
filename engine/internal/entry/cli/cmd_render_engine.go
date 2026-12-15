package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
)

// `jhon render-engine <flags…>`, hidden: the renderer (internal/distribution/render)
// run with its own flags, where root is the tree
// the binary runs from (JHON_ROOT in the tests). The conformance suite and
// the release scripts drive the renderer through it.
//
// Its --install is the step every install of a release runs with the
// release's own binary (release.InstallTo: activation, so `jhon update`,
// `jhon release install` and `jhon sync`, and `jhon setup`'s Install step),
// and there the binary makes its release a pair (T233 S25-S28): with pi on,
// a released version and no shell/package.json in the release (the file
// doctor and `jhon start pi` read), it fetches its own version's
// jhon-shell, verified, into the release (fetchShell). The render runs
// first, as before, for every runtime (pi's names the release's shell/ by
// its path and reads nothing in it), so a fetch that hangs or is
// interrupted leaves every runtime installed (T233 S37); a fetch that
// failed then fails the step, with the fix.
func init() {
	register("render-engine", func(argv []string) (int, error) {
		root := release.Locate().Runtime
		o := out()
		code := render.Run(root, argv, os.Stdout, os.Stderr)
		var fetched error
		if needsShell(root, argv) {
			fetched = fetchShell(o, root)
		}
		if fetched != nil {
			o.Die("cannot install " + release.ShellArtifactName(version.Version) + ", the jhon-shell pi loads: " + fetched.Error() + "; run 'jhon setup' again once that is fixed")
			code = max(code, 1)
		}
		return code, nil
	})
}

// needsShell is whether the install from the release at root fetches its
// shell first: an --install, with pi on, by a released version (a
// development build has no published release, as for `jhon update`), into a
// release with no shell/package.json (release.HasShell): no shell/, or one
// without it, which the fetched shell replaces. Settings that cannot be
// read leave pi at its default, settings.RuntimeOn's detection (~/.pi or
// pi on PATH), so the step then fetches when pi is there.
func needsShell(root string, argv []string) bool {
	if !slices.Contains(argv, "--install") || release.HasShell(root) || update.IsDev(version.Version) {
		return false
	}
	on, _ := settings.RuntimeOn("pi")
	return on
}

// fetchShell downloads this version's jhon-shell from its published release
// into a temporary folder, verified (update.Client.FetchShell), and places
// it as the shell/ of the release root names (release.PlaceShell), said in
// one line. A failure leaves nothing of it.
func fetchShell(o *release.Out, root string) error {
	dir, err := os.MkdirTemp("", "jhon-shell-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	artifact, signer, err := update.New().FetchShell(context.Background(), version.Version, dir)
	if err != nil {
		return err
	}
	target := root
	if p, ok := release.ReadlinkF(root); ok {
		target = p
	}
	if err := release.PlaceShell(o, target, artifact, version.Version); err != nil {
		return err
	}
	o.OK(fmt.Sprintf("fetched %s, sha256 and signature verified (signed by %s), and placed it at %s", filepath.Base(artifact), signer, release.Tilde(filepath.Join(target, render.ShellDir))))
	return nil
}
