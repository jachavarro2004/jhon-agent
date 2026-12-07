package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// runBridge is the bridge of a work run of in started with bwrap (T286,
// sandbox.NewBridge), nil when the run has none: on a terminal (the run
// becomes bubblewrap, and nothing stays to listen), inside a sandbox, or
// with no deploy tool the bridge carries (sandbox.BridgeTools: deploy_tools
// empty, or none installed where a line of its own would run it). A
// bridge that cannot be set up is said on stderr and the run goes on
// without it, as before the bridge: a call then reaches what it reached.
//
// program is what the run runs (its words after `--`): the agent's line in
// it (hook.WrappedCommand) and the hook's judgement of that line, which
// the run takes once (grant.TakeJudgedLine), decide which calls the line's
// own judgement covers (bridgeJudge).
func runBridge(in sandbox.Input, bwrap string, program []string) *sandbox.Bridge {
	if !supervisedOutput() || len(in.DeployTools) == 0 || sandbox.Inside() {
		return nil
	}
	tools := sandbox.BridgeTools(sandbox.ThisHost(), in)
	if len(tools) == 0 {
		return nil
	}
	jhon, err := os.Executable()
	if err == nil && !filepath.IsAbs(jhon) {
		err = fmt.Errorf("jhon's own path %s is not absolute", jhon)
	}
	var b *sandbox.Bridge
	if err == nil {
		written, by := judgedCalls(tools, program)
		b, err = sandbox.NewBridge(in, tools, jhon, sandbox.ToolSandbox(bwrap, in), bridgeJudge(in, written, by))
	}
	if err != nil {
		fmt.Fprintf(wordsErr, "jhon sandbox: the bridge for sandbox.deploy_tools could not be set up (%v), so the command runs without it: a script's call of a deploy tool runs in this sandbox, as a line that is not alone does; fix: run the deploy tool on a line of its own\n", err)
		return nil
	}
	b.Audit(bridgeAuditFor(project.Root(in.Cwd)))
	if err := setBroker(b, in, tools, jhon); err != nil {
		fmt.Fprintf(wordsErr, "jhon sandbox: the bridge cannot hand the owner's AWS credentials (%v), so its AWS calls run without them; fix: run the deploy tool on a line of its own\n", err)
	}
	return b
}

// setBroker gives b the owner's credentials broker (T286 S3a) when it
// carries an AWS tool (sandbox.BrokeredTools) and the owner's AWS CLI is
// installed where a line of its own would run it: the profiles the
// owner's AWS config names (sandbox.AWSProfiles, read here, outside), and
// their credentials got by that CLI with this process's environment, the
// owner's, and a PATH no sandboxed command may change (sandbox.OutsidePath).
// With no such CLI, or no AWS config or shared credentials file of the
// owner's, there is no broker: the calls run without credentials, as before
// it, and say so.
func setBroker(b *sandbox.Bridge, in sandbox.Input, tools []sandbox.BridgeTool, jhon string) error {
	if !slices.ContainsFunc(tools, func(t sandbox.BridgeTool) bool { return slices.Contains(sandbox.BrokeredTools, t.Name) }) {
		return nil
	}
	aws := sandbox.TrustedTool(sandbox.ThisHost(), in, "aws")
	if aws == "" {
		return nil
	}
	// An owner with no AWS config and no shared credentials file has no
	// profile to hand: the calls run without credentials, as before the
	// broker (credentials only in the owner's environment are not handed).
	config, credentials := sandbox.OwnerAWSConfig(in)
	if config == "" && credentials == "" {
		return nil
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "PATH=") })
	env = append(env, "PATH="+sandbox.OutsidePath(in))
	// Only the profiles the owner listed in sandbox.deploy_profiles, read
	// here, outside the sandbox (T286 S3b, L92).
	listed := settings.Names("sandbox.deploy_profiles")
	br := sandbox.NewBroker(sandbox.BrokerProfiles(sandbox.AWSProfiles(config, credentials), listed), sandbox.OwnerFetcher(aws, env))
	br.Listed = listed
	return b.SetBroker(br, in, jhon)
}

// judgedCalls are the calls of tools that the agent's line in program
// writes (sandbox.WrittenCalls) when the pre-tool hook judged that line
// for this run (grant.TakeJudgedLine), and what judged it: "the owner's
// yes to the line" after an ask, "the line's judgement" when the guards let
// it through. nil, "" when the line writes none, is no line the runtimes
// build, or has no judgement waiting: each call is then judged in full.
//
// The judgement is the hook's, written outside every sandbox in Jhon's
// state, which no sandboxed command can write and the guards refuse to an
// agent as a grant is refused; the line is this run's own argument, which
// nothing inside the sandbox can change. A script inside gains nothing
// from it: a call it makes is covered only when its words are the very
// call the line writes, which the hook judged and the owner said yes to.
func judgedCalls(tools []sandbox.BridgeTool, program []string) ([][]string, string) {
	line := hook.WrappedCommand(program)
	if line == "" {
		return nil, ""
	}
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	written := sandbox.WrittenCalls(line, names)
	if len(written) == 0 {
		return nil, ""
	}
	wd, err := os.Getwd()
	if err != nil {
		return nil, ""
	}
	j, ok := grant.TakeJudgedLine(line, wd, time.Now())
	if !ok {
		return nil, ""
	}
	if j.Decision == "ask" {
		return written, "the owner's yes to the line"
	}
	return written, "the line's judgement"
}

// judging keeps the guards to one call at a time: they run in this
// process, as a hook's process runs them one at a time.
var judging sync.Mutex

