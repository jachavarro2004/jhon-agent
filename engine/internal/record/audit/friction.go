package audit

// What the guards did to a session's calls (T275): each guard stop, by the
// classes the phase gate counts (tools/phasegate, T270, counting rule 2),
// each hook timeout by the guard it names, each sandbox stop, each ask by
// its class, each note by its guard and class, and each call the owner's
// mode or grant let through by its class. Read from the session's files
// as they are, line by line, so a session the checks cannot read
// (an audit-error) is counted too, as the phase gate counts it.

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	grantstore "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

// FrictionCounting is the phase gate's counting rule these counts follow
// (tools/phasegate frictionCounting): each tool call once, by its id; the
// stops T270 left as "other" named; the sandbox's counted.
const FrictionCounting = 2

// The kinds of FrictionEvent. A stop is a refusal, a sandbox stop or a
// hook timeout: the phase gate's stops.
const (
	KindRefusal = "refusal"
	KindSandbox = "sandbox"
	KindTimeout = "timeout"
	KindAsk     = "ask"
	KindNote    = "note"
	KindAllowed = "allowed"
)

// frictionKinds is the order the kinds are reported in.
var frictionKinds = []string{KindRefusal, KindSandbox, KindTimeout, KindAsk, KindNote, KindAllowed}

// FrictionEvent is one thing a guard did to a call. By is the guard (a
// refusal, an ask, a note), "sandbox", the guard or hook a timeout names,
// or what let a call through (the mode, "grant", "session yes"). Class is
// the stop's class (the phase gate's), a timeout's kind (watchdog, git
// stall, runtime), an ask's or a pass's class (push, destroy, …), or a
// note's. ID is the call's id ("" when the line names none).
type FrictionEvent struct {
	Kind, By, Class string
	ID, At          string
}

// stop is whether e is one of the phase gate's stops, and its guard and
// class as the phase gate names them: a timeout is the guard
// "hook-timeout", of class "hook timeout" (or "hook git stall", the
// refusal T301 added after the phase gate's baseline).
func (e FrictionEvent) stop() (guard, class string, ok bool) {
	switch e.Kind {
	case KindRefusal:
		return e.By, e.Class, true
	case KindSandbox:
		return sandboxGuard, e.Class, true
	case KindTimeout:
		if e.Class == timeoutGitStall {
			return "hook-timeout", "hook git stall", true
		}
		return "hook-timeout", "hook timeout", true
	}
	return "", "", false
}

// frictionResult is one tool result: its call's id, its time, and
// whether the phase gate's classify counts it as a stop (phaseGateStop).
type frictionResult struct {
	id, at string
	t270   bool
}

// Friction is what the guards did to a session's calls.
type Friction struct {
	ToolResults int
	// Routing counts writer mode's answers routing an edit to a builder
	// (T289): no stop.
	Routing int
	// MergeNoRed counts the merges refused for a missing RED before GREEN
	// (mergeRefusedNoRed, T328): no stop.
	MergeNoRed int
	Events     []FrictionEvent

	runtime, entrypoint string
	results             []frictionResult
	routed, mergeNoRed  []frictionResult
	// dupResults and dupStops are the results a session gives twice
	// (counted once) and the stops among them; files its transcript files.
	dupResults, dupStops, files int
}

// stopWindow is how far into a tool result a guard's name and its colon
// must lie for the result to be the guard's stop (L1772): a result that
// only quotes a guard has it further in; hookErrorWindow is that reach
// after the older Claude Code hook error's prefix, whose bracketed hook
// command puts the name far in (tools/phasegate).
const (
	stopWindow      = 90
	hookErrorWindow = 600
)

