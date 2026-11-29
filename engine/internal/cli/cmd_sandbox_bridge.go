package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/sandbox"
)

// runBridge is the bridge of a work run of in started with bwrap (T286,
// sandbox.NewBridge), nil when the run has none: on a terminal (the run
// becomes bubblewrap, and nothing stays to listen), inside a sandbox, or
// with no deploy tool the bridge carries (sandbox.BridgeTools: deploy_tools
// empty, or none installed where a line of its own would run it). A
// bridge that cannot be set up is said on stderr and the run goes on
// without it, as before the bridge: a call then reaches what it reached.
func runBridge(in sandbox.Input, bwrap string) *sandbox.Bridge {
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
		b, err = sandbox.NewBridge(in, tools, jhon, sandbox.ToolSandbox(bwrap, in), bridgeJudge(in))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "jhon sandbox: the bridge for sandbox.deploy_tools could not be set up (%v), so the command runs without it: a script's call of a deploy tool runs in this sandbox, as a line that is not alone does; fix: run the deploy tool on a line of its own\n", err)
		return nil
	}
	b.Audit(bridgeAudit)
	return b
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
//     as pre-tool hands a Bash call to it, with the project's mode and
//     grants, in the call's folder, as the agent of this run (a pi
//     sub-agent where the run is one's): its refusal is the call's, and so
//     is an ask, which nobody can answer inside a script (D2), its text
//     naming the grant that covers it; a note (a mode that let it
//     through, with the mode's own audit record) goes to the run's end.
func bridgeJudge(in sandbox.Input) sandbox.Judge {
	return func(call sandbox.BridgeCall) (refusal, kind, note string) {
		if why := sandbox.BridgeCredentialsReach(in.Fresh(), call); why != "" {
			return why, "credentials", ""
		}
		return bridgeGuards(call)
	}
}

// bridgeGuards is safety-guard's judgement of call's line (bridgeJudge).
func bridgeGuards(call sandbox.BridgeCall) (refusal, kind, note string) {
	line := sandbox.BridgeLine(call)
	input := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": line}, "cwd": call.Cwd}
	if os.Getenv("JHON_PI_CHILD") == "1" {
		input["agent_id"] = "pi-child"
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return "its line could not be given to the guards (" + err.Error() + ")", "guards", ""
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
		return judged + text, "safety-guard", ""
	}
	var answer struct {
		Out struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
			Context  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if out.Len() > 0 && json.Unmarshal(out.Bytes(), &answer) != nil {
		return judged + "its answer could not be read", "safety-guard", ""
	}
	if answer.Out.Decision == "ask" {
		return judged + answer.Out.Reason + "; a call from a script has nobody to ask, so it runs once the owner's mode or a grant covers it", "safety-guard", ""
	}
	return "", "", answer.Out.Context
}

// bridgeAudit records a call the bridge took in the bridge's record
// (grant.RecordBridgeCall): its subcommand and its options' names, never a
// value; a record that cannot be written refuses nothing.
func bridgeAudit(e sandbox.BridgeEnded) {
	root := project.Root(e.Call.Cwd)
	rec := grant.BridgeCall{At: isodate.Format(time.Now()), Root: root, Run: os.Getpid(), Tool: e.Call.Tool, Call: sandbox.BridgeAuditWords(e.Call.Args),
		Cwd: e.Call.Cwd, Ran: e.Refused == "", Refused: e.Refused, Mode: grant.ModeOf(root).Mode}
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
	_ = grant.RecordBridgeCall(rec)
}
