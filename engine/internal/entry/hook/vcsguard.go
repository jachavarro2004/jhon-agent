package hook

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// VCSGuard is the PreToolUse guard for the file-writing tools (Edit, Write,
// NotebookEdit):
// no one writes a part of a git folder that changes what runs later or
// moves history without git (guard.GitWriteWhy, T273), another VCS
// directory or the grants directory, no agent writes
// Claude Code settings, and a write outside the project (the session's
// working set, workspace.WorkingSet, T281) is the
// outside-write ASK class, which the owner's yolo or super-yolo mode passes
// with a note: the sandbox wraps Bash only (T161, L1420). A jhon-scout agent's
// write beyond its record runs with a note (a refusal until T153). Fail
// closed.
func VCSGuard(args []string, io IO) int {
	scoped, name, rest := owner(args)
	var names []string
	for _, n := range rest {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			names = append(names, n)
		}
	}
	var p Payload
	block := func(reason string) int {
		// One line of words: a path, a command or a name in it shows its
		// controls and line ends escaped (typed.Shown, T317).
		fmt.Fprintf(io.Err, "vcs-guard: %s\n%s", typed.Shown(reason), staleNote(p))
		return 2
	}
	p, ok := read(io.In)
	if !ok {
		return block("hook payload is not valid JSON")
	}
	if scoped && name == "" {
		return block("--agent was given without an agent name" + renderRepair)
	}
	if othersCall(scoped, name, p) {
		return 0
	}
	if len(names) == 0 {
		return block("no VCS directory names were given" + renderRepair)
	}
	tool, paths, isWrite := writes(p)
	if !isWrite {
		return 0
	}
	if len(paths) == 0 {
		return block(fmt.Sprintf("%s call names no file", tool))
	}
	var notes []string
	// The jhon-scout agent writes only its change's record (T123); another
	// write runs with a note.
	if caller(name, p) == guard.ExploreAgent {
		for _, raw := range paths {
			if abs := project.Resolve(p.Cwd(), raw); !exploreMayWrite(p.Cwd(), abs) {
				notes = append(notes, fmt.Sprintf("%s; %s of %s is outside it: return what you found to the orchestrator instead of writing it.", guard.ExploreScope, tool, abs))
			}
		}
	}
	var asks, folders []string
	var other []classAsk
	var passed []modePass
	for _, raw := range paths {
		switch verdict, why, pass := vcsJudge(p, tool, raw, names); verdict {
		case vcsRefuse:
			return block(why)
		case vcsAsk:
			other = append(other, classAsk{}) // No grant covers this ask.
			asks = append(asks, why)
		case vcsAskOutside:
			asks = append(asks, why)
			folders = append(folders, writeFolder(project.Resolve(p.Cwd(), raw)))
		case vcsMode:
			passed = append(passed, pass)
		}
	}
	if len(asks) > 0 {
		reason, scope := askDisplay(p, p.Cwd(), typed.Shown(strings.Join(asks, "; ")), other, folders)
		fmt.Fprintln(io.Out, askJSON(reason, scope))
		return 0
	}
	// The mode's note and the advisories are one answer, opened once by
	// modeNotePrefix.
	var byMode bytes.Buffer
	passByMode(IO{io.In, &byMode, io.Err}, p, "vcs-guard", passed)
	if note, ok := noteOf(byMode.Bytes()); ok {
		notes = append([]string{strings.TrimPrefix(note, modeNotePrefix)}, notes...)
	}
	if len(notes) > 0 {
		fmt.Fprint(io.Out, noteJSON(modeNotePrefix+strings.Join(notes, "; ")))
	}
	return 0
}

type vcsVerdict int

const (
	vcsAllow vcsVerdict = iota
	vcsAsk
	vcsAskOutside
	vcsRefuse
	// vcsMode is an ask the owner's mode passes.
	vcsMode
)

