package hook

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
)

// confirmedOutsideGit is evidence for refusal wording only. A missing cwd,
// an unreadable parent, or even a damaged worktree or bare-repo marker is
// inconclusive: keep the original advice in those cases.
func confirmedOutsideGit(cwd string) bool {
	if !filepath.IsAbs(cwd) {
		return false
	}
	d, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false
	}
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		return false
	}
	for {
		for _, marker := range []string{".git", "HEAD"} {
			if _, err := os.Lstat(filepath.Join(d, marker)); !os.IsNotExist(err) {
				return false
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return true
		}
		d = parent
	}
}

// SafetyGuard is the one PreToolUse Bash guard for destructive and
// outward-facing effects (safety-guard): a deny refuses, in every mode; an
// ask asks the owner unless a live grant covers it, or the owner's mode for
// its project (`jhon mode`), which passes it with a note whether or not the
// owner can be asked; everything else passes, an advisory's note beside it
// in additionalContext (L1394).
func SafetyGuard(args []string, io IO) int {
	scoped, name, _ := owner(args)
	var p Payload
	block := func(reason string) int {
		// One line of words: a path, a command or a name in it shows its
		// controls and line ends escaped (typed.Shown, T317).
		fmt.Fprintf(io.Err, "safety-guard: %s\n%s", typed.Shown(reason), staleNote(p))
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
	if !shellCall(p) {
		return 0
	}
	command, isStr := p.Obj("tool_input")["command"].(string)
	if !isStr || strings.TrimSpace(command) == "" {
		return block(p.Str("tool_name") + " call carries no command")
	}
	// A sub-agent that ends or is stopped leaves an unbounded wait sleeping
	// forever; the main session hears of its background commands ending.
	// A pi child ends its commands with it (shell/lib/guards/sandbox.ts,
	// endWithAgent, T273) and says how in the environment this guard
	// inherits from it, never a command's (waitEndsWithAgent).
	if strings.TrimSpace(p.Str("agent_id")) != "" && guard.UnboundedWait(command) && !waitEndsWithAgent(command) && !monitorBounded(p) {
		why := "refused: an `until` or `while` loop that sleeps with nothing bounding it. " +
			"A sub-agent that ends or is stopped leaves it running, and only the owner can stop it. "
		if os.Getenv(LinesEndWithAgent) == LinesEndForeground {
			why = "refused: an `until` or `while` loop that sleeps, which this line detaches from its command (in the background, a coprocess, nohup, setsid, disown): " +
				"with the sandbox off, a sub-agent's commands end with it only in the foreground. Run the loop in the foreground with a bound, or start it with the background-job tool (bash_background), whose job ends with the session. "
		}
		return block(why + "Bound the wait: `timeout 600 sh -c '<loop>'`, or `for i in $(seq 1 60); do <check> && break; sleep 10; done`; " +
			"or run the command in the foreground with a timeout.")
	}
	cwd := p.Str("cwd")
	if !filepath.IsAbs(cwd) {
		cwd, _ = os.Getwd()
	}
	ctx := guard.ContextOf(cwd)
	findings, writes := guard.ClassifyWrites(command, ctx)

	var lines, alts, fixes []string
	// A refusal whose words are its own (guard.Finding.Plain, T274a) is not
	// called destructive: when every refusal is one, they are said alone.
	plain := true
	for _, f := range findings {
		if f.Level != "deny" {
			continue
		}
		plain = plain && f.Plain
		if l := f.What + ": " + f.Why; !slices.Contains(lines, l) {
			lines = append(lines, l)
		}
		if f.Alt != "" && !slices.Contains(alts, f.Alt) {
			alts = append(alts, f.Alt)
		}
		if f.Fix != "" && !slices.Contains(fixes, f.Fix) {
			fixes = append(fixes, f.Fix)
		}
	}
	if len(lines) > 0 && plain {
		return block("refused: " + strings.Join(lines, "; ") + ".")
	}
	if len(lines) > 0 {
		instead := ""
		if len(alts) > 0 {
			instead = "Allowed instead: " + strings.Join(alts, "; ") + ". "
		}
		// A fix the finding names (T228: write the command itself).
		for _, f := range fixes {
			instead += f + " "
		}
		return block("refused: " + strings.Join(lines, "; ") + ". This is destructive or irreversible, and never granted to an agent. " +
			instead + "Stop. Describe the intended effect without copying the command or its arguments. If the effect is intended, the owner reviews and runs the operation in their own terminal.")
	}
	// An ask stays open unless a live grant of its class covers the
	// repository it targets, or the owner's mode does (modeFor): the
	// session's own project's for a finding that names no other repository,
	// and both projects' for one in another, so a cd into a super-yolo
	// project lends a normal session nothing (L157).
	own := project.Root(cwd)
	var open []guard.Finding
	var passed []modePass
	for _, f := range findings {
		if f.Level != "ask" || (slices.Contains(grant.Classes, f.Cls) && f.Root != guard.UnknownRoot && granted(f.Root, f.Cls)) {
			continue
		}
		if m, ok := modeFor(own, f.Root, f.Cls); ok {
			passed = append(passed, modePass{m, f.Cls, f.What})
			continue
		}
		open = append(open, f)
	}
	// With the sandbox on, a write the line makes outside the working set
	// opens its folder for the line when the owner covers it (T273b); one
	// nothing covers is asked, or refused with the owner's commands.
	var folders, by, whats, askFolders []string
	addFolder := func(f string) {
		if !slices.Contains(folders, f) {
			folders = append(folders, f)
		}
	}
	openings := sandboxOpenings(ctx, cwd, command, writes)
	removals := len(openings) > 0 && destroyCovered(cwd)
	for _, o := range openings {
		if o.w.Removal {
			// A removal opens its folder only as its destroy ask passes, or
			// for the owner's answer to that ask, above; else the line runs
			// as before.
			if removals || slices.ContainsFunc(open, func(f guard.Finding) bool { return f.Cls == "destroy" }) {
				addFolder(o.folder)
			}
			continue
		}
		addFolder(o.folder)
		what := o.w.Label + " writes outside the session's working set, into " + o.folder
		switch cover, pass := outsideWriteCovered(p, cwd, o.w.Path, what); cover {
		case coveredByMode:
			passed = append(passed, pass)
		case coveredByGrant:
			if !slices.Contains(by, "the owner's outside-write grant") {
				by = append(by, "the owner's outside-write grant")
			}
		case coveredBySession:
			if !slices.Contains(by, "the owner's yes for this session") {
				by = append(by, "the owner's yes for this session")
			}
		case coveredByAlways:
			if !slices.Contains(by, "the owner's outside-write always") {
				by = append(by, "the owner's outside-write always")
			}
		default:
			whats = append(whats, what)
			askFolders = append(askFolders, o.folder)
		}
	}
	if len(folders) > 0 {
		sandboxOpened[openedKey(p.Str("cwd"), command)] = folders
	}
	if len(open) == 0 && len(whats) == 0 {
		var extra []string
		if len(folders) > 0 {
			extra = append(extra, openNote(folders, by))
		}
		passWithNotes(io, p, passed, findings, extra...)
		return 0
	}
	if len(open) == 0 && canAsk(p) {
		reason, scope := askDisplay(p, cwd, typed.Shown("outside-write: "+strings.Join(whats, "; ")), nil, askFolders)
		fmt.Fprintln(io.Out, askJSON(reason, scope))
		return 0
	}
	if len(open) == 0 {
		delete(sandboxOpened, openedKey(p.Str("cwd"), command))
		return block(openRefusal(cwd, whats, folders))
	}
	var classes []string
	for _, f := range open {
		if !slices.Contains(classes, f.Cls) {
			classes = append(classes, f.Cls)
		}
	}
	whatIf := func(cls string, keep func(guard.Finding) bool) string {
		var ws []string
		for _, f := range open {
			if f.Cls == cls && keep(f) && !slices.Contains(ws, f.What) {
				ws = append(ws, f.What)
			}
		}
		return strings.Join(ws, ", ")
	}
	what := func(cls string) string { return whatIf(cls, func(guard.Finding) bool { return true }) }
	if canAsk(p) {
		var parts []string
		for _, c := range classes {
			reason := c + ": " + what(c)
			if !slices.Contains(grant.Classes, c) {
				reason += ". Approve this request only if you intend the operation; no grant covers it."
			}
			parts = append(parts, reason)
		}
		if len(whats) > 0 {
			parts = append(parts, "outside-write: "+strings.Join(whats, "; "))
		}
		var asks []classAsk
		for _, f := range open {
			asks = append(asks, classAsk{f.Cls, f.Root})
		}
		reason, scope := askDisplay(p, cwd, typed.Shown(strings.Join(parts, "; ")), asks, askFolders)
		fmt.Fprintln(io.Out, askJSON(reason, scope))
		return 0
	}
	delete(sandboxOpened, openedKey(p.Str("cwd"), command))
	var parts []string
	for _, c := range classes {
		if slices.Contains(grant.Classes, c) {
			// An ask whose repository the guard cannot tell names what
			// works, never a grant that cannot cover it (T344).
			engineAtSession := func(f guard.Finding) bool { return f.Engine && f.RootSet && f.Root == "" }
			outside := c == "deploy" && own == "" && whatIf(c, engineAtSession) != "" && confirmedOutsideGit(p.Str("cwd"))
			if w := whatIf(c, func(f guard.Finding) bool { return f.Root != guard.UnknownRoot && !(outside && engineAtSession(f)) }); w != "" {
				parts = append(parts, w+": "+grantHint(c))
			}
			if outside {
				parts = append(parts, whatIf(c, engineAtSession)+": deploy needs the owner's authorization. This session is outside a Git project. Start the session in the intended repository. To grant deploy there, the owner runs `jhon grant deploy --for 30m` in that repository from their own terminal.")
			}
			if w := whatIf(c, func(f guard.Finding) bool { return f.Root == guard.UnknownRoot }); w != "" {
				parts = append(parts, w+": "+unknownRootHint(c))
			}
		} else {
			parts = append(parts, c+": "+what(c)+"; it is refused outside a prompt the owner can answer. No grant covers this request. "+
				"Ask the top-level session to present it for approval. If no prompt is available, ask the owner to review and run the intended operation in their own terminal.")
		}
	}
	var instead []string
	for _, f := range open {
		if f.Alt != "" && !slices.Contains(instead, f.Alt) {
			instead = append(instead, f.Alt)
		}
	}
	if len(instead) > 0 {
		parts = append(parts, "Allowed instead: "+strings.Join(instead, "; ")+".")
	}
	var openFixes []string
	for _, f := range open {
		if f.Fix != "" && !slices.Contains(openFixes, f.Fix) {
			openFixes = append(openFixes, f.Fix)
		}
	}
	parts = append(parts, openFixes...)
	if len(whats) > 0 {
		parts = append(parts, openRefusal(cwd, whats, folders))
	}
	return block(strings.Join(parts, " "))
}

// LinesEndWithAgent is the variable a pi child sets in its own environment
// once the commands it starts end with it (T273), which the guards it runs
// inherit: LinesEndSandbox when its commands run in the sandbox, where
// everything a line starts ends with `jhon sandbox run`; LinesEndForeground
// with the sandbox off, where only the command's own process group ends
// with the child. Any other value, or none, is no claim.
const (
	LinesEndWithAgent  = "JHON_LINES_END_WITH_AGENT"
	LinesEndSandbox    = "sandbox"
	LinesEndForeground = "foreground"
)

// waitEndsWithAgent is whether a sub-agent's wait loop in command ends with
// the agent, as the environment this guard inherits says (LinesEndWithAgent):
// always in the sandbox; with the sandbox off, only when every loop runs in the foreground, located by the reader
// (guard.WaitsInForeground: positive proof, default deny).
func waitEndsWithAgent(command string) bool {
	switch os.Getenv(LinesEndWithAgent) {
	case LinesEndSandbox:
		return true
	case LinesEndForeground:
		return guard.WaitsInForeground(command)
	}
	return false
}

// advisoryPrefix opens an advisory's note: the call ran and was not refused.
const advisoryPrefix = "advisory (not a refusal; the call ran): "

// passWithNotes allows a call: the owner's mode's note (passByMode), the
// advisories of findings and the extra notes (the sandbox's opening),
// joined in one note, or nothing when there is none.
func passWithNotes(io IO, p Payload, passed []modePass, findings []guard.Finding, extra ...string) {
	var advisories []string
	for _, f := range findings {
		if l := f.What + ": " + f.Why; f.Level == "note" && !slices.Contains(advisories, l) {
			advisories = append(advisories, l)
		}
	}
	if len(advisories) == 0 && len(extra) == 0 {
		passByMode(io, p, "safety-guard", passed)
		return
	}
	var mode bytes.Buffer
	passByMode(IO{io.In, &mode, io.Err}, p, "safety-guard", passed)
	var notes []string
	if n, ok := noteOf(mode.Bytes()); ok {
		notes = append(notes, n)
	}
	notes = append(notes, extra...)
	if len(advisories) > 0 {
		notes = append(notes, advisoryPrefix+strings.Join(advisories, "; "))
	}
	fmt.Fprint(io.Out, noteJSON(strings.Join(notes, "; ")))
}

// shellCall is whether a call starts a shell line the Bash guards judge
// (T292, L91): a Bash call, and a Claude Code Monitor call with a
// `command`, which Claude Code runs as one and sends to the hooks that take
// Bash (takes). A Monitor with no command (a feed) runs none. pi has no
// Monitor tool: its payloads name every command call Bash.
func shellCall(p Payload) bool {
	switch p.Str("tool_name") {
	case "Bash":
		return true
	case "Monitor":
		_, has := p.Obj("tool_input")["command"]
		return has
	}
	return false
}

// monitorBounded is whether a Monitor call ends at its own timeout: not
// persistent, with a timeout_ms, as `timeout 600 sh -c '<loop>'` ends, so a
// wait loop it watches never outlives it (T292, L93).
func monitorBounded(p Payload) bool {
	in := p.Obj("tool_input")
	ms, _ := in["timeout_ms"].(float64)
	return p.Str("tool_name") == "Monitor" && in["persistent"] != true && ms > 0
}