// bridgeJudge is how a run's bridge judges a call before its tool runs
// (T286 S2), as its line of its own would be judged, and never weaker:
//
//   - an argument that reaches a credentials file is refused in every
//     mode, by the bridge's own rule (sandbox.BridgeCredentialsReach, S10);
//   - the line (sandbox.BridgeLine) goes to safety-guard in this process,
//     as pre-tool hands a Bash call to it, with the mode and grants of the
//     RUN's project, never of the call's folder, which the script picks
//     (L100 B3): it is judged from the folder the run started in, with a
//     leading `cd <the call's folder> &&` where the call was made
//     elsewhere, as the hook judges such a line of the agent's (a cd into
//     another repository lends a line nothing); as the agent of this run (a pi
//     sub-agent where the run is one's): its refusal is the call's, and so
//     is an ask, which nobody can answer inside a script (D2), its text
//     naming the grant that covers it; a note (a mode that let it
//     through, with the mode's own audit record) goes to the run's end;
//   - one judgement, not two (T286 S2): a call the agent's line itself
//     writes, when the hook judged that line for this run (written, by:
//     judgedCalls), is not asked or refused again for what the hook
//     decided: an ask its own line would raise is the line's, which the
//     owner answered or a mode or grant covered, and the call runs with
//     that said at the run's end. A refusal that holds in every mode (the
//     credentials above, safety-guard's hard line) still refuses it.
func bridgeJudge(in sandbox.Input, written [][]string, by string) sandbox.Judge {
	return func(call sandbox.BridgeCall) sandbox.Verdict {
		if why := sandbox.BridgeCredentialsReach(in.Fresh(), call); why != "" {
			return sandbox.Verdict{Refusal: why, Kind: "credentials"}
		}
		if by != "" && sandbox.Written(call, written) {
			return bridgeGuards(call, by, in.Cwd)
		}
		return bridgeGuards(call, "", in.Cwd)
	}
}

// bridgeGuards is safety-guard's judgement of call's line (bridgeJudge);
// by, for a call the line's own judgement covers, is what judged it: its
// line is then judged as a call the owner could be asked about, and an
// ask is covered by that judgement.
func bridgeGuards(call sandbox.BridgeCall, by, runCwd string) sandbox.Verdict {
	line := sandbox.BridgeLine(call)
	if call.Cwd != runCwd {
		line = "cd '" + strings.ReplaceAll(call.Cwd, "'", `'\''`) + "' && " + line
	}
	input := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": line}, "cwd": runCwd}
	switch {
	case by != "":
		input["permission_mode"] = "default"
	case os.Getenv("JHON_PI_CHILD") == "1":
		input["agent_id"] = "pi-child"
	}
	refused := func(why string) sandbox.Verdict { return sandbox.Verdict{Refusal: why, Kind: "safety-guard"} }
	payload, err := json.Marshal(input)
	if err != nil {
		return sandbox.Verdict{Refusal: "its line could not be given to the guards (" + err.Error() + "); fix: run that line alone", Kind: "guards"}
	}
	var out, errs bytes.Buffer
	judging.Lock()
	code := hook.SafetyGuard([]string{"--agent", "*"}, hook.IO{In: bytes.NewReader(payload), Out: &out, Err: &errs})
	judging.Unlock()
	judged := "safety-guard judged it as the line `" + line + "`: "
	if code != 0 {
		text := strings.TrimSpace(strings.TrimPrefix(errs.String(), "safety-guard: "))
		if text == "" {
			text = fmt.Sprintf("it exited %d", code)
		}
		return refused(judged + text)
	}
	var answer struct {
		Out struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
			Context  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if out.Len() > 0 && json.Unmarshal(out.Bytes(), &answer) != nil {
		return refused(judged + "its answer could not be read; fix: run that line alone")
	}
	if answer.Out.Decision == "ask" && by != "" {
		return sandbox.Verdict{Covered: by}
	}
	if answer.Out.Decision == "ask" {
		return refused(judged + answer.Out.Reason + "; fix: a call from a script has nobody to ask: the owner runs `jhon grant` for it, or the agent runs that line alone, where the owner is asked")
	}
	return sandbox.Verdict{Note: answer.Out.Context}
}

// bridgeAuditFor records a call the bridge took in the bridge's record
// (grant.RecordBridgeCall): its subcommand and its options' names, never a
// value, and the mode of runRoot, the run's project, which judged it; a
// record that cannot be written refuses nothing.
func bridgeAuditFor(runRoot string) func(sandbox.BridgeEnded) {
	return func(e sandbox.BridgeEnded) { bridgeAudit(e, runRoot) }
}

func bridgeAudit(e sandbox.BridgeEnded, runRoot string) {
	root := project.Root(e.Call.Cwd)
	now := time.Now()
	rec := grant.BridgeCall{At: isodate.Format(now), Started: isodate.Format(now.Add(-e.Duration)), Root: root, Run: os.Getpid(), Tool: e.Call.Tool, Call: sandbox.BridgeAuditWords(e.Call.Tool, e.Call.Args),
		Cwd: e.Call.Cwd, Ran: e.Refused == "", Refused: e.Refused, Mode: grant.ModeOf(runRoot).Mode}
	if rec.Call == nil {
		rec.Call = []string{}
	}
	if os.Getenv("JHON_PI_CHILD") == "1" {
		rec.Agent = "pi-child"
	}
	if rec.Ran {
		exit := e.Exit
		rec.Exit, rec.DurationMs = &exit, e.Duration.Milliseconds()
	}
	// The profile and how many times its credentials were handed, never a
	// value of them (S3a).
	rec.Profile, rec.Credentials = e.Profile, e.Handed
	_ = grant.RecordBridgeCall(rec)
}