// vcsJudge is vcs-guard's verdict on one written path, and its reason: the
// ask's text or the refusal's; or what the owner's mode passed, with that
// mode and its class.
func vcsJudge(p Payload, tool, raw string, names []string) (vcsVerdict, string, modePass) {
	var none modePass
	cwd := p.Cwd()
	abs := project.Resolve(cwd, raw)
	real := project.Realish(abs)
	// From here on raw is only said: in words (T317).
	raw = typed.Shown(raw)
	// A git folder is judged by what the write changes there (T273); the
	// other VCS directories are written by no one.
	hit := func(path string) string {
		for _, seg := range strings.Split(path, string(filepath.Separator)) {
			if s := strings.ToLower(seg); s != ".git" && slices.Contains(names, s) {
				return seg
			}
		}
		return ""
	}
	found := hit(abs)
	if found == "" {
		found = hit(real)
	}
	if found != "" {
		return vcsRefuse, fmt.Sprintf("%s is inside a VCS directory (%s); no one writes there through %s. Ask the owner to make the intended change using the version control system's own tools, not a file tool.", raw, found, tool), none
	}
	if why := guard.GitWriteWhy(abs); why != "" && slices.Contains(names, ".git") {
		return vcsRefuse, fmt.Sprintf("%s of %s: %s", tool, raw, why), none
	}
	if grant.InGrants(abs) {
		return vcsRefuse, raw + " is inside the grants directory; a grant is the owner's act (`! jhon grant` in Claude Code, /jhon:grants in pi), never a write", none
	}
	if project.IsClaudeSettings(abs) {
		why := fmt.Sprintf("%s of %s changes Claude Code settings, which configure the guards", tool, raw)
		if m, ok := modeFor(project.Root(cwd), "", "settings"); ok {
			return vcsMode, "", modePass{m, "settings", why}
		}
		if canAsk(p) {
			return vcsAsk, "settings: " + why + ". Approve this write only if you intend the settings change.", none
		}
		return vcsRefuse, why + "; no agent writes them. Ask the owner to apply the intended change to that settings file in their own terminal. Describe the change without including settings values.", none
	}

	home := project.Realish(project.Home())
	// The session's working set is the project (T281).
	allowed := append(append(workspace.WorkingSet(cwd).Roots(), project.TmpRoots()...), filepath.Join(home, ".claude"), filepath.Join(home, ".cache"))
	for _, r := range allowed {
		if project.Within(real, r) || project.Within(real, project.Realish(r)) {
			return vcsAllow, "", none
		}
	}
	root := project.Root(cwd)
	if by, _ := outsideWriteCovered(p, cwd, abs, ""); by == coveredByGrant || by == coveredBySession || by == coveredByAlways {
		return vcsAllow, "", none
	}
	shown := root
	if shown == "" {
		shown = "no project root: " + project.Realish(cwd) + " is not a git repository"
	}
	what := fmt.Sprintf("%s of %s lands outside the project (%s) and the scratch roots", tool, raw, typed.Shown(shown))
	// A sibling that joined a workspace whose primary does not list it is
	// said, with the entry that lists it (T281).
	if u, ok := workspace.UnlistedAt(real); ok {
		what += "; " + u.Note()
	}
	if by, pass := outsideWriteCovered(p, cwd, abs, what); by == coveredByMode {
		return vcsMode, "", pass
	}
	if canAsk(p) {
		return vcsAskOutside, "outside-write: " + what, none
	}
	if root == "" {
		return vcsRefuse, what + ". outside-write needs the owner's authorization, and a folder that is no git repository takes no grant for a while: ask the owner, who runs the write, or answers yes for the session when pi asks at the top level.", none
	}
	return vcsRefuse, what + ". " + grantHint("outside-write"), none
}

// How the owner covers a write outside the session's working set
// (outsideWriteCovered).
const (
	coveredByGrant   = "grant"
	coveredBySession = "session"
	coveredByMode    = "mode"
	// coveredByAlways is the owner's outside-write always for a folder
	// that holds the write (T274a).
	coveredByAlways = "always"
)

// outsideWriteCovered is what of the owner's covers a write to abs outside
// the session's working set from a session in cwd, one rule for the Edit
// and Write tools and for a Bash line the sandbox opens a folder for
// (T273b): a live outside-write grant of the session's project
// (coveredByGrant); the project's outside-write always for a folder that
// holds the write (coveredByAlways); in a folder that is no project, the owner's yes for
// this session (coveredBySession); the session's mode, yolo or super-yolo
// (coveredByMode, with the pass for what); "" when nothing does.
func outsideWriteCovered(p Payload, cwd, abs, what string) (string, modePass) {
	root := project.Root(cwd)
	if grant.Live(root, "outside-write") {
		return coveredByGrant, modePass{}
	}
	if alwaysCoversWrite(cwd, abs) != "" {
		return coveredByAlways, modePass{}
	}
	// A folder that is no project: the owner's yes for this session covers it.
	if f := grant.SessionGranted(cwd, p.Str("session_id")); root == "" && grant.CoversWrite(f, abs) {
		return coveredBySession, modePass{}
	}
	if m, ok := modeFor(root, "", "outside-write"); ok {
		return coveredByMode, modePass{m, "outside-write", what}
	}
	return "", modePass{}
}

// exploreMayWrite is whether explore, working in cwd, may write abs: both
// the path it gave and that path's real one (symlinks resolved, a
// not-yet-existing file through its deepest existing ancestor) are a
// change's record right under cwd's project root (T123).
func exploreMayWrite(cwd, abs string) bool {
	root := project.Root(cwd)
	if root == "" {
		return false
	}
	given := guard.ExploreMayWrite(abs, root)
	// The root as cwd spells it, when cwd reaches it through a symlink.
	if c := filepath.Clean(project.Resolve("", cwd)); !given {
		if rel, err := filepath.Rel(root, project.Realish(c)); err == nil && (rel == "." || strings.HasSuffix(c, string(filepath.Separator)+rel)) {
			lexical := c
			if rel != "." {
				lexical = filepath.Clean(strings.TrimSuffix(c, rel))
			}
			given = lexical != root && guard.ExploreMayWrite(abs, lexical)
		}
	}
	return given && guard.ExploreMayWrite(project.Realish(abs), root)
}
