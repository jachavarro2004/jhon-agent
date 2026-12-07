package audit

// What the guards did to a session's calls (T275): each guard stop, by the
// classes the phase gate counts (tools/phasegate, T270, counting rule 2),
// each hook timeout by the guard it names, each sandbox stop, each ask by
// its class, each note by its guard and class, and each call the owner's
// mode or grant let through by its class. Read from the session's files
// as they are, line by line, so a session the checks cannot read
// (an audit-error) is counted too, as the phase gate counts it.

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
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
	// hook that did not answer in its 10 s (shell/lib/guards.ts runGuard):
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
	// to a builder (shell/lib/writer-guard.ts): routing, not a stop.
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
// formatter's after a blank line (shell/lib/guards.ts formatEdited); the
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

// readNotes is the notes a guard's note text holds, each with its guard
// and class, and each pass of the owner's mode or grant it names.
func readNotes(text, id, at string) []FrictionEvent {
	var out []FrictionEvent
	locs := notePrefix.FindAllStringSubmatchIndex(text, -1)
	for i, loc := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		prefix, body := text[loc[2]:loc[3]], strings.TrimSpace(text[loc[3]:end])
		by, class := "", "other"
		switch {
		case strings.HasPrefix(prefix, "delivery note"):
			by, class = "route-guard", "delivery"
		case strings.HasPrefix(prefix, "advisory"):
			by, class = "safety-guard", "advisory"
		case strings.HasPrefix(body, "allowed by the owner's "):
			by, class = "mode", "allowed by mode"
			mode := ""
			for _, part := range strings.Split(body, "; ") {
				if m := modePass.FindStringSubmatch(part); m != nil {
					mode, part = m[1], m[2]
				}
				if cls := classOf(part); cls != "" && mode != "" {
					out = append(out, FrictionEvent{Kind: KindAllowed, By: mode, Class: cls, ID: id, At: at})
				}
			}
		case strings.HasPrefix(body, "the sandbox opens "):
			by, class = "safety-guard", "sandbox opening"
			if strings.Contains(body, "the owner's outside-write grant") {
				out = append(out, FrictionEvent{Kind: KindAllowed, By: "grant", Class: "outside-write", ID: id, At: at})
			}
			if strings.Contains(body, "the owner's yes for this session") {
				out = append(out, FrictionEvent{Kind: KindAllowed, By: "session yes", Class: "outside-write", ID: id, At: at})
			}
		case strings.HasPrefix(body, "LDD is not set up"):
			by, class = "route-guard", "LDD not set up"
		case strings.HasPrefix(body, "the command writes "):
			by, class = "scope-guard", "scope writes"
		}
		out = append(out, FrictionEvent{Kind: KindNote, By: by, Class: class, ID: id, At: at})
	}
	return out
}

// askEvents are an ask's events, one per class its question names
// (`<class>: <what>; …`), or one of class "other" when it names none.
func askEvents(ask, id, at string) []FrictionEvent {
	var out []FrictionEvent
	for _, part := range strings.Split(ask, "; ") {
		if cls := classOf(strings.TrimSpace(part)); cls != "" && !slices.ContainsFunc(out, func(e FrictionEvent) bool { return e.Class == cls }) {
			out = append(out, FrictionEvent{Kind: KindAsk, Class: cls, ID: id, At: at})
		}
	}
	if len(out) == 0 {
		out = append(out, FrictionEvent{Kind: KindAsk, Class: "other", ID: id, At: at})
	}
	return out
}

