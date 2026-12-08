package hook

import (
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// The mode and the grants open the sandbox (T273b, odd/tasks/phase2-guards.md
// S6, the owner's decisions of L23). With sandbox.mode on, for a Bash line
// that runs in the sandbox, safety-guard reads the paths the line writes
// or removes (guard.ClassifyWrites: a filter of its shell forms; any other
// write still fails in the sandbox with its note). Each one the sandbox
// keeps read-only, whose nearest existing folder the fence lets open
// (sandbox.OpeningFor), is an opening: covered by the owner's outside-write
// grant, his yes for the session or his mode (outsideWriteCovered; a
// removal by what passes destroy), the line runs with `jhon sandbox run
// --also-write <folder>` for exactly those folders, with a note and, for a
// mode, the audit's record; not covered, it is asked where the owner can
// be asked, and refused with his commands where nobody can. The ask in
// place and its scopes are T274's.

// opening is a folder the sandbox opens for one write of the line.
type opening struct {
	folder string
	w      guard.Write
}

// sandboxOpenings are the openings of command, run in cwd, among writes:
// none with the sandbox off, for a line that runs outside the sandbox, or
// when every write lands inside the session's working set or scratch (as
// ctx, the guard's context, reads them), or in a folder the fence does not
// open (the line then runs as before). Nothing of the sandbox is read for
// a line with no write elsewhere.
func sandboxOpenings(ctx *guard.Ctx, cwd, command string, writes []guard.Write) []opening {
	var candidates []guard.Write
	for _, w := range writes {
		holds := func(r string) bool { return project.Within(w.Path, r) || project.Within(project.Realish(w.Path), r) }
		// The worktrees last: they are listed only for a write no other area holds (T276).
		if strings.HasPrefix(w.Path, "/dev/") || strings.HasPrefix(w.Path, "/proc/") ||
			slices.ContainsFunc(slices.Concat(ctx.Roots, ctx.Scratch), holds) || slices.ContainsFunc(ctx.Worktrees(), holds) {
			continue
		}
		candidates = append(candidates, w)
	}
	if len(candidates) == 0 {
		return nil
	}
	in, runs := sandboxRunsLine(cwd, command)
	if !runs {
		return nil
	}
	var out []opening
	for _, w := range candidates {
		if folder, _ := sandbox.OpeningFor(in, w.Path); folder != "" {
			out = append(out, opening{folder, w})
		}
	}
	return out
}

// sandboxRunsLine is the sandbox a Bash line started in cwd runs in, and
// whether it runs inside it: sandbox.mode on (the owner's value, else
// sandbox.Mode's default) and the work profile (sandbox.ProfileIn), in the
// project the session pinned or, with none, in none.
func sandboxRunsLine(cwd, command string) (sandbox.Input, bool) {
	folder, _ := sandbox.ProjectFolder(os.Getenv(sandbox.ProjectEnv))
	var built *sandbox.Input
	current := func() sandbox.Input {
		if built == nil {
			in := SandboxInput(cwd, folder)
			if folder == "" {
				in = sandbox.NoProject(in)
			}
			built = &in
		}
		return *built
	}
	if sandbox.Mode(sandboxHost(), current).Mode != "on" {
		return sandbox.Input{}, false
	}
	in := current()
	return in, sandbox.ProfileIn(in, command) == sandbox.Work
}

// sandboxOpened are the folders the hook opens for the line it judged,
// by its command and working folder: safety-guard sets them, pre-tool,
// in the same process, hands them to the run (sandboxWrap, pi's
// jhonAlsoWrite). Never a command's own words.
var sandboxOpened = map[string][]string{}

// openedKey is the key of a line in sandboxOpened.
func openedKey(cwd, command string) string { return cwd + "\x00" + command }

// openedFor are the folders the hook opened for the Bash call of payload.
func openedFor(p Payload) []string {
	command, _ := p.Obj("tool_input")["command"].(string)
	return sandboxOpened[openedKey(p.Str("cwd"), command)]
}

// alsoWriteKey is the field of pre-tool's answer that carries the folders
// to pi's shell (shell/lib/guards/guards.ts): pi builds the run's argv itself.
const alsoWriteKey = "jhonAlsoWrite"

// withAlsoWrite is a hook answer with the folders under alsoWriteKey in
// its hookSpecificOutput; the answer itself when there is none to add or
// it cannot be read.
func withAlsoWrite(answer []byte, folders []string) []byte {
	if len(folders) == 0 {
		return answer
	}
	var j map[string]map[string]any
	if json.Unmarshal(answer, &j) != nil || j["hookSpecificOutput"] == nil {
		return answer
	}
	j["hookSpecificOutput"][alsoWriteKey] = folders
	return append([]byte(marshal(j)), '\n')
}

// openNote is the note of a line the sandbox opens folders for.
func openNote(folders []string, by []string) string {
	note := modeNotePrefix + "the sandbox opens " + strings.Join(folders, ", ") + " for writing for this line only"
	if len(by) > 0 {
		note += ", by " + strings.Join(by, " and ")
	}
	return note
}

// openRefusal is the refusal of writes no owner's grant, setting or mode
// covers, with nobody to ask: the owner's commands, the narrowest first,
// and what the agent can do instead.
func openRefusal(cwd string, whats, folders []string) string {
	own := project.Root(cwd)
	add := strings.Join(slices.Concat(allowWriteNow(), folders), ",")
	var ways []string
	if own != "" {
		ways = append(ways, "`jhon grant outside-write --for 30m` in "+own+" (this project's lines, for a while)")
	} else {
		ways = append(ways, "a yes for this session when pi asks at the top level (a folder that is no git repository takes no grant)")
	}
	ways = append(ways, typed.Code("jhon settings set sandbox.allow_write "+typed.Word(add), add)+" (always)")
	if own != "" {
		ways = append(ways, "`jhon mode yolo` in "+own+" (every outside write of this project)")
	}
	return "outside-write: " + strings.Join(whats, "; ") + ". With the sandbox on, the owner's grant, setting or mode opens such a folder for the line; nothing of the owner's covers it and nobody can be asked here. The owner opens it with, narrowest first: " +
		strings.Join(ways, ", or ") + ". Instead, write inside the session's working set, or to scratch ($TMPDIR, /tmp)."
}

// allowWriteNow is sandbox.allow_write as the settings write it now; none
// when they cannot be read.
func allowWriteNow() []string {
	vals, err := settings.Load(settings.Path(), os.LookupEnv)
	if err != nil {
		return nil
	}
	v, _ := settings.Find(vals, "sandbox.allow_write")
	list, _ := v.Value.([]string)
	return list
}

// destroyCovered is whether a removal the session in cwd makes passes
// without asking: a live destroy grant of its project, or its mode.
func destroyCovered(cwd string) bool {
	own := project.Root(cwd)
	if own != "" && grant.Live(own, "destroy") {
		return true
	}
	_, ok := modeFor(own, own, "destroy")
	return ok
}