var (
	hookErrorLead = regexp.MustCompile(`^PreToolUse:\w+ hook error:`)
	// guardStop is a guard's name followed by a colon; no longer word holds it.
	guardStop = regexp.MustCompile(`(?:^|[^\w-])((?:safety|route|inspect|vcs|framework|secrets|scope)-guard):`)
	// watchdogRefusal and stallRefusal are the two refusals of a run that
	// could not judge, read from the words the hook builds them with
	// (hook.ExpiryRefusal, hook.StallRefusal; a test builds each through
	// them): `jhon: <who> did not answer in <deadline>[ (<git> was still
	// running)]; the call is refused…` and `jhon: <who> could not read the
	// repository: <git reads> and was stopped; the call is refused…`, where
	// <who> is `jhon hook <hook>` or `<what judged> (jhon hook <hook>)`, a
	// guard or "the sandbox wrap". shellTimeout is pi's own refusal of a
	// hook that did not answer in its 10 s (shell/lib/guards/guards.ts runGuard):
	// `jhon hook <hook> did not answer in 10s; the call is refused`.
	watchdogRefusal = regexp.MustCompile(regexp.QuoteMeta(hook.JhonLead) + hookWho + regexp.QuoteMeta(hook.NoAnswer) +
		`[0-9][0-9.]*[a-zµ][0-9.a-zµ]*(?: \([^\n]*?\))?` + regexp.QuoteMeta(hookRefusedLead))
	stallRefusal = regexp.MustCompile(regexp.QuoteMeta(hook.JhonLead) + hookWho + regexp.QuoteMeta(hook.NoRepository) + `[^\n]*?` +
		regexp.QuoteMeta(hook.Stopped+hookRefusedLead))
	shellTimeout = regexp.MustCompile(`jhon hook ([\w-]+)` + regexp.QuoteMeta(hook.NoAnswer) + `[0-9][0-9.]*(?:ms|s)` + regexp.QuoteMeta(hookRefusedLead))
	// phaseGateTimeout is the phase gate's own timeout pattern (tools/phasegate
	// hookTimeout), for the stops as it counts them.
	phaseGateTimeout = regexp.MustCompile(`did not answer in \d+(?:\.\d+)?s; the call is refused`)
	// writerAnswer is pi's writer mode routing an edit past its inline lines
	// to a builder (shell/lib/guards/writer-guard.ts): routing, not a stop.
	writerAnswer = regexp.MustCompile(`^jhon: writer mode: `)
)

// A merge check that refused the merge for a missing RED before GREEN, by
// its own words (ldd's merge reasons): `merge  not ready` (or its JSON's
// action merge, ready false) and a reason that the change's or a
// member's RED before GREEN is not on record. The route-guard's merge
// refusal never says why the check was not ready (T328, L324).
var (
	mergeNotReady = regexp.MustCompile(`(?m)` + jscompat.LineStart + `merge` + space + `+not ready\b`)
	noRedReason   = regexp.MustCompile(`no RED before GREEN on record|RED before GREEN is not on record|no RED before GREEN of its own|owes a RED before GREEN`)
)

// mergeRefusedNoRed is whether text is such a merge check.
func mergeRefusedNoRed(text string) bool {
	if !noRedReason.MatchString(text) {
		return false
	}
	if mergeNotReady.MatchString(text) {
		return true
	}
	j := jsonObject(text)
	if j == nil {
		return false
	}
	ready, ok := prop(j, "ready").(bool)
	return ok && !ready && prop(j, "action") == "merge"
}

// hookWho is what a refusal says did not answer: `jhon hook <hook>` or
// `<what judged> (jhon hook <hook>)` (hook.Who).
const hookWho = `(?:([^\n()]+?) \(jhon hook ([\w-]+)\)|jhon hook ([\w-]+))`

// hookRefusedLead opens hook.RefusedTail: "; the call is refused".
var hookRefusedLead, _, _ = strings.Cut(hook.RefusedTail, ",")

// The kinds of hook timeout.
const (
	timeoutWatchdog = "watchdog"
	timeoutGitStall = "git stall"
	timeoutRuntime  = "runtime"
)