// frictionLine is what a line of either runtime says that friction reads.
type frictionLine struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	UUID       string          `json:"uuid"`
	Entrypoint *string         `json:"entrypoint"`
	CustomType string          `json:"customType"`
	Data       json.RawMessage `json:"data"`
	Message    *struct {
		Role       string          `json:"role"`
		ToolCallID string          `json:"toolCallId"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
	Attachment *struct {
		Type      string          `json:"type"`
		HookName  string          `json:"hookName"`
		HookEvent string          `json:"hookEvent"`
		ToolUseID string          `json:"toolUseID"`
		Content   json.RawMessage `json:"content"`
		Stdout    string          `json:"stdout"`
	} `json:"attachment"`
}

// rawTexts is a content's text parts: a string, strings, or text parts.
func rawTexts(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, item := range list {
		var part struct{ Type, Text string }
		if json.Unmarshal(item, &s) == nil {
			out = append(out, s)
		} else if json.Unmarshal(item, &part) == nil && part.Type == "text" {
			out = append(out, part.Text)
		}
	}
	return out
}

// sessionFiles are a session's transcript files: its main file, then
// every .jsonl under the session's own folder (its sub-agents), in name order.
func sessionFiles(mainPath string) []string {
	files := []string{mainPath}
	var more []string
	_ = filepath.WalkDir(strings.TrimSuffix(mainPath, ".jsonl"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			more = append(more, p)
		}
		return nil
	})
	slices.Sort(more)
	return append(files, more...)
}

// SessionFriction reads what the guards did to the calls of the session
// whose main transcript is mainPath, and its sub-agents'.
func SessionFriction(mainPath string) *Friction {
	f := &Friction{runtime: "claude-code"}
	if IsPiSession(mainPath) {
		f.runtime = "pi"
	}
	seen := map[string]bool{}
	for i, file := range sessionFiles(mainPath) {
		f.files++
		readFriction(f, file, i == 0, seen)
	}
	return f
}

// readFriction adds what one transcript file shows to f; main says it is
// the session's main file, whose first entrypoint is the session's.
// seen keys each counted call and each note given, so a call or a note
// given twice counts once.
func readFriction(f *Friction, file string, main bool, seen map[string]bool) {
	r, err := os.Open(file)
	if err != nil {
		return
	}
	defer r.Close()
	br := bufio.NewReaderSize(r, 1<<20)
	decided := !main
	add := func(es ...FrictionEvent) {
		for _, e := range es {
			if key := e.Kind + "\x00" + e.ID + "\x00" + e.By + "\x00" + e.Class; e.ID == "" || !seen[key] {
				seen[key] = true
				f.Events = append(f.Events, e)
			}
		}
	}
	result := func(id, at string, parts []string, pi bool) {
		text := strings.Join(parts, "\n")
		// A call given twice in the session (a copy within it) is counted
		// apart, as the phase gate's "repeated".
		if id != "" && seen["result\x00"+id] {
			f.dupResults++
			if _, ok := classifyResult(text); ok {
				f.dupStops++
			}
			return
		}
		if id != "" {
			seen["result\x00"+id] = true
		}
		f.ToolResults++
		f.results = append(f.results, frictionResult{id, at, phaseGateStop(text)})
		if e, ok := classifyResult(text); ok {
			e.ID, e.At = id, at
			add(e)
		} else if writerAnswer.MatchString(strings.TrimSpace(text)) {
			f.Routing++
			f.routed = append(f.routed, frictionResult{id: id, at: at})
		} else if mergeRefusedNoRed(text) {
			f.MergeNoRed++
			f.mergeNoRed = append(f.mergeNoRed, frictionResult{id: id, at: at})
		}
		if !pi {
			return
		}
		// pi adds a guard's note to the call's result as a part of its own
		// (shell/lib/guards.ts formatEdited); its owner declining a question
		// blocks the call with the question.
		if trimmed := strings.TrimSpace(text); piOwnerDeclined.MatchString(trimmed) {
			add(askEvents(strings.TrimSuffix(trimmed, ": the owner did not authorize it"), id, at)...)
		}
		for _, t := range piNoteTexts(parts) {
			add(readNotes(t, id, at)...)
		}
	}
	for {
		raw, rerr := br.ReadBytes('\n')
		var l frictionLine
		if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &l) == nil {
			if !decided && l.Entrypoint != nil {
				f.entrypoint, decided = *l.Entrypoint, true
			}
			switch {
			case l.Type == "user" && l.Message != nil:
				var parts []struct {
					Type      string          `json:"type"`
					ToolUseID string          `json:"tool_use_id"`
					Content   json.RawMessage `json:"content"`
				}
				if json.Unmarshal(l.Message.Content, &parts) == nil {
					for _, p := range parts {
						if p.Type == "tool_result" {
							result(p.ToolUseID, l.Timestamp, rawTexts(p.Content), false)
						}
					}
				}
			case l.Type == "message" && l.Message != nil && l.Message.Role == "toolResult":
				result(l.Message.ToolCallID, l.Timestamp, rawTexts(l.Message.Content), true)
			case l.Type == "custom" && l.CustomType == piAuthorizationEntry:
				var d struct {
					Classes    []string `json:"classes"`
					Ask        string   `json:"ask"`
					ToolCallID string   `json:"toolCallId"`
				}
				if json.Unmarshal(l.Data, &d) == nil && len(d.Classes) > 0 {
					for _, cls := range d.Classes {
						add(FrictionEvent{Kind: KindAsk, Class: cls, ID: d.ToolCallID, At: l.Timestamp})
					}
				}
			case l.Type == "attachment" && l.Attachment != nil && strings.HasPrefix(l.Attachment.Type, "hook_") &&
				(l.Attachment.HookEvent == "PreToolUse" || strings.HasPrefix(l.Attachment.HookName, "PreToolUse")):
				hookAttachment(l, add)
			}
		}
		if rerr != nil {
			return
		}
	}
}

// hookAttachment reads a Claude Code PreToolUse hook attachment: the note
// it gave (hook_additional_context's content, or a hook_success's stdout,
// the hook's output as printed: its additionalContext), or its question
// (permissionDecision ask). The same note given both ways counts once:
// both carry the call's id.
func hookAttachment(l frictionLine, add func(...FrictionEvent)) {
	a := l.Attachment
	id := a.ToolUseID
	if id == "" && l.UUID != "" {
		id = "attachment:" + l.UUID
	}
	texts := rawTexts(a.Content)
	if strings.Join(texts, "") == "" && a.Type == "hook_success" && a.Stdout != "" {
		var out struct {
			Specific struct {
				Context  string `json:"additionalContext"`
				Decision string `json:"permissionDecision"`
				Reason   string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		if json.Unmarshal([]byte(a.Stdout), &out) != nil {
			return
		}
		texts = []string{out.Specific.Context}
		if out.Specific.Decision == "ask" {
			add(askEvents(out.Specific.Reason, id, l.Timestamp)...)
		}
	}
	for _, t := range texts {
		add(readNotes(t, id, l.Timestamp)...)
	}
}

// per100 is n per 100 of total, to three decimals; NaN for no total.
func per100(n, total int) float64 {
	if total == 0 {
		return math.NaN()
	}
	return math.Round(100_000*float64(n)/float64(total)) / 1000
}

// frictionRow is one kind, by and class, and its count.
type frictionRow struct {
	kind, by, class string
	n               int
}

// FrictionCount is what friction sums: tool results and the events among
// them, as the report states them.
type FrictionCount struct {
	ToolResults, Routing, MergeNoRed int
	rows                             map[[3]string]int
}

func (c *FrictionCount) add(e FrictionEvent) {
	if c.rows == nil {
		c.rows = map[[3]string]int{}
	}
	c.rows[[3]string{e.Kind, e.By, e.Class}]++
}

// Count is f's events and tool results, summed.
func (f *Friction) Count() FrictionCount {
	c := FrictionCount{ToolResults: f.ToolResults, Routing: f.Routing, MergeNoRed: f.MergeNoRed}
	for _, e := range f.Events {
		c.add(e)
	}
	return c
}

// Rows are the counts by kind (in frictionKinds' order), the most first.
func (c FrictionCount) Rows() []frictionRow {
	var out []frictionRow
	for k, n := range c.rows {
		out = append(out, frictionRow{k[0], k[1], k[2], n})
	}
	slices.SortFunc(out, func(a, b frictionRow) int {
		return cmp.Or(cmp.Compare(slices.Index(frictionKinds, a.kind), slices.Index(frictionKinds, b.kind)), cmp.Compare(b.n, a.n),
			cmp.Compare(a.by, b.by), cmp.Compare(a.class, b.class))
	})
	return out
}

// Stops are the phase gate's stops among the counts: in total, by guard
// and by class.
func (c FrictionCount) Stops() (total int, byGuard, byClass map[string]int) {
	byGuard, byClass = map[string]int{}, map[string]int{}
	for k, n := range c.rows {
		if g, cls, ok := (FrictionEvent{Kind: k[0], By: k[1], Class: k[2]}).stop(); ok {
			total += n
			byGuard[g] += n
			byClass[cls] += n
		}
	}
	return total, byGuard, byClass
}

// Value is the counts as `--json` prints them: the phase gate's counting
// rule, the tool results, the stops in total, per 100 tool results, by
// guard and by class, writer mode's routing, and every row: each kind, by
// and class with its count and its rate per 100 tool results.
func (c FrictionCount) Value() *jscompat.Object {
	total, byGuard, byClass := c.Stops()
	guards := jscompat.NewObject()
	for _, g := range slices.Sorted(maps.Keys(byGuard)) {
		guards.Set(g, float64(byGuard[g]))
	}
	classes := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(byClass)) {
		classes.Set(k, jscompat.Obj("stops", float64(byClass[k]), "per_100", measure(per100(byClass[k], c.ToolResults))))
	}
	rows := []any{}
	for _, r := range c.Rows() {
		rows = append(rows, jscompat.Obj("kind", r.kind, "by", null(r.by), "class", r.class, "count", float64(r.n), "per_100", measure(per100(r.n, c.ToolResults))))
	}
	return jscompat.Obj("counting", float64(FrictionCounting), "tool_results", float64(c.ToolResults), "stops", float64(total),
		"per_100", measure(per100(total, c.ToolResults)), "routing", float64(c.Routing), "merges_refused_no_red", float64(c.MergeNoRed), "per_guard", guards, "per_class", classes, "rows", rows)
}

// HumanLines are the counts as the human output states them, each line
// opened by lead: the tool results and the stops, then a line per row.
func (c FrictionCount) HumanLines(lead string) []string {
	total, _, _ := c.Stops()
	rate := "-"
	if x := per100(total, c.ToolResults); !math.IsNaN(x) {
		rate = jscompat.NumberString(x)
	}
	line := fmt.Sprintf("%s%d tool result(s)  stops %d (%s per 100)", lead, c.ToolResults, total, rate)
	if c.Routing > 0 {
		line += fmt.Sprintf("  writer routing %d", c.Routing)
	}
	out := []string{line, fmt.Sprintf("%smerges refused for no RED before GREEN %d", lead, c.MergeNoRed)}
	for _, r := range c.Rows() {
		rate := "-"
		if x := per100(r.n, c.ToolResults); !math.IsNaN(x) {
			rate = jscompat.NumberString(x)
		}
		out = append(out, fmt.Sprintf("%s%s  %s  %s  %d  (%s per 100)", lead, jscompat.PadEnd(r.kind, 8), dash(r.by), r.class, r.n, rate))
	}
	return out
}

// FrictionTally is sessions, tool results and the stops among them.
type FrictionTally struct{ Sessions, ToolResults, Stops int }

// FleetFriction is the friction of many sessions, counted as the phase
// gate counts it (counting rule 2): each tool call once, by its id, pi's
// sessions first, so a Claude Code copy of a pi call (the Claude Agent
// SDK's, on pi-claude-bridge) is a bridge copy and any other copy (a
// resumed session's) is repeated; Jhon's own development (a project folder
// whose name holds jhon), scratch folders, and the SDK's transcripts of a
// pi session (first entrypoint sdk-ts) left out, each counted apart.
type FleetFriction struct {
	Sessions   int
	Count      FrictionCount
	PerRuntime map[string]*FrictionTally
	LeftOut    map[string]*FrictionTally
	// StopsAsT270 are the counted results the phase gate's own classify
	// counts as stops (phaseGateStop), and Files the transcript files (main and
	// sub-agents') of the sessions counted, near what the phase gate calls
	// its sessions (BaselineDifferences says how they differ).
	StopsAsT270, Files int
}

// The keys of FleetFriction.LeftOut.
const (
	leftJhon     = "jhon"
	leftScratch  = "scratch"
	bridgeMirror = "bridge_mirror"
	bridgeCopy   = "bridge_copy"
	repeatedCopy = "repeated"
)

// scratchPrefixes are the starts of a transcript folder's name, its dashes
// trimmed, that make it a scratch folder (tools/phasegate).
var scratchPrefixes = []string{"tmp", "var-tmp", "private-tmp", "private-var-folders", "dev-shm"}

// leftOutFolder is why a project's transcript folder is left out: "jhon",
// "scratch", or "" to count it.
func leftOutFolder(folder string) string {
	name := strings.ToLower(strings.Trim(folder, "-"))
	if strings.Contains(name, "jhon") {
		return leftJhon
	}
	for _, p := range scratchPrefixes {
		if name == p || strings.HasPrefix(name, p+"-") {
			return leftScratch
		}
	}
	return ""
}

// aggregateFriction counts the friction of every audited session from
// since on (the zero time: all of it).
func aggregateFriction(results []Audited, since float64) FleetFriction {
	ff := FleetFriction{PerRuntime: map[string]*FrictionTally{}, LeftOut: map[string]*FrictionTally{}}
	for _, k := range []string{leftJhon, leftScratch, bridgeMirror, bridgeCopy, repeatedCopy} {
		ff.LeftOut[k] = &FrictionTally{}
	}
	of := func(a Audited) *Friction {
		if a.Friction == nil && a.Result != nil {
			return a.Result.Friction
		}
		return a.Friction
	}
	order := make([]int, 0, len(results))
	for i, a := range results {
		if of(a) != nil {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(x, y int) int {
		return cmp.Compare(boolInt(of(results[x]).runtime != "pi"), boolInt(of(results[y]).runtime != "pi"))
	})
	from := func(at string) bool { return math.IsInf(since, -1) || dateParse(at) >= since }
	counted := map[string]string{} // call id -> the runtime that counted it
	// given are the events counted with a call id, by kind, id, by and
	// class, and the runtime that counted each: a resumed copy of a call
	// with no result (an ask the owner never answered) is a copy too.
	given := map[string]string{}
	copyOf := func(first, runtime string) string {
		if first == "pi" && runtime != "pi" {
			return bridgeCopy
		}
		return repeatedCopy
	}
	for _, i := range order {
		f := of(results[i])
		out := leftOutFolder(filepath.Base(filepath.Dir(results[i].Path)))
		if out == "" && f.runtime == "claude-code" && f.entrypoint == "sdk-ts" {
			out = bridgeMirror
		}
		// copies are this session's calls another session counted, by key.
		copies := map[string]string{}
		key := ""
		for _, r := range f.results {
			if !from(r.at) {
				continue
			}
			if first, seen := counted[r.id]; out == "" && r.id != "" && seen {
				copies[r.id] = copyOf(first, f.runtime)
			}
		}
		tally := ff.PerRuntime[f.runtime]
		if tally == nil {
			tally = &FrictionTally{}
			ff.PerRuntime[f.runtime] = tally
		}
		if out != "" {
			tally = ff.LeftOut[out]
		}
		all, copied := 0, 0
		for _, r := range f.results {
			if !from(r.at) {
				continue
			}
			all++
			if c := copies[r.id]; c != "" {
				copied++
				key = cmp.Or(key, c)
				if c == bridgeCopy {
					key = bridgeCopy
				}
				ff.LeftOut[c].ToolResults++
				continue
			}
			tally.ToolResults++
			if out == "" {
				ff.Count.ToolResults++
				if r.t270 {
					ff.StopsAsT270++
				}
				if r.id != "" {
					counted[r.id] = f.runtime
				}
			}
		}
		// The calls the session gave twice: the phase gate's repeated
		// copies, or its left-out folder's.
		dup := ff.LeftOut[cmp.Or(out, repeatedCopy)]
		dup.ToolResults += f.dupResults
		dup.Stops += f.dupStops
		switch {
		case all > 0 && copied == all:
			ff.LeftOut[key].Sessions++
		default:
			tally.Sessions++
			if out == "" {
				ff.Sessions++
				ff.Files += f.files
			}
		}
		for _, r := range f.routed {
			if from(r.at) && out == "" && copies[r.id] == "" {
				ff.Count.Routing++
			}
		}
		for _, r := range f.mergeNoRed {
			if from(r.at) && out == "" && copies[r.id] == "" {
				ff.Count.MergeNoRed++
			}
		}
		for _, e := range f.Events {
			if !from(e.At) {
				continue
			}
			_, _, stop := e.stop()
			ek := e.Kind + "\x00" + e.ID + "\x00" + e.By + "\x00" + e.Class
			c := copies[e.ID]
			if first, seen := given[ek]; c == "" && out == "" && e.ID != "" && seen {
				c = copyOf(first, f.runtime)
			}
			if c != "" {
				if stop {
					ff.LeftOut[c].Stops++
				}
				continue
			}
			if out == "" && e.ID != "" {
				given[ek] = f.runtime
			}
			if stop {
				tally.Stops++
			}
			if out == "" {
				ff.Count.add(e)
			}
		}
	}
	return ff
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Value is the fleet's friction as `jhon audit --all --json` prints it:
// the counts (FrictionCount.Value) with the sessions, each runtime's and
// what was left out.
func (ff FleetFriction) Value() *jscompat.Object {
	v := ff.Count.Value()
	tally := func(t *FrictionTally) any {
		return jscompat.Obj("sessions", float64(t.Sessions), "tool_results", float64(t.ToolResults), "stops", float64(t.Stops), "per_100", measure(per100(t.Stops, t.ToolResults)))
	}
	runtimes := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(ff.PerRuntime)) {
		runtimes.Set(k, tally(ff.PerRuntime[k]))
	}
	left := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(ff.LeftOut)) {
		left.Set(k, tally(ff.LeftOut[k]))
	}
	out := jscompat.Obj("sessions", float64(ff.Sessions))
	for _, k := range v.Keys() {
		out.Set(k, jscompat.Prop(v, k))
	}
	out.Set("per_runtime", runtimes)
	out.Set("left_out", left)
	out.Set("baseline", jscompat.Obj("stops_as_t270", float64(ff.StopsAsT270), "per_100_as_t270", measure(per100(ff.StopsAsT270, ff.Count.ToolResults)),
		"files_of_counted_sessions", float64(ff.Files), "differences", strs(BaselineDifferences)))
	return out
}

// BaselineDifferences are the known differences between this count and
// the phase gate's (tools/phasegate countFriction, T270), whose baseline
// the phase gate compares with; stops_as_t270 counts the same results
// with its classify.
var BaselineDifferences = []string{
	"timeouts: the phase gate counts `did not answer in <n>s; the call is refused` in a result's first 90 characters only; this count also takes the watchdog's refusal up to 600 characters into a Claude Code hook-error result, the one that names the git still running, and a stalled git read's (T301), all after its baseline",
	"since: the phase gate keeps each transcript file changed since the date, sub-agents' by their own time, and a result with no timestamp at its file's time; this count keeps the sessions whose main file changed since it and drops a result with no timestamp",
	"sessions: the phase gate counts each transcript file, a sub-agent's included, as a session, judging each file alone: a file with no tool result is one of its sessions, and a file whose results are all copies is not; this count counts main sessions and judges a session whole, and files_of_counted_sessions is the main and sub-agent files of the sessions it counted: a file with no result in a session whose results are all copies, or a file of copies in a counted session, sits on different sides of the two counts (on the repository's fixtures 43 here, 47 there)",
	"files read: the phase gate reads every .jsonl under the transcript folders; this count reads the sessions `jhon audit --all` lists and their sub-agents",
	"notes: the phase gate counts a delivery note at a line's start in any result; this count reads notes only where the guards give them (a PreToolUse hook's additionalContext, a pi result's note part)",
	"asks, notes and the calls a mode or grant let through have no counterpart in the phase gate's record",
}
