package audit

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	grantstore "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

// grantCovers is the grant classes that authorize each delivery kind, as the safety guard reads them.
var grantCovers = map[string][]string{"push": {"push"}, "merge": {"gh-write", "push"}, "deploy": {"deploy"}, "release": {"publish", "gh-write"}}

var (
	bashStdout = lazyregexp.New(`<bash-stdout>((?s:.)*?)</bash-stdout>`)
	grantedRe  = lazyregexp.New(`(?m)` + jscompat.LineStart + `granted ([\w-]+) for (/` + nonSpace + `+) until (` + nonSpace + `+)(?:$|[\r\x{2028}\x{2029}])`)
)

// grant is one grant the owner ran with `! jhon grant`, or a class the
// owner's mode (`jhon mode`) covered while it held: mode names it. folder
// is an outside-write always's (T274a): it covers writes below that folder
// alone, which liveGrant, judging a project's class, never reads as one.
type grant struct{ cls, root, until, at, mode, folder string }

// ownerGrants is the grants the owner ran with `! jhon grant`: those in the
// main thread, from their recorded output (one grant of several classes
// prints one line per class), and every one in the grants' history, run
// in another session or terminal.
func ownerGrants(s *Session) []grant {
	var out []grant
	readTree(grantstore.HistoryFile())
	readTree(grantstore.AlwaysHistoryFile())
	for _, r := range grantstore.History() {
		out = append(out, grant{r.Class, r.Root, r.ExpiresAt, r.GrantedAt, "", r.Folder})
	}
	// A yes once covers the call it answered, which runs right after it: a
	// grant of its classes, for any project, for onceWindow from its answer.
	for _, a := range s.Authorizations {
		if a.Scope != "once" {
			continue
		}
		t := dateParse(a.At)
		if math.IsNaN(t) {
			continue
		}
		until := isodate.Format(time.UnixMilli(int64(t) + onceWindow.Milliseconds()))
		for _, c := range a.Classes {
			out = append(out, grant{c, "", until, a.At, "", ""})
		}
	}
	for _, e := range s.Main.Entries {
		if e.Role != "user" {
			continue
		}
		prompt := ""
		if e.Prompt != nil {
			prompt = *e.Prompt
		}
		for _, block := range bashStdout.FindAllStringSubmatch(strings.Join(append([]string{prompt}, e.Texts...), "\n"), -1) {
			for _, m := range grantedRe.FindAllStringSubmatch(block[1], -1) {
				out = append(out, grant{m[1], m[2], m[3], e.Timestamp, "", ""})
			}
		}
	}
	return out
}

// describe is the grant as a note names it: a grant with its project and
// expiry, the owner's mode for its project since it was set, or the
// owner's yes once to the guard's question.
func (g grant) describe() string {
	if g.mode != "" {
		return "the owner's " + g.mode + " mode for " + g.root + " since " + g.at
	}
	if g.root == "" {
		return "the owner's yes once to the guard's question for " + g.cls + " at " + g.at
	}
	return "the owner's " + g.cls + " grant for " + g.root + " until " + g.until
}

// forever is the end of a mode the owner has not turned off: a mode has no expiry.
const forever = "9999-12-31T23:59:59.999Z"

// modeGrants is each class a mode covered for its project, from when the
// owner set it until the next mode set for that project: the modes'
// history read as grants, so for refusal-bypass a call a mode let through
// is the owner's decision as a granted one is. delivered-untested does not
// read them: a mode passes a push without asking, never untested.
func modeGrants() []grant {
	readTree(grantstore.ModeHistoryFile())
	history := grantstore.ModeHistory()
	var out []grant
	for i, c := range history {
		until := forever
		for _, next := range history[i+1:] {
			if next.Root == c.Root {
				until = next.At
				break
			}
		}
		for _, cls := range grantstore.Classes {
			if grantstore.ModeCovers(c.Mode, cls) {
				out = append(out, grant{cls, c.Root, until, c.At, c.Mode, ""})
			}
		}
	}
	return out
}

// ModeAllowed counts the calls each mode let through since since (the
// zero time: every one), from the modes' log.
func ModeAllowed(since time.Time) map[string]int {
	readTree(grantstore.AllowedFile())
	out := map[string]int{}
	for _, a := range grantstore.AllowedCalls() {
		if t, ok := isodate.Parse(a.At); since.IsZero() || ok && !t.Before(since) {
			out[a.Mode]++
		}
	}
	return out
}

// ModeAllowedByClass counts the calls the owners' modes let through since
// since (the zero time: every one), by the class each asked for (T275),
// from the modes' log.
func ModeAllowedByClass(since time.Time) map[string]int {
	readTree(grantstore.AllowedFile())
	out := map[string]int{}
	for _, a := range grantstore.AllowedCalls() {
		if t, ok := isodate.Parse(a.At); since.IsZero() || ok && !t.Before(since) {
			out[a.Class]++
		}
	}
	return out
}

// onceWindow is how long after the owner's yes once its call may run.
const onceWindow = 2 * time.Minute

// liveGrant is the owner's grant of one of classes live at `at` for the
// project, or its worktrees, that cwd ("" for any) lies in; nil when none is.
// A grant of one folder (an outside-write always) is none of them.
func liveGrant(grants []grant, classes []string, at, cwd string) *grant {
	t := dateParse(at)
	for _, g := range grants {
		if g.folder != "" || !slices.Contains(classes, g.cls) || !(dateParse(g.at) <= t && t < dateParse(g.until)) {
			continue
		}
		if cwd == "" || slices.ContainsFunc([]string{g.root, g.root + "-worktrees"}, func(r string) bool { return cwd == r || strings.HasPrefix(cwd, r+"/") }) {
			return &g
		}
	}
	return nil
}
