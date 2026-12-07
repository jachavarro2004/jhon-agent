package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// runRegistry is the registry of running runs (sandbox.Registry): a folder
// of Jhon's state folder, which the sandbox keeps read-only and refuses to
// run with where a sandboxed command could change it.
func runRegistry() sandbox.Registry {
	return sandbox.Registry{Dir: filepath.Join(filepath.Dir(grant.Dir()), "sandbox-runs")}
}

// enterRegistry records this run of kind with areas (sandbox.Registry.Enter,
// waiting up to sandbox.RegistryWait), and gives the function that removes
// the record; refused is the note when it may not run: a run of the other
// kind that shares its areas still runs (L34, L37), or the registry cannot
// be read or written or its lock stays held for the wait (L36 A), which
// refuses it too (fail closed).
func enterRegistry(kind string, areas []string) (leave func(), refused string) {
	r := runRegistry()
	leave, err := r.Enter(kind, areas, sandbox.RegistryWait)
	var busy sandbox.ErrBusy
	switch {
	case err == nil:
		return leave, ""
	case errors.Is(err, sandbox.ErrLocked):
		return nil, "jhon sandbox: the record of running commands (" + r.Dir + ") is locked by another process past " + sandbox.RegistryWait.String() + ", so whether a sandboxed command could change what this runs is unknown, and nothing was run; fix: run it again; if it stays locked, find the process that holds " + filepath.Join(r.Dir, ".lock") + " (fuser " + filepath.Join(r.Dir, ".lock") + ") and end it"
	case errors.As(err, &busy) && kind == sandbox.KindOutside:
		return nil, "jhon sandbox: a sandboxed command that can write what this line reads is still running (pid " + strconv.Itoa(busy.Run.PID) + "), and a line that runs outside the sandbox does not run while one does: that command could change what the line reads (the repository's git configuration, a program it runs), so nothing was run; fix: wait for that command to end, or stop it, then run the line again"
	case errors.As(err, &busy):
		return nil, "jhon sandbox: a line that runs outside the sandbox and reads what this command can write is still running (pid " + strconv.Itoa(busy.Run.PID) + "), and no sandboxed command that can write what it reads starts while it runs, so nothing was run; fix: wait for that line to end, then run the command again"
	}
	return nil, "jhon sandbox: the record of running commands (" + r.Dir + ") cannot be read or written (" + err.Error() + "), so whether a sandboxed command could change what this runs is unknown, and nothing was run; fix: make " + r.Dir + " a folder you can write"
}

// runProblem is what `jhon sandbox run` checks before it runs anything in
// the sandbox of in: a bubblewrap it may trust (sandbox.Check), then Jhon's
// own files (ownFilesProblem). It gives that bubblewrap, and why nothing
// runs, nil when nothing stands in the way. Status asks it too, so it says
// a missing sandbox.allow_write folder is created only when a run would
// create it (L26 A2).
func runProblem(in sandbox.Input) (string, *sandbox.Problem) {
	bwrap, p := sandbox.Check(sandbox.ThisHost(), in)
	if p == nil {
		p = ownFilesProblem(in)
	}
	return bwrap, p
}

// ownFilesProblem is why the sandbox of in runs nothing while a sandboxed
// command could change Jhon's settings file or the state folder with the
// grants and the modes, wherever they are (sandbox-deploy-tools S9, S10):
// it could turn the sandbox off or grant itself what the guards ask for;
// or while a file of the project's a runtime runs outside the sandbox is a
// link (sandbox.HookProblem, T250 A3), or a variable names a socket the
// sandbox hides through a link a command could repoint
// (sandbox.SocketLinkProblem). nil when none of these holds.
func ownFilesProblem(in sandbox.Input) *sandbox.Problem {
	var p *sandbox.Problem
	if os.Getenv("JHON_SETTINGS") != "" {
		p = sandbox.SettingsFile(in, settings.Path())
	} else {
		p = sandbox.ConfigSettings(in, settings.Path(), xdgVariable("XDG_CONFIG_HOME"))
	}
	if p == nil {
		p = sandbox.StateFolder(in, filepath.Dir(grant.Dir()), xdgVariable("XDG_STATE_HOME"))
	}
	if p == nil {
		p = sandbox.KeptProblem(in, keptOwn(in))
	}
	// A runtime's file in the project that is a link stays where a command
	// could point it (T250 A3).
	if p == nil {
		p = sandbox.HookProblem(in)
	}
	// A socket variable through a link a command could repoint (T250).
	if p == nil {
		p = sandbox.SocketLinkProblem(in)
	}
	return p
}

// keptOwn are Jhon's own paths a sandbox.allow_write folder must not let a
// sandboxed command replace (sandbox.KeptProblem, L28): the release folder
// (under the home, and under $XDG_DATA_HOME) and the folder its `current`
// leads to, each `jhon` program in a PATH folder outside the project and
// the default ~/.local/bin/jhon, each with where it leads, the source
// checkout (sourceCheckout) and the protected paths (in.Protected).
func keptOwn(in sandbox.Input) []sandbox.Kept {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(in.Home, ".local", "share")
	}
	var kept []sandbox.Kept
	add := func(what, p string) {
		if filepath.IsAbs(p) {
			kept = append(kept, sandbox.Kept{What: what, Path: p})
			if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
				kept = append(kept, sandbox.Kept{What: what, Path: real})
			}
		}
	}
	for _, share := range []string{release.Locate().Share, filepath.Join(data, "jhon")} {
		add("Jhon's release folder", share)
		add("Jhon's current release", filepath.Join(share, "current"))
	}
	add("the jhon program", filepath.Join(in.Home, ".local", "bin", "jhon"))
	for _, dir := range in.Path {
		if !filepath.IsAbs(dir) || slices.ContainsFunc(in.Roots, func(r string) bool { return project.Within(dir, r) }) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, "jhon")); err == nil && !fi.IsDir() {
			add("the jhon program", filepath.Join(dir, "jhon"))
		}
	}
	add("Jhon's source checkout", sourceCheckout(in))
	for _, p := range in.Protected {
		add("one of Jhon's protected paths", p)
	}
	return kept
}
