// T293 U5 (S10, odd/tasks/t293-design.md Class 6; the owner's choice L107:
// "Rechazar las de Jhon; home o / con escritura se juzga"): a docker,
// podman or nerdctl line runs outside the sandbox, so a container it
// starts reads and writes what it mounts. A mount of Jhon's own folders or
// the runtimes' (settings, state, install and releases, the binary, ~/.claude,
// ~/.pi, a folder between the home and one of them) is refused in every mode
// for every caller, read-only too; a read-write mount of the home or of a
// folder above it is an outside write, judged as one (asked where the owner
// can answer, refused with the owner's commands where nobody can, passed
// with a note by a mode that covers outside-write); read-only, it passes; a
// mount of the project passes as before.

package guards

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// mountCallers are the callers a line is judged for: the top level that
// can be asked, the top level that cannot (bypassPermissions), a sub-agent,
// and pi's top level (the guard scoped to every agent).
var mountCallers = map[string]sgOpts{
	"top-default": top(),
	"top-bypass":  {top: true, mode: ptr("bypassPermissions")},
	"subagent":    {},
	"pi":          {top: true, owner: ptr("*")},
}

// jhonMounts are mounts of Jhon's or the runtimes' folders, in every
// spelling the guard reads (T287's): -v spaced, glued and after =,
// --volume spaced and after =, --mount spaced and after =, source= and
// src=, read-only and not, by ~, $HOME and the path, for docker, podman,
// nerdctl and compose run.
var jhonMounts = []string{
	"docker run --rm -v <H>/.config/jhon:/c alpine true",
	"docker run --rm -v<H>/.local/share/jhon:/j:ro alpine true",
	"docker run --rm -v=<H>/.local/state/jhon:/s alpine true",
	"docker run --rm --volume <H>/.claude:/c:ro alpine true",
	"docker run --rm --volume=~/.pi:/p alpine true",
	"docker create --mount type=bind,source=<H>/.local/share/jhon/releases,target=/r alpine",
	"docker run --rm --mount=type=bind,src=$HOME/.local/bin/jhon,dst=/j,readonly alpine true",
	"docker run --rm -v ~/.config:/c alpine true",
	"podman run --rm -v ~/.claude/agents:/a alpine true",
	"nerdctl create -v $HOME/.pi/agent:/a alpine",
	"docker compose run --rm -v <H>/.config/jhon:/c app true",
}

// homeMounts are read-write mounts of the home or a folder above it.
var homeMounts = []string{
	"docker run --rm -v <H>:/h alpine true",
	"docker run --rm -v $HOME:/h alpine true",
	"docker run --rm -v ~/:/h:rw alpine true",
	"docker run --rm --volume=/:/host alpine true",
	"podman run --rm --mount type=bind,source=/,target=/host alpine true",
	"nerdctl run --rm -v <SCRATCH>:/s alpine true",
}

// passingMounts pass for every caller in normal mode: the same mounts
// read-only, the project and a folder under it, a named volume.
var passingMounts = []string{
	"docker run --rm -v <H>:/h:ro alpine true",
	"docker run --rm -v ~:/h:ro,z alpine true",
	"docker run --rm --mount type=bind,source=/,target=/host,readonly alpine true",
	"podman run --rm --mount=type=bind,src=$HOME,dst=/h,ro=true alpine true",
	"docker run --rm -v <P>:/app alpine true",
	"docker run --rm -v ./src:/src alpine true",
	"docker run --rm -v data:/data alpine true",
}

func mountSG(t *testing.T) (sgEnv, func(string) string) {
	t.Helper()
	s, x := handedSG(t)
	return s, func(c string) string { return x(s.expand(c)) }
}

func TestT293AMountOfJhonsOrTheRuntimesFoldersIsRefusedEverywhere(t *testing.T) {
	t.Parallel()
	s, x := mountSG(t)
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		code(t, support.Jhon(t, s.p, s.env, "mode", mode), 0, "mode "+mode)
		for _, line := range jhonMounts {
			for who, o := range mountCallers {
				r := s.bash(t, x(line), o)
				if r.Code != 2 || !strings.Contains(r.Stderr, "Jhon's own or a runtime's folder") || !strings.Contains(r.Stderr, "mount the project folder or a folder under it") {
					t.Errorf("%s, %s, %s: exit %d, want the refusal with its fix: %s%s", mode, who, line, r.Code, r.Stdout, r.Stderr)
				}
			}
		}
	}
}

func TestT293AReadWriteMountOfTheHomeIsAnOutsideWrite(t *testing.T) {
	t.Parallel()
	s, x := mountSG(t)
	for _, line := range homeMounts {
		r := s.bash(t, x(line), top())
		if why := askedWhy(t, r.Stdout, line); r.Code != 0 || !strings.HasPrefix(why, "outside-write: ") || !strings.Contains(why, "read-write") {
			t.Errorf("top-default, %s: exit %d, ask %q; want the outside-write ask", line, r.Code, why)
		}
		r = s.bash(t, x(line), s.pi())
		if why := askedWhy(t, r.Stdout, line); r.Code != 0 || !strings.HasPrefix(why, "outside-write: ") {
			t.Errorf("pi, %s: exit %d, ask %q; want the outside-write ask", line, r.Code, why)
		}
		for who, o := range map[string]sgOpts{"top-bypass": mountCallers["top-bypass"], "subagent": {}} {
			r := s.bash(t, x(line), o)
			if r.Code != 2 || !strings.Contains(r.Stderr, "jhon grant outside-write") || !strings.Contains(r.Stderr, "mount the project folder, or mount it read-only") {
				t.Errorf("%s, %s: exit %d, want the refusal with the owner's grant and the fix: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	for _, mode := range []string{"yolo", "super-yolo"} {
		code(t, support.Jhon(t, s.p, s.env, "mode", mode), 0, "mode "+mode)
		for _, line := range homeMounts {
			for who, o := range mountCallers {
				r := s.bash(t, x(line), o)
				if d, _, _ := decision(t, r.Stdout); r.Code != 0 || d == "ask" || d == "deny" || !strings.Contains(r.Stdout, mode+" mode") {
					t.Errorf("%s, %s, %s: exit %d, want it passed with the mode's note: %s%s", mode, who, line, r.Code, r.Stdout, r.Stderr)
				}
			}
		}
	}
	// The owner's grant covers it as it covers T273b's outside writes.
	code(t, support.Jhon(t, s.p, s.env, "mode", "normal"), 0, "mode normal")
	s.grant(t, "outside-write", "", 30, nil)
	for _, line := range homeMounts {
		if r := s.bash(t, x(line), sgOpts{}); r.Code != 0 {
			t.Errorf("subagent with the outside-write grant, %s: exit %d: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// PRESERVE: a read-only mount of the home or of /, the project, a folder
// under it and a named volume pass as before, for every caller.
func TestT293ReadOnlyAndProjectMountsPass(t *testing.T) {
	t.Parallel()
	s, x := mountSG(t)
	for _, line := range passingMounts {
		for who, o := range mountCallers {
			r := s.bash(t, x(line), o)
			if d, _, _ := decision(t, r.Stdout); r.Code != 0 || d == "ask" || d == "deny" {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

// pi is pi's top level: the guard scoped to every agent, the dialog asking.
func (s sgEnv) pi() sgOpts { return mountCallers["pi"] }