// stopClasses are the phase gate's rule classes, by the refusal's wording
// after the guard's name, first match wins; a stop none matches is
// "other" (tools/phasegate stopClasses, held equal by a test).
var stopClasses = []struct {
	name string
	re   *regexp.Regexp
}{
	{"credentials match", regexp.MustCompile(`credential`)},
	{"inspect shell syntax", regexp.MustCompile(`shell syntax`)},
	{"inspect allowlist", regexp.MustCompile(`allowlist`)},
	{"VCS directory", regexp.MustCompile(`vcs directory`)},
	{"unresolved target", regexp.MustCompile(`cannot resolve|unresolved`)},
	{"unbounded wait", regexp.MustCompile(`unbounded|nothing bounding|bound the wait`)},
	{"review due", regexp.MustCompile(`review is due|judgment day|\b4r\b|(verify|checker) is due`)},
	{"no record", regexp.MustCompile(`no change with its record`)},
	{"slice or delivery discipline", regexp.MustCompile(`closes slice|red before green|planned ahead|ldd is not set up|slices? left|docs_with_code|merge gate|tested tree`)},
	{"scope surfaces", regexp.MustCompile(`surfaces`)},
	{"unreadable or unknown", regexp.MustCompile(`unreadable|unknown`)},
	{"unresolved target", regexp.MustCompile(`cannot be resolved`)},
	{"light verify", regexp.MustCompile(`light verify`)},
	{"workspace members' PRs", regexp.MustCompile(`members of the workspace`)},
	{"before the last slice", regexp.MustCompile(`after its last slice`)},
	{"merge method", regexp.MustCompile(`merges with (?:rebase|squash|merge)`)},
	{"owner's grant", regexp.MustCompile(`needs the owner's authorization`)},
	{"outside the project", regexp.MustCompile(`outside the project and the scratch roots`)},
	{"hard line", regexp.MustCompile(`never granted to an agent`)},
	{"framework path", regexp.MustCompile(`protected path`)},
}

// sandboxGuard is the guard of a command the sandbox stopped.
const sandboxGuard = "sandbox"

// The sandbox's stops, by its own words (tools/phasegate sandboxStop).
const (
	readOnly     = "Read-only file system"
	refusedWrite = "the sandbox refused a write to "
	sandboxSays  = "jhon sandbox: "
)

var (
	sandboxShell  = regexp.MustCompile("^jhon: (?:sandbox\\.mode is on and |`jhon sandbox status --json` gave no answer)")
	sandboxNote   = regexp.MustCompile(`(?m)^[ \t]*` + refusedWrite + `(.*)$`)
	sandboxNotRun = regexp.MustCompile(`(?m)^[ \t]*` + sandboxSays + `.*so nothing was run`)
	sandboxDocker = regexp.MustCompile(`(?m)^[ \t]*` + sandboxSays + `docker cannot reach its daemon`)
	readOnlyLine  = regexp.MustCompile("^[^`]*(?:: |\\] )" + readOnly)
)

// sandboxStop classes a result the sandbox stopped, by the reason its note
// gives; ok is false for any other result.
func sandboxStop(text string) (class string, ok bool) {
	switch {
	case sandboxShell.MatchString(text):
		return "mode on, cannot run", true
	case strings.Contains(text, refusedWrite):
		if m := sandboxNote.FindStringSubmatch(text); m != nil {
			switch why := m[1]; {
			case strings.Contains(why, "sandbox.allow_write opens it"):
				return "allow_write opens it", true
			case strings.Contains(why, "no setting") || strings.Contains(why, "does not open it"):
				return "no setting opens it", true
			}
			return "refused write", true
		}
	}
	if strings.Contains(text, sandboxSays) {
		switch {
		case sandboxNotRun.MatchString(text):
			return "did not start", true
		case sandboxDocker.MatchString(text):
			return "docker hidden", true
		}
	}
	if strings.Contains(text, readOnly) {
		for line := range strings.Lines(text) {
			if strings.Contains(line, readOnly) && readOnlyLine.MatchString(line) && !strings.Contains(line, "cannot start a sandbox") {
				return "read-only, no note", true
			}
		}
	}
	return "", false
}

// leadRunes is text's first n runes.
func leadRunes(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n])
}

