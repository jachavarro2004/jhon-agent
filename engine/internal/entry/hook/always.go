package hook

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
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
// guards judge (shell/lib/guards/guards.ts, shell/CONTRACT.md), RuntimePi its
// value: Claude Code's payloads carry no such field.
const (
	RuntimeKey = "jhon_runtime"
	RuntimePi  = "pi"
)

// classAsk is one class an ask names and the repository it targets.
type classAsk struct{ cls, root string }

type askScope struct {
	Class         string       `json:"class"`
	TimedRoot     string       `json:"timedRoot,omitempty"`
	SessionFolder string       `json:"sessionFolder,omitempty"`
	Always        *alwaysScope `json:"always,omitempty"`
}

type alwaysScope struct {
	Root   string `json:"root"`
	Folder string `json:"folder,omitempty"`
	Owner  string `json:"owner"`
}

// askDisplay prepares the wording and optional scope after a guard has decided to ask.
func askDisplay(p Payload, cwd, reason string, asks []classAsk, folders []string) (string, *askScope) {
	if p.Str(RuntimeKey) != RuntimePi {
		return reason + alwaysLine(cwd, asks, folders), nil
	}
	if !filepath.IsAbs(p.Str("cwd")) {
		return reason, nil // Never offer a grant from the hook's fallback cwd.
	}
	return reason, piAskScope(p, cwd, asks, folders)
}

func piAskScope(p Payload, cwd string, asks []classAsk, folders []string) *askScope {
	own := project.Root(cwd)
	var a classAsk
	var folder string
	switch {
	case len(asks) == 0 && len(folders) > 0:
		folder = folders[0]
		if folder == "" || slices.ContainsFunc(folders, func(f string) bool { return f != folder }) {
			return nil
		}
		a = classAsk{"outside-write", own}
		if own == "" {
			if f, err := grant.SessionFolder(cwd); err == nil && grant.SessionIDError(p.Str("session_id")) == nil && grant.CoversWrite(f, folder) {
				return &askScope{Class: a.cls, SessionFolder: f}
			}
			return nil
		}
	case len(asks) > 0 && len(folders) == 0:
		a = asks[0]
		if a.cls == "outside-write" || slices.ContainsFunc(asks, func(other classAsk) bool { return other != a }) {
			return nil
		}
	default:
		return nil
	}
	if !slices.Contains(grant.Classes, a.cls) || !filepath.IsAbs(a.root) || own == "" {
		return nil
	}
	s := &askScope{Class: a.cls}
	if root := grant.Root(a.root); root == grant.Root(own) { // Keep the existing timed project's reach.
		s.TimedRoot = root
	}
	if root := alwaysProject(a); root != "" {
		var err error
		if folder != "" {
			folder, err = grant.AlwaysFolderFor(root, folder)
		}
		if _, bad := typed.Unfit(root, folder); err == nil && !bad {
			cmd := "jhon grant " + a.cls + " --always --root " + typed.Word(root)
			if folder != "" {
				cmd += " --folder " + typed.Word(folder)
			}
			s.Always = &alwaysScope{root, folder, typed.Code(cmd)}
		}
	}
	if s.TimedRoot == "" && s.Always == nil {
		return nil
	}
	return s
}

// alwaysProject is the validated project for a class that admits always.
func alwaysProject(a classAsk) string {
	if grant.AlwaysError(a.cls) != nil || !slices.Contains(grant.Classes, a.cls) || a.root == "" || a.root == guard.UnknownRoot {
		return ""
	}
	return workspace.Project(a.root)
}

// alwaysLine is the line a Claude Code ask in a session in cwd ends with
// (askDisplay): what the owner runs for "always" (T274a, L222), which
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
		case a.cls == "outside-write":
			continue
		}
		p := alwaysProject(a)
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
