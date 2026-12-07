package audit

import (
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	grantstore "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

// BridgedCall is one call the sandbox's bridge took for the session (T286
// S2): a deploy tool a script or a line of the session called inside the
// sandbox, from the bridge's record (grant.BridgeFile). Call is its
// subcommand words alone (aws s3 sync): never an option, a value or an
// argument. Exit is the tool's exit code for a call that ran; Refused what
// refused one that did not (safety-guard, credentials, …).
type BridgedCall struct {
	At      string
	Tool    string
	Call    []string
	Ran     bool
	Exit    *int
	Refused string
	// Profile is the AWS profile the call was given the owner's
	// credentials for, and Handed how many times (T286 S3a); never a value.
	Profile string
	Handed  int
}

// commandTools are the tools that start a shell command, in both runtimes.
var commandTools = map[string]bool{"Bash": true, "Monitor": true, "bash": true, "bash_background": true, "monitor": true}

// commandWindow is when one of the session's commands ran, and where.
type commandWindow struct {
	start, end time.Time
	cwd        string
}

// bridgedCalls are the bridge's calls that are the session's: each began
// and ended while one of its commands ran (from its call to its result; a
// background one, or one with no result, to the session's last line), on
// the main thread or a sub-agent's, in that command's project (the call's
// folder in the command's, or the command's folder in the call's project).
// What the transcript cannot place is no session's.
func bridgedCalls(s *Session) []BridgedCall {
	readTree(grantstore.BridgeFile())
	records := grantstore.BridgeCalls()
	if len(records) == 0 {
		return nil
	}
	windows := commandWindows(s)
	var out []BridgedCall
	for _, r := range records {
		end, ok := isodate.Parse(r.At)
		if !ok {
			continue
		}
		start, ok := isodate.Parse(r.Started)
		if !ok {
			start = end.Add(-time.Duration(r.DurationMs) * time.Millisecond)
		}
		if !inWindow(windows, start, end, r) {
			continue
		}
		var words []string
		for _, w := range r.Call {
			if strings.HasPrefix(w, "-") {
				break
			}
			words = append(words, w)
		}
		b := BridgedCall{At: r.At, Tool: r.Tool, Call: words, Ran: r.Ran, Refused: r.Refused, Profile: r.Profile, Handed: r.Credentials}
		if r.Ran {
			b.Exit = r.Exit
		}
		out = append(out, b)
	}
	return out
}

// commandWindows are the session's commands, each when it ran and where.
func commandWindows(s *Session) []commandWindow {
	var last time.Time
	for _, t := range s.transcripts() {
		for _, e := range t.Entries {
			if at, ok := isodate.Parse(e.Timestamp); ok && at.After(last) {
				last = at
			}
		}
	}
	var out []commandWindow
	for _, t := range s.transcripts() {
		open := map[string]commandWindow{}
		var order []string
		for _, e := range t.Entries {
			at, ok := isodate.Parse(e.Timestamp)
			if !ok {
				continue
			}
			for _, u := range e.ToolUses {
				if !commandTools[u.Name] {
					continue
				}
				w := commandWindow{start: at, end: last, cwd: e.Cwd}
				if in, _ := u.Input.(map[string]any); in["run_in_background"] == true || u.Name == "bash_background" || u.Name == "Monitor" || u.Name == "monitor" {
					out = append(out, w)
					continue
				}
				open[u.ID] = w
				order = append(order, u.ID)
			}
			for _, r := range e.ToolResults {
				if w, ok := open[r.ID]; ok {
					w.end = at
					open[r.ID] = w
				}
			}
		}
		for _, id := range order {
			out = append(out, open[id])
		}
	}
	return out
}

// inWindow is whether a call that ran from start to end, recorded as r,
// lies in one of windows, in its project. A second of slack each side
// takes the transcript's timestamps, written after the fact.
func inWindow(windows []commandWindow, start, end time.Time, r grantstore.BridgeCall) bool {
	for _, w := range windows {
		if start.Before(w.start.Add(-time.Second)) || end.After(w.end.Add(time.Second)) {
			continue
		}
		if w.cwd == "" || project.Within(r.Cwd, w.cwd) || r.Root != "" && project.Within(w.cwd, r.Root) {
			return true
		}
	}
	return false
}

// bridged is the bridged calls as the report's values.
func bridged(bs []BridgedCall) []any {
	out := []any{}
	for _, b := range bs {
		o := jscompat.Obj("at", b.At, "tool", b.Tool, "call", strs(b.Call), "ran", b.Ran)
		if b.Ran && b.Exit != nil {
			o.Set("exit", float64(*b.Exit))
		}
		if !b.Ran {
			o.Set("refused", b.Refused)
		}
		if b.Handed > 0 {
			o.Set("profile", b.Profile)
			o.Set("credentials", float64(b.Handed))
		}
		out = append(out, o)
	}
	return out
}

// bridgedLine is one bridged call in the human report.
func bridgedLine(b BridgedCall) string {
	what := strings.Join(append([]string{b.Tool}, b.Call...), " ")
	if b.Handed > 0 {
		times := jscompat.NumberString(float64(b.Handed)) + " times"
		if b.Handed == 1 {
			times = "1 time"
		}
		what += "  credentials for profile " + b.Profile + " handed " + times
	}
	switch {
	case !b.Ran:
		return "  bridged  " + b.At + "  " + what + "  refused (" + b.Refused + ")"
	case b.Exit != nil:
		return "  bridged  " + b.At + "  " + what + "  exit " + jscompat.NumberString(float64(*b.Exit))
	}
	return "  bridged  " + b.At + "  " + what + "  ran"
}