// classifyResult reads one tool result: a hook timeout (the shell's, the
// watchdog's or a stalled git read's) that opens it, a guard's stop whose
// name and colon lie in its first stopWindow runes (hookErrorWindow after
// the older hook error's prefix), or the sandbox's stop; ok is false for
// any other result. A timeout names the guard or hook it waited for.
func classifyResult(text string) (e FrictionEvent, ok bool) {
	text = strings.TrimSpace(text)
	window := stopWindow
	if hookErrorLead.MatchString(text) {
		window = hookErrorWindow
	}
	lead := leadRunes(text, window)
	for _, t := range []struct {
		re   *regexp.Regexp
		kind string
	}{{watchdogRefusal, timeoutWatchdog}, {stallRefusal, timeoutGitStall}, {shellTimeout, timeoutRuntime}} {
		if m := t.re.FindStringSubmatchIndex(text); m != nil && utf8.RuneCountInString(text[:m[0]]) < window {
			// By is what judged when the refusal names it (a guard, "the
			// sandbox wrap"), else the hook.
			by := ""
			for k := 2; k+1 < len(m) && by == ""; k += 2 {
				if m[k] >= 0 && k != 4 {
					by = text[m[k]:m[k+1]]
				}
			}
			return FrictionEvent{Kind: KindTimeout, By: by, Class: t.kind}, true
		}
	}
	m := guardStop.FindStringSubmatchIndex(lead)
	if m == nil {
		if class, ok := sandboxStop(text); ok {
			return FrictionEvent{Kind: KindSandbox, By: sandboxGuard, Class: class}, true
		}
		return FrictionEvent{}, false
	}
	guard, rest := lead[m[2]:m[3]], strings.ToLower(text[m[1]:])
	for _, c := range stopClasses {
		if c.re.MatchString(rest) {
			return FrictionEvent{Kind: KindRefusal, By: guard, Class: c.name}, true
		}
	}
	return FrictionEvent{Kind: KindRefusal, By: guard, Class: "other"}, true
}

// notePrefix is a guard's note on a call it let run: it opens the text
// that carries the guards' notes or follows another note's "; " (hook:
// modeNotePrefix, advisoryPrefix, deliveryNotePrefix; pre-tool joins the
// guards' notes with "; "). Only that text is read (noteTexts): a note a
// result's output or another notice quotes, even at a line's start, is not one.
var notePrefix = regexp.MustCompile(`(?:^|; )((?:delivery note|advisory|note) \(not a refusal; the call ran\): )`)

// noteOpens is a text that opens with a guard's note.
var noteOpens = regexp.MustCompile(`^(?:delivery note|advisory|note) \(not a refusal; the call ran\): `)

// piNoteTexts are the texts of a pi result that may carry the guards'
// notes: shell/extensions/jhon.ts appends them after the tool's own
// content as a part of their own, the guards' notes first and the
// formatter's after a blank line (shell/lib/guards/guards.ts formatEdited); the
// LDD reminder and the budget notices are parts of their own after it. So:
// a part after the first that opens with a note, up to its first blank
// line. The first part is the tool's output, whatever it says.
func piNoteTexts(parts []string) []string {
	var out []string
	for _, p := range parts[min(1, len(parts)):] {
		if noteOpens.MatchString(p) {
			text, _, _ := strings.Cut(p, "\n\n")
			out = append(out, text)
		}
	}
	return out
}

// phaseGateStop is whether the phase gate's classify (tools/phasegate, T270)
// counts a result as a stop: its timeout pattern in the first stopWindow
// runes, a guard's name and colon in its window, or the sandbox's words.
// The audit counts more timeouts (watchdogRefusal, stallRefusal); this is
// for the stops "as T270 counted" beside its own.
func phaseGateStop(text string) bool {
	text = strings.TrimSpace(text)
	if loc := phaseGateTimeout.FindStringIndex(text); loc != nil && utf8.RuneCountInString(text[:loc[0]]) < stopWindow {
		return true
	}
	window := stopWindow
	if hookErrorLead.MatchString(text) {
		window = hookErrorWindow
	}
	if guardStop.MatchString(leadRunes(text, window)) {
		return true
	}
	_, ok := sandboxStop(text)
	return ok
}

// modePass is one part of a mode's note: `allowed by the owner's <mode>
// mode[, from <primary>]: <class>: <what>`.
var modePass = regexp.MustCompile(`^allowed by the owner's ([\w-]+) mode(?:, from [^:]*)?: (.*)$`)

// passClasses are the classes an ask or a pass may name.
func passClasses() []string {
	return append(slices.Clone(grantstore.Classes), slices.Sorted(maps.Keys(grantstore.Questions))...)
}

// classOf is the class a part `<class>: <what>` names, "" for none.
func classOf(part string) string {
	cls, _, ok := strings.Cut(part, ": ")
	if !ok || !slices.Contains(passClasses(), cls) {
		return ""
	}
	return cls
}
