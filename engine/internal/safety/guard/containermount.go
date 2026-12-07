package guard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// Container mounts of Jhon's folders, the runtimes', the home and / (T293
// U5, S10; odd/tasks/t293-design.md Class 6, the owner's choice L107). A
// docker, podman or nerdctl line runs outside the sandbox (its line of its
// own) or reaches a daemon that does, so a container reads and writes what
// its mounts name, whatever the sandbox keeps read-only. Read by the same
// reader as T287's credential mounts (mountSource):
//
//   - a mount of Jhon's own folders or the runtimes' (jhonFolders: the
//     settings, the state with the grants and modes, the install with its
//     releases, the binary, ~/.claude, ~/.pi, and their XDG and variable
//     equivalents), of a folder inside one, or of a folder between the home
//     and one (~/.config, ~/.local) is refused in every mode for every
//     caller, read-only too: the container would read the grants and
//     settings, or change them, the install or the runtimes' guards;
//   - a read-write mount of the home or of a folder above it (/, /home) is
//     an outside write: an ask of the outside-write class, which the
//     owner's grant or a mode that covers it passes, and which is refused
//     with the owner's commands where nobody can be asked;
//   - read-only, the home or / passes, as does any other mount (the
//     project, a folder under it, a named volume) and a source the guard
//     cannot resolve (`$(pwd)`).

// mountAltJhon is the fix of a refused mount of Jhon's folders.
const mountAltJhon = "mount the project folder or a folder under it instead (-v ./<folder>:/<dst>); Jhon's and the runtimes' folders are never mounted into a container, read-only included"

// containerMounts are the findings of the mounts p's run or create names
// (containerRunners), read in st's directory.
func containerMounts(name string, args []string, ctx *Ctx, vars map[string]string, st *State) []Finding {
	if !containerRunners[name] {
		return nil
	}
	var out []Finding
	add := func(f Finding) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	judge := func(src string, ro bool) {
		abs := pathOf(src, st.Dir, ctx, vars)
		if abs == "" {
			return
		}
		abs = filepath.Clean(followLinks(abs, st))
		real := project.Realish(abs)
		mount := name + " mounts " + src
		if f := jhonFolderOf(abs, real, ctx.Home); f != "" {
			is := " is Jhon's own or a runtime's folder"
			if !project.Within(abs, f) && !project.Within(real, f) {
				is = " holds Jhon's own or a runtime's folder, " + f
			}
			add(Finding{Level: "deny", What: mount, Alt: mountAltJhon,
				Why: name + " runs outside the sandbox, and " + src + is + ": the container would read the grants and settings, or change them, Jhon's install or the runtimes' guards"})
			return
		}
		if !ro && aboveOrAt(ctx.Home, abs, real) {
			f := ask("outside-write", mount+" read-write into a container, which writes there outside the sandbox")
			f.Alt = "mount the project folder, or mount it read-only (-v " + src + ":<dst>:ro, or --mount type=bind,source=" + src + ",target=<dst>,readonly)"
			add(f)
		}
	}
	// `volume create --opt device=<path>` prepares a mount of that host
	// folder, which a later `-v <name>:…` mounts (B5).
	if i := slices.Index(args, "volume"); i >= 0 && at(args, i+1) == "create" {
		if dev, ro := volumeDevice(args[i+2:]); dev != "" {
			judge(dev, ro)
		}
		return out
	}
	running := false
	for k := 0; k < len(args); k++ {
		running = running || args[k] == "run" || args[k] == "create"
		src, ro, skip, ok := mountSource(args, k)
		if !ok {
			continue
		}
		host := hostMount(args, k)
		k += skip
		if !running || src == "" || !host {
			continue
		}
		judge(src, ro)
	}
	return out
}

// volumeDevice is the host folder `volume create`'s options bind (--opt,
// -o, glued or after `=`: device=<path>), and whether its o= options make it
// read-only; "" when it names none.
func volumeDevice(args []string) (string, bool) {
	dev, ro := "", false
	for k := 0; k < len(args); k++ {
		a, v := args[k], ""
		switch {
		case a == "--opt" || a == "-o":
			v = at(args, k+1)
			k++
		case strings.HasPrefix(a, "--opt="):
			v = a[len("--opt="):]
		case strings.HasPrefix(a, "-o") && len(a) > 2:
			v = a[2:]
		default:
			continue
		}
		n, val, _ := strings.Cut(v, "=")
		switch n {
		case "device":
			if val != "" && strings.ContainsAny(val[:1], "/.~$") {
				dev = val
			}
		case "o":
			ro = ro || slices.Contains(strings.Split(val, ","), "ro")
		}
	}
	return dev, ro
}

// hostMount is whether the mount at args[k] names a host path: a --mount,
// or a -v/--volume whose value has a container path after a colon (`-v
// /data` alone is an anonymous volume at /data inside the container).
func hostMount(args []string, k int) bool {
	a := args[k]
	v := ""
	switch {
	case a == "-v" || a == "--volume":
		if k+1 < len(args) {
			v = args[k+1]
		}
	case strings.HasPrefix(a, "--volume="):
		v = a[len("--volume="):]
	case strings.HasPrefix(a, "--mount"):
		return true
	case strings.HasPrefix(a, "-v"):
		v = strings.TrimPrefix(a[2:], "=")
	}
	return strings.Contains(v, ":")
}

// aboveOrAt is whether the home is at or below abs (or its real path):
// the home itself, /, /home.
func aboveOrAt(home, abs, real string) bool {
	return home != "" && (project.Within(home, abs) || project.Within(project.Realish(home), real))
}

// jhonFolderOf is the folder of Jhon's or the runtimes' that a mount of abs
// (real: its real path) exposes, "" for none: abs is in one, or lies
// between it and the home (a folder above the home takes the home's rule).
func jhonFolderOf(abs, real, home string) string {
	for _, f := range jhonFolders(home) {
		for _, p := range []string{abs, real} {
			if project.Within(p, f) {
				return f
			}
			if project.Within(f, p) && !aboveOrAt(home, p, p) {
				return f
			}
		}
	}
	return ""
}

// jhonFolders are Jhon's own folders and the runtimes' under home, and
// where the variables move them: the settings (JHON_SETTINGS's file,
// $XDG_CONFIG_HOME/jhon), the state with the grants and modes
// ($XDG_STATE_HOME/jhon), the install and its releases ($XDG_DATA_HOME/jhon),
// the binary (~/.local/bin/jhon), Claude Code's (~/.claude,
// CLAUDE_CONFIG_DIR) and pi's (~/.pi, PI_CODING_AGENT_DIR).
func jhonFolders(home string) []string {
	var out []string
	if home != "" {
		for _, r := range []string{".config/jhon", ".local/state/jhon", ".local/share/jhon", ".local/bin/jhon", ".claude", ".pi"} {
			out = append(out, filepath.Join(home, r))
		}
	}
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		if d := os.Getenv(v); filepath.IsAbs(d) {
			out = append(out, filepath.Join(d, "jhon"))
		}
	}
	for _, v := range []string{"JHON_SETTINGS", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR"} {
		if d := os.Getenv(v); filepath.IsAbs(d) {
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}
