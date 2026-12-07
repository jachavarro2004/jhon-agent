package cli

import (
	"os"
	"path/filepath"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/telemetry"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// xdgVariable is name when the XDG variable moves Jhon's folder (an
// absolute path, as settings.Path and grant.Dir take it), else "".
func xdgVariable(name string) string {
	if filepath.IsAbs(os.Getenv(name)) {
		return name
	}
	return ""
}

// sandboxInput is the sandbox of a program started here, in the pinned
// project or with "" the one this folder is in (sandboxInputAt).
func sandboxInput(pinned string) sandbox.Input {
	return sandboxInputAt(cwd(), pinned)
}

// sandboxInputAt is the sandbox of a program started in dir, in the pinned
// project or with "" the one dir is in: the project's areas, and what the
// settings and the integrations add. Jhon's own files are named by the code
// that owns each: the settings file (and its folder, unless JHON_SETTINGS
// names a file elsewhere), the state folder that holds the grants and
// the modes, and Jhon's source checkout (sourceCheckout). The guard hook
// probes with the same one (hook.SandboxInput): telemetry is an
// integration the hooks never import (T55).
func sandboxInputAt(dir, pinned string) sandbox.Input {
	return sandboxInputOf(sandbox.Current(dir, pinned))
}

// sandboxInputOf is sandboxInputAt for in, the project's areas already read
// (sandbox.Current, sandbox.NoProject).
func sandboxInputOf(in sandbox.Input) sandbox.Input {
	in.AllowWrite = settings.Paths("sandbox.allow_write")
	// Settings that cannot be read give no folder: a kept line's note says
	// why (L1731).
	if _, err := settings.Load(settings.Path(), os.LookupEnv); err != nil {
		in.SettingsProblem = err.Error()
	}
	in.DeployTools = settings.Names("sandbox.deploy_tools")
	in.Protected = []string{settings.Path(), filepath.Dir(grant.Dir())}
	if os.Getenv("JHON_SETTINGS") == "" {
		in.Protected = append(in.Protected, filepath.Dir(settings.Path()))
	}
	if source := sourceCheckout(in); source != "" {
		in.Protected = append(in.Protected, source)
	}
	in.Telemetry = telemetry.Dir()
	in.Registry = runRegistry().Dir
	in.Docker = settings.On("sandbox.docker")
	// A cache or store that holds one of Jhon's own paths where a sandboxed
	// command could change it is not bound writable (T250 A6).
	in.Kept = keptOwn(in)
	return in
}

// sourceCheckout is Jhon's source checkout when the sandbox of in keeps it
// read-only, else "": the roots' Source (release.Locate: the checkout run
// directly, JHON_SOURCE, or the one `jhon sync` recorded), unless it is the
// project itself. A linked worktree of it is another project: its main
// worktree is writable there, and the checkout would be with it (T128f
// slice 7, L1367 B1). Its git folder stays writable inside it: the
// worktree commits through it.
func sourceCheckout(in sandbox.Input) string {
	source, _, ok := in.Stat(release.Locate().Source)
	if !ok {
		return ""
	}
	if len(in.Roots) > 0 {
		if top, _, ok := in.Stat(in.Roots[0]); ok && top == source {
			return ""
		}
	}
	return source
}

// sandboxProject is the project `jhon sandbox run` takes from the working
// directory: the folder that holds `.git` (project.ReadRepo), or "" in no
// repository. It is what `jhon sandbox status` names and what `jhon start`
// pins for the session (sandbox.ProjectEnv).
//
// The project's code reads the folder through every link, so a concurrent
// run that swaps a folder on the way at that moment names another one, the
// home's (T248 L4's second verify): the answer is taken only when it is,
// by device and inode, this folder or one above it (sandbox.HereProject),
// read again a few times, else none, so pi and `jhon start` pin nothing
// rather than a folder the swap chose.
func sandboxProject() string {
	for range 5 {
		if top := project.ReadRepo(cwd()).Top; sandbox.HereProject(top) {
			return top
		}
	}
	return ""
}
