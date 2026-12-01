package hook

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workspace"
)

// granted is whether the owner's grant covers an ask of cls targeting
// root: a live grant for a while of its project (grant.Live), or his
// always grant of the class for the project root belongs to
// (workspace.Project: a worktree's main checkout, a member's primary;
// T274a). outside-write's always is per folder (alwaysCoversWrite).
func granted(root, cls string) bool {
	if grant.Live(root, cls) {
		return true
	}
	return root != "" && root != guard.UnknownRoot && grant.Always(workspace.Project(root), cls)
}

// alwaysCoversWrite is the folder of the owner's outside-write always, for
// the project of a session in cwd, that holds abs; "" for none.
func alwaysCoversWrite(cwd, abs string) string {
	own := project.Root(cwd)
	if own == "" {
		return ""
	}
	return grant.AlwaysCoversWrite(workspace.Project(own), abs)
}

// RuntimeKey is the payload field pi's shell sets on every call it has the
// guards judge (shell/lib/guards.ts, shell/CONTRACT.md), RuntimePi its
// value: Claude Code's payloads carry no such field. pi shows the ask's
// scopes in its own dialog, whose title is the ask and whose classes it
// reads from it, so its asks carry no always line (T274a).
const (
	RuntimeKey = "jhon_runtime"
	RuntimePi  = "pi"
)

// alwaysFor is alwaysLine for the ask of the call p, "" for pi's.
func alwaysFor(p Payload, cwd string, asks []classAsk, folders []string) string {
	if p.Str(RuntimeKey) == RuntimePi {
		return ""
	}
	return alwaysLine(cwd, asks, folders)
}

// classAsk is one class an ask names and the repository it targets.
type classAsk struct{ cls, root string }

// alwaysLine is the line a Claude Code ask in a session in cwd ends with
// (alwaysFor): what the owner runs for "always" (T274a, L222), which
// Claude Code's own dialog cannot offer: `jhon grant <classes> --always`
// per project the classes target (with --root for one that is not the
// session's), and `jhon grant outside-write --always --folder <folder>` for
// the folders of writes outside it, each with what it covers; then the
// classes that are never always. "" when it offers nothing: a session in no
// project (a folder takes once or this session), or only classes that are
// never always. It holds no "; ", which separates an ask's classes.
func alwaysLine(cwd string, asks []classAsk, folders []string) string {
	own := project.Root(cwd)
	if own == "" {
		return ""
	}
	ownProj := workspace.Project(own)
	var projects, never []string
	byProject := map[string][]string{}
	for _, a := range asks {
		switch {
		case grant.AlwaysError(a.cls) != nil:
			if !slices.Contains(never, a.cls) {
				never = append(never, a.cls)
			}
			continue
		case !slices.Contains(grant.Classes, a.cls) || a.cls == "outside-write" || a.root == "" || a.root == guard.UnknownRoot:
			continue
		}
		p := workspace.Project(a.root)
		if p == "" {
			continue
		}
		if !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
		if !slices.Contains(byProject[p], a.cls) {
			byProject[p] = append(byProject[p], a.cls)
		}
	}
	var parts []string
	for _, p := range projects {
		classes := byProject[p]
		cmd, where := "jhon grant "+strings.Join(classes, " ")+" --always", "this project"
		if p != ownProj {
			cmd, where = cmd+" --root "+typed.Word(p), typed.Shown(p)
		}
		// A project no line can name is named in words (typed.Code, T308).
		parts = append(parts, typed.Code(cmd, p)+" ("+strings.Join(classes, ", ")+" in "+where+")")
	}
	// A folder only as `jhon grant` would take it for this project
	// (grant.AlwaysFolderFor): the ask never offers a line it refuses. A
	// folder no line can name (a control or format character, T308) gets
	// no line but words that name it escaped (typed.Code, T317).
	var shown []string
	for _, f := range folders {
		if f == "" {
			continue
		}
		f, err := grant.AlwaysFolderFor(ownProj, f)
		if err != nil || slices.Contains(shown, f) {
			continue
		}
		shown = append(shown, f)
		parts = append(parts, typed.Code("jhon grant outside-write --always --folder "+typed.Word(f), f)+" (writes in "+typed.Shown(f)+")")
	}
	if len(parts) == 0 {
		return ""
	}
	line := "\nalways, until the owner revokes it: " + strings.Join(parts, ", ")
	if len(never) > 0 {
		tail := " is never always: it is asked each time"
		if len(never) > 1 {
			tail = " are never always: they are asked each time"
		}
		line += ". " + strings.Join(never, ", ") + tail
	}
	return line
}

// writeFolder is the folder an outside-write always would name for a
// write to abs: the nearest existing folder that holds it, by its real
// path; "" for none. alwaysLine judges it.
func writeFolder(abs string) string {
	dir := filepath.Dir(project.Realish(abs))
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
	return dir
}
