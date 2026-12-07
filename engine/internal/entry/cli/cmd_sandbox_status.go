package cli

import (
	"fmt"
	"slices"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// sandboxState is `jhon sandbox status --json`: sandbox.mode, whether the
// sandbox can run here, the reason and the fix when it cannot, and the
// project a run from here gets: the pinned one, else sandboxProject.
type sandboxState struct {
	Mode string `json:"mode"`
	// ModeSource is where the mode comes from: default (on on Linux where
	// the sandbox can run, off elsewhere, D3) or settings (sandbox.Mode,
	// T128f).
	ModeSource string `json:"mode_source"`
	// ModeReason is why the default is off on Linux: the probe's reason
	// and fix, on one line (T128f slice 8 L1375, 8b L1379); "" otherwise.
	ModeReason string `json:"mode_reason"`
	CanRun     bool   `json:"can_run"`
	// Inside is a status run inside Jhon's sandbox (sandbox.Inside, T217
	// S4), where no other sandbox can start: nothing is probed, CanRun is
	// true, and a default mode reads as on, as the probe outside found it.
	Inside  bool   `json:"inside"`
	Reason  string `json:"reason"`
	Fix     string `json:"fix"`
	Project string `json:"project"`
	// TimedOut is a probe that did not end in time: no verdict (L1382).
	// CanRun stays false, truthfully, and pi wraps the command as usual,
	// as the Claude Code wrap does (L1383).
	TimedOut bool `json:"timed_out"`
	// BashRules is set with the mode on only: with it off the rules apply.
	BashRules *claudeBashRules `json:"claude_bash_rules,omitempty"`
	// MissingAllowWrite are the sandbox.allow_write folders that do not
	// exist and no writable area holds: whether the next sandboxed command
	// makes each, or why Jhon will not (sandbox.MissingAllowWrite, T239).
	MissingAllowWrite []sandbox.MissingFolder `json:"missing_allow_write,omitempty"`
	// ClosedAllowWrite are the sandbox.allow_write folders that exist and
	// that the fence does not open, with why (sandbox.ClosedAllowWrite,
	// T273b): not bound, the rest of the settings apply.
	ClosedAllowWrite []sandbox.ClosedFolder `json:"closed_allow_write,omitempty"`
	// IgnoredDeployTools are the sandbox.deploy_tools names the settings
	// read as absent: Jhon itself, an agent runtime or a runner the guard
	// reads (settings.IgnoredDeployTools, T293 U4).
	IgnoredDeployTools []settings.IgnoredTool `json:"ignored_deploy_tools,omitempty"`
	// UnusedWriteAreas are the writable areas the sandbox does not bind as
	// each is or passes through a link (sandbox.UnusedWriteAreas, L28), holds
	// a PATH folder (L29) or holds one of Jhon's own paths (T250 A6).
	UnusedWriteAreas []sandbox.Unused `json:"unused_write_areas,omitempty"`
	// RunRefused is why `jhon sandbox run` runs nothing here though the
	// sandbox can run, on one line with the fix: Jhon's own files where a
	// sandboxed command could change them (ownFilesProblem); "" when none.
	RunRefused string `json:"run_refused,omitempty"`
	// AcceptedEscapes are the ways out of the sandbox the owner's settings
	// open on purpose (L37): the docker socket with sandbox.docker on.
	AcceptedEscapes []string `json:"accepted_escapes,omitempty"`
}

// line is the state on one line, as status and doctor print it.
// The default's off on Linux says so, and that the fix turns the sandbox on.
func (s sandboxState) line() string {
	if s.Inside {
		return "sandbox " + s.Mode + "; this command runs inside Jhon's sandbox, where another cannot start, so nothing was probed; jhon sandbox status run outside it (the owner's terminal) gives the real state"
	}
	if s.CanRun {
		return "sandbox " + s.Mode + "; it can run here"
	}
	if s.ModeReason != "" {
		return "sandbox " + s.Mode + " by default; it cannot run here: " + s.Reason + "; fix: " + s.Fix + " to turn the sandbox on"
	}
	return "sandbox " + s.Mode + "; it cannot run here: " + s.Reason + "; fix: " + s.Fix
}

// sandboxOffUnguarded is what doctor says of the owner's sandbox.mode off
// on Linux.
const sandboxOffUnguarded = "with it off the model's shell commands run unguarded outside the project: a write there, Jhon's installed files and source included, is not stopped; fix: jhon settings set sandbox.mode on"

// sandboxHost is the machine the status reads the mode for and probes; a
// test gives another system's.
var sandboxHost = sandbox.ThisHost

// sandboxNow probes the sandbox of a work command started here, in the
// pinned project or with "" the one this folder is in: one empty sandbox
// started for real, with the bubblewrap and the options such a command
// would get. The mode is sandbox.Mode's, with its source and, for the
// default's off on Linux, the probe's reason and fix; the mode and the
// probe read the same sandbox, built once, and bubblewrap starts once.
// Inside Jhon's sandbox (sandbox.Inside), where bubblewrap cannot start
// another, nothing is probed: the sandbox runs, and the mode is the
// owner's or, by default, on (T217 S4).
func sandboxNow(pinned string) sandboxState {
	s := sandboxState{CanRun: true, Project: pinned}
	if pinned == "" {
		s.Project = sandboxProject()
	}
	in := sandboxInput(pinned)
	s.MissingAllowWrite = sandbox.MissingAllowWrite(in)
	s.ClosedAllowWrite = sandbox.ClosedAllowWrite(in)
	s.IgnoredDeployTools = settings.IgnoredDeployTools(settings.Path())
	s.UnusedWriteAreas = sandbox.UnusedWriteAreas(in)
	if in.Docker {
		s.AcceptedEscapes = append(s.AcceptedEscapes, sandbox.DockerEscape)
	}
	if p := ownFilesProblem(in); p != nil {
		s.RunRefused = p.Line()
	}
	if slices.ContainsFunc(s.MissingAllowWrite, func(m sandbox.MissingFolder) bool { return m.Create }) {
		if _, p := runProblem(in); p != nil {
			for i, m := range s.MissingAllowWrite {
				if m.Create {
					s.MissingAllowWrite[i].Create = false
					s.MissingAllowWrite[i].Why = "Jhon creates it only for a sandboxed command that runs, and none runs here: " + p.Reason + "; fix: " + p.Fix
				}
			}
		}
	}
	if sandbox.Inside() {
		s.Inside, s.Mode, s.ModeSource = true, "on", sandbox.ModeDefault
		if mode, ok := sandbox.OwnerMode(); ok {
			s.Mode, s.ModeSource = mode, sandbox.ModeSettings
		}
	} else {
		e := sandbox.Mode(sandboxHost(), func() sandbox.Input { return in })
		s.Mode, s.ModeSource = e.Mode, e.Source
		if e.Mode == "off" && e.Problem != nil {
			s.ModeReason = e.Problem.Line()
		}
		// One empty sandbox started: the mode's probe when it probed.
		p := e.Problem
		if !e.Probed {
			p = sandbox.Probe(sandboxHost(), in)
		}
		if p != nil {
			s.CanRun, s.Reason, s.Fix, s.TimedOut = false, p.Reason, p.Fix, p.TimedOut
		}
	}
	if s.Mode == "on" {
		top := s.Project
		if top == "" {
			top = cwd()
		}
		s.BashRules = claudeBashRulesIn(claudeSettingsFiles(top))
	}
	return s
}

func sandboxStatus(asJSON bool, pinned string) (int, error) {
	s := sandboxNow(pinned)
	if asJSON {
		return 0, encodeJSON(s)
	}
	where := "; no project here (no git repository)"
	if s.Project != "" {
		where = "; project " + s.Project
	}
	if w := s.BashRules.warning(); w != "" {
		where += "; warning: " + w
	}
	for _, m := range s.MissingAllowWrite {
		where += "; " + missingAllowWriteLine(m)
	}
	for _, c := range s.ClosedAllowWrite {
		where += "; " + c.Line()
	}
	for _, i := range s.IgnoredDeployTools {
		where += "; " + i.Line()
	}
	for _, u := range s.UnusedWriteAreas {
		where += "; " + u.Line()
	}
	if s.RunRefused != "" {
		where += "; " + runRefusedLine + s.RunRefused
	}
	for _, e := range s.AcceptedEscapes {
		where += "; " + e
	}
	// One line: a project's folder holding a line end shows it escaped (T317).
	fmt.Fprintln(wordsOut, typed.Shown(s.line()+where))
	return 0, nil
}

// missingAllowWriteLine is what status and doctor say of a
// sandbox.allow_write folder that does not exist (T239).
func missingAllowWriteLine(m sandbox.MissingFolder) string {
	if m.Create {
		return "sandbox.allow_write folder " + m.Folder + " does not exist: the next sandboxed command creates it"
	}
	return "sandbox.allow_write folder " + m.Folder + " does not exist, and Jhon will not create it: " + m.Why
}

// sandbox is doctor's sandbox section: the mode and whether the sandbox
// can run. Where it cannot, with the mode set on every command of the
// model is refused: a problem, with the fix (T128f, L1352 F2); with the mode
// off, the default off Linux (D3) or on Linux where it cannot run (slices 8
// and 8b, L1375, L1379), a warning that the commands run unsandboxed, never
// a problem. The owner's off on Linux,
// where it can run, is a warning too: the guards leave the shell's writes
// outside the project to the sandbox, so they then run unguarded (T128f
// slice 7, L1367 gap 2). With the mode on, a second warning counts the Bash
// rules of Claude Code that no longer apply.
func (d doctor) sandbox() {
	d.o.Head("sandbox")
	s := sandboxNow("")
	switch {
	case s.CanRun && s.Mode == "off" && s.ModeSource == sandbox.ModeSettings && sandboxHost().OS == "linux":
		d.o.Warn(s.line() + "; " + sandboxOffUnguarded)
	case s.CanRun:
		d.o.OK(s.line())
	case s.Mode == "on" && s.TimedOut:
		d.o.Warn(s.line() + "; the model's commands are wrapped as usual, and fail with bubblewrap's message if it cannot start")
	case s.Mode == "on":
		d.o.Bad(s.line() + "; until then every command of the model is refused")
	default:
		d.o.Warn(s.line() + "; the model's commands run unsandboxed")
	}
	if w := s.BashRules.warning(); w != "" {
		d.o.Warn(w)
	}
	for _, m := range s.MissingAllowWrite {
		if !m.Create {
			d.o.Warn(missingAllowWriteLine(m))
		}
	}
	for _, c := range s.ClosedAllowWrite {
		d.o.Warn(c.Line())
	}
	for _, i := range s.IgnoredDeployTools {
		d.o.Warn(i.Line())
	}
	for _, u := range s.UnusedWriteAreas {
		d.o.Warn(u.Line())
	}
	for _, e := range s.AcceptedEscapes {
		d.o.Warn(e)
	}
	if l := deployProfilesLine(settings.Names("sandbox.deploy_tools"), settings.Names("sandbox.deploy_profiles")); l != "" {
		d.o.Warn(l)
	}
	if s.RunRefused != "" {
		if s.Mode == "on" {
			d.o.Bad(runRefusedLine + s.RunRefused + "; until then every command of the model is refused")
		} else {
			d.o.Warn(runRefusedLine + s.RunRefused)
		}
	}
}

// deployProfilesLine is doctor's line when the owner set deploy tools and
// listed no AWS profile the bridge may hand (T286 S3b, L92); "" otherwise.
func deployProfilesLine(tools, profiles []string) string {
	if len(tools) == 0 || len(profiles) > 0 {
		return ""
	}
	return "sandbox.deploy_tools is set and sandbox.deploy_profiles lists no AWS profile, so a script's deploy tool gets no credentials through the bridge; the owner lists one with `jhon settings set sandbox.deploy_profiles <profile>`"
}

// runRefusedLine opens what status and doctor say of a run refused for
// Jhon's own files (sandboxState.RunRefused).
const runRefusedLine = "jhon sandbox run runs nothing here: "

// mergeGateEntries are the merge gate's entries for an unsandboxed git line
// (hook.MergeGateUnsandboxed, T219 S5) in the repository of the pinned
// project, else of the working directory: none outside a repository under
// LDD.
func mergeGateEntries(pinned string) [][2]string {
	dir := pinned
	if dir == "" {
		dir = cwd()
	}
	return hook.MergeGateUnsandboxed(project.Root(dir))
}
