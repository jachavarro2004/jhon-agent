// T286 slice S2 (odd/tasks/phase2-guards.md L49, L50, L84): the guards,
// the notes and the audit of the bridge. The aws on PATH is the fake of
// t286_bridge_test.go, which records the calls that change something (s3,
// cloudformation, ec2) in ran.log where it runs.
package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// s2Box is a bridged box with sandbox.mode on and the project pinned as
// `jhon start` pins it, its environment, and the bash the wrap runs.
func s2Box(t *testing.T) (box, []string, string) {
	t.Helper()
	bash := realShell(t, "bash")
	b := bridged(t, "aws")
	b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\ndeploy_tools = [\"aws\"]\n")
	return b, append(append([]string{}, b.env...), "JHON_SANDBOX_PROJECT="+b.proj, "SHELL="+bash), bash
}

// viaBridge is a deploy note (DeployNoteAt) as it reads once n calls of
// its line's tool went through the bridge: one note, not two (S2).
func viaBridge(note string, n int) string {
	said := "1 call, in a sandbox of its own"
	if n > 1 {
		said = strconv.Itoa(n) + " calls, each in a sandbox of its own"
	}
	return strings.Replace(note, " ran in the sandbox, not outside it", " ran in the sandbox, not outside it (through Jhon's bridge: "+said+", without the owner's cloud credentials)", 1)
}

// ranLog is what the fake aws ran in folder, one call a line.
func ranLog(t *testing.T, folder string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "ran.log"))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// grantHint is the fix safety-guard names for a deploy call nobody can be
// asked about.
const grantHint = "deploy needs the owner's authorization. Ask the owner; they grant it by running `! jhon grant deploy [--for 30m]`"

// S2 item 1 (one judgement, not two), Claude Code: the hook asks once for
// the agent's line and the owner says yes (the runtime runs the wrapped
// command); the call that line writes then runs through the bridge without
// being asked or refused again, and the run's note says the line's own
// judgement covers it. That judgement holds for one run: the same wrapped
// command run again, or the line run with no hook at all, is judged call
// by call and refused, naming the grant. A script's call whose words the
// line does not write is judged in full in the same run; and a call the
// line writes that reaches a file a cloud *_FILE variable names stays
// refused, as in every mode.
func TestT286S2TheLinesJudgementHoldsForTheCallsItWrites(t *testing.T) {
	b, env, bash := s2Box(t)
	support.Write(t, b.proj, map[string]string{"other.sh": "aws s3 rm s3://b/y --recursive\n", "aws.conf": "[default]\nregion = " + secret + "\n"})
	env = append(env, "AWS_CONFIG_FILE=aws.conf")
	asked := func(line string) string {
		t.Helper()
		r, a := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, line)+`}`, true)
		if r.Code != 0 || a.Out.Decision != "ask" {
			t.Fatalf("pre-tool for %q: exit %d, stdout %q, stderr %q; want an ask", line, r.Code, r.Stdout, r.Stderr)
		}
		return a.command(t)
	}
	run := func(command string) support.Result {
		return support.Run(t, support.Cmd{Args: []string{bash, "-c", command}, Dir: b.proj, Env: env})
	}
	// A line that writes no deploy tool's call leaves no judgement behind.
	judged := filepath.Join(b.home, ".local", "state", "jhon", "bridge-lines")
	if r, _ := preTool(t, b, env, bashGuards, "Bash", `{"command":"echo hi | cat"}`, true); r.Code != 0 || exists(judged) {
		t.Errorf("pre-tool for echo hi: exit %d; a judgement folder %v; want none", r.Code, exists(judged))
	}
	line := "aws s3 rm s3://b/x --recursive | cat"
	wrapped := asked(line)
	if entries, _ := os.ReadDir(judged); len(entries) != 1 {
		t.Errorf("the hook's judgements: %d; want the one of the line", len(entries))
	}
	r := run(wrapped)
	x := "ran s3 rm s3://b/x --recursive"
	if got := ranLog(t, b.proj); !slices.Equal(got, []string{x}) || !strings.Contains(r.Stderr, "the line's own judgement covers aws s3 rm (the owner's yes to the line)") || strings.Contains(r.Stderr, "the bridge refused") {
		t.Errorf("the owner's yes to %q: ran %q, stderr %q; want the call run once, covered by the line's judgement", line, got, r.Stderr)
	}
	refused := "the bridge refused aws s3 rm: safety-guard judged it as the line `aws s3 rm s3://b/x --recursive`: aws s3 rm: " + grantHint
	if r := run(wrapped); !slices.Equal(ranLog(t, b.proj), []string{x}) || !strings.Contains(r.Stderr, "jhon sandbox: "+refused) {
		t.Errorf("the wrapped command run again: ran %q, stderr %q; want the call refused with %q", ranLog(t, b.proj), r.Stderr, refused)
	}
	if r := support.Jhon(t, b.proj, env, "sandbox", "run", "--project", b.proj, "--profile", "work", "--", bash, "-c", line); !slices.Equal(ranLog(t, b.proj), []string{x}) || !strings.Contains(r.Stderr, refused) {
		t.Errorf("the line with no hook: ran %q, stderr %q; want the call refused", ranLog(t, b.proj), r.Stderr)
	}
	r = run(asked(line + "; sh other.sh"))
	if got := ranLog(t, b.proj); !slices.Equal(got, []string{x, x}) || !strings.Contains(r.Stderr, "the bridge refused aws s3 rm: safety-guard judged it as the line `aws s3 rm s3://b/y --recursive`") {
		t.Errorf("the line and a script's other call: ran %q, stderr %q; want the line's call run and the script's refused", got, r.Stderr)
	}
	// The judgements cannot be forged: a sandboxed command cannot write
	// them, and safety-guard refuses an agent's line that would.
	forged := filepath.Join(judged, "x.json")
	if r := b.sh(t, b.proj, "", "echo {} > "+forged); r.Code == 0 || exists(forged) {
		t.Errorf("a sandboxed write of a judgement: exit %d, written %v; want it refused", r.Code, exists(forged))
	}
	payload := `{"hook_event_name":"PreToolUse","cwd":` + quoted(t, b.proj) + `,"tool_name":"Bash","permission_mode":"default","tool_input":{"command":` + quoted(t, "echo {} > "+forged) + `}}`
	if own := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "safety-guard", "--agent", "worker"}, Env: env, Stdin: payload}); own.Code != 2 || !strings.Contains(own.Stderr, "it writes into the grants directory") {
		t.Errorf("an agent's line that writes a judgement: exit %d, stderr %q; want it refused", own.Code, own.Stderr)
	}
	r = run(asked("aws s3 cp aws.conf s3://b/ | cat"))
	if got := ranLog(t, b.proj); len(got) != 2 || !strings.Contains(r.Stderr, "the file AWS_CONFIG_FILE names, which holds credentials") {
		t.Errorf("a written call that reaches the AWS_CONFIG_FILE file: ran %q, stderr %q; want it refused", got, r.Stderr)
	}
}

// piPreTool is pi's call of pre-tool for line: scoped to every agent, an
// interactive main session's payload, or a sub-agent's.
func piPreTool(t *testing.T, b box, env []string, line string, child bool) support.Result {
	t.Helper()
	who := `"permission_mode":"default"`
	if child {
		who = `"agent_id":"pi-child"`
	}
	payload := `{"hook_event_name":"PreToolUse","cwd":` + quoted(t, b.proj) + `,"tool_name":"Bash","tool_input":{"command":` + quoted(t, line) + `},` + who + `}`
	return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "pre-tool", "--agent", "*", "safety-guard"}, Env: env, Stdin: payload})
}

// S2 item 1, pi: an ask pi showed the owner, then the line pi runs in the
// sandbox, holds for the call the line writes. A sub-agent is never asked
// (the owner's rule): its line is refused with the grant, and the bridge,
// asked for the same call of a sub-agent's run, refuses it too.
func TestT286S2APiLineIsJudgedOnceAndASubAgentIsNeverAsked(t *testing.T) {
	b, env, bash := s2Box(t)
	line := "aws s3 rm s3://b/x --recursive | cat"
	if r := piPreTool(t, b, env, line, false); r.Code != 0 || !strings.Contains(r.Stdout, `"permissionDecision":"ask"`) {
		t.Fatalf("pi's pre-tool: exit %d, stdout %q, stderr %q; want an ask", r.Code, r.Stdout, r.Stderr)
	}
	r := support.Jhon(t, b.proj, env, "sandbox", "run", "--project", b.proj, "--profile", "work", "--", bash, "-c", line)
	if got := ranLog(t, b.proj); len(got) != 1 || !strings.Contains(r.Stderr, "the line's own judgement covers aws s3 rm") {
		t.Errorf("pi, the owner's yes: ran %q, stderr %q; want the call run", got, r.Stderr)
	}
	if r := piPreTool(t, b, env, line, true); r.Code != 2 || !strings.Contains(r.Stderr, grantHint) || strings.Contains(r.Stdout, "ask") {
		t.Errorf("a sub-agent's pre-tool: exit %d, stdout %q, stderr %q; want it refused with the grant, never asked", r.Code, r.Stdout, r.Stderr)
	}
	child := append(append([]string{}, env...), "JHON_PI_CHILD=1")
	if r := support.Jhon(t, b.proj, child, "sandbox", "run", "--project", b.proj, "--profile", "work", "--", bash, "-c", line); len(ranLog(t, b.proj)) != 1 || !strings.Contains(r.Stderr, grantHint) {
		t.Errorf("a sub-agent's run: ran %q, stderr %q; want the call refused with the grant", ranLog(t, b.proj), r.Stderr)
	}
}

// S2 item 4: a script's call through the bridge gets the verdict its own
// line gets from safety-guard where nobody can be asked, in every mode, a
// pi sub-agent's too: it runs where that line passes, and is refused with
// that line's own text where it does not. A deploy, a stack deleted, a
// recursive removal and instances terminated are refused in normal mode;
// a listing runs in every mode.
func TestT286S2ABridgedCallIsJudgedAsItsOwnLineInEveryMode(t *testing.T) {
	b := bridged(t, "aws")
	lines := []string{
		"aws cloudformation deploy --stack-name s --template-file t.yml",
		"aws cloudformation delete-stack --stack-name s",
		"aws s3 rm s3://b/x --recursive",
		"aws ec2 terminate-instances --instance-ids i-1",
		"aws s3 ls",
	}
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		if m := support.Jhon(t, b.proj, b.env, "mode", mode); m.Code != 0 {
			t.Fatalf("jhon mode %s: exit %d, %s", mode, m.Code, m.Out())
		}
		for _, child := range []bool{false, true} {
			env, who := b.env, ""
			if child {
				env, who = append(append([]string{}, b.env...), "JHON_PI_CHILD=1"), `,"agent_id":"pi-child"`
			}
			for _, line := range lines {
				payload := `{"hook_event_name":"PreToolUse","cwd":` + quoted(t, b.proj) + `,"tool_name":"Bash","tool_input":{"command":` + quoted(t, line) + `}` + who + `}`
				own := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "safety-guard", "--agent", "*"}, Env: env, Stdin: payload})
				if strings.Contains(own.Stdout, `"ask"`) {
					t.Errorf("%s, sub-agent %v, %q: its own line asks (%q); nobody can be asked", mode, child, line, own.Stdout)
				}
				if mode == "normal" && line != "aws s3 ls" && own.Code == 0 || line == "aws s3 ls" && own.Code != 0 {
					t.Errorf("%s, sub-agent %v, %q: own line exit %d, stderr %q", mode, child, line, own.Code, own.Stderr)
				}
				support.Write(t, b.proj, map[string]string{"call.sh": line + "\n"})
				before := len(ranLog(t, b.proj))
				r := support.Jhon(t, b.proj, env, "sandbox", "run", "--", "sh", "-c", "sh call.sh")
				ran := len(ranLog(t, b.proj)) > before || line == "aws s3 ls" && !strings.Contains(r.Stderr, "the bridge refused")
				why := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(own.Stderr, "\n", 2)[0], "safety-guard: "))
				switch {
				case own.Code == 0 && !ran:
					t.Errorf("%s, sub-agent %v, %q: its own line passes, the bridged call did not run: stderr %q", mode, child, line, r.Stderr)
				case own.Code != 0 && (ran || !strings.Contains(r.Stderr, "jhon sandbox: the bridge refused ") || !strings.Contains(r.Stderr, why)):
					t.Errorf("%s, sub-agent %v, %q: its own line is refused (%q); the bridged call: ran %v, stderr %q", mode, child, line, why, ran, r.Stderr)
				}
			}
		}
	}
}

// S2 item 2 (one note, not two): the run ends with one note for the
// bridge and the line, in the deploy note's own words: where the tool ran,
// how many calls went through the bridge, why it was not outside, what
// the bridge refused, each with its fix.
func TestT286S2OneNoteSaysWhatRanThroughTheBridge(t *testing.T) {
	b := bridged(t, "aws")
	bash := realShell(t, "bash")
	r := support.Jhon(t, b.proj, b.env, "sandbox", "run", "--project", b.proj, "--profile", "unsandboxed", "--", bash, "-c", "aws s3 ls | cat")
	if want := "aws ran in the sandbox, not outside it (through Jhon's bridge: 1 call, in a sandbox of its own, without the owner's cloud credentials): the line also runs cat, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls\n"; r.Stderr != want {
		t.Errorf("a line kept inside:\n%q\nwant\n%q", r.Stderr, want)
	}
	support.Write(t, b.proj, map[string]string{"deploy.sh": "aws s3 ls\naws s3 ls\n", "rm.sh": "aws s3 rm s3://b/x\naws s3 ls\n"})
	r = b.sh(t, b.proj, "", "sh deploy.sh")
	if want := "aws ran in the sandbox, not outside it (through Jhon's bridge: 2 calls, each in a sandbox of its own, without the owner's cloud credentials): a script or program the line runs called it, and aws runs outside the sandbox only on a line of its own; fix: run the script in your own terminal, or each of its aws lines alone\n"; r.Stderr != want {
		t.Errorf("a script:\n%q\nwant\n%q", r.Stderr, want)
	}
	r = b.sh(t, b.proj, "", "sh rm.sh")
	why := "safety-guard judged it as the line `aws s3 rm s3://b/x`: aws s3 rm: " + grantHint + " in this project, or in pi, which has no `!`, from /jhon:grants in the shell."
	want := "jhon sandbox: the bridge refused aws s3 rm: " + why + "\n" +
		"aws ran in the sandbox, not outside it (through Jhon's bridge: 1 call, in a sandbox of its own, without the owner's cloud credentials): a script or program the line runs called it, and aws runs outside the sandbox only on a line of its own; fix: run the script in your own terminal, or each of its aws lines alone; the bridge refused 1 call: aws s3 rm: " + why + "\n"
	if r.Stderr != want {
		t.Errorf("a script with a refused call:\n%q\nwant\n%q", r.Stderr, want)
	}
}

// S2 item 3: the bridge's record holds no value of a call: a stack name, a
// bucket, a profile's name and a key are kept out, the subcommand words
// and the options' names kept.
func TestT286S2TheBridgesRecordHoldsNoValue(t *testing.T) {
	b := bridged(t, "aws")
	support.Write(t, b.proj, map[string]string{"deploy.sh": "aws s3 ls s3://bucket-secret-1/key-secret-2 --profile profile-secret-3\naws cloudformation describe-stacks --stack-name stack-secret-4\n"})
	if r := b.sh(t, b.proj, "", "sh deploy.sh"); r.Code != 0 {
		t.Fatalf("exit %d, stderr %q", r.Code, r.Stderr)
	}
	data, err := os.ReadFile(filepath.Join(b.home, ".local", "state", "jhon", "bridge.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec struct {
			Call []string `json:"call"`
		}
		if err := json.Unmarshal([]byte(l), &rec); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, rec.Call)
	}
	if strings.Contains(string(data), "secret-") || len(calls) != 2 || strings.Join(calls[0], " ") != "s3 ls --profile" || strings.Join(calls[1], " ") != "cloudformation describe-stacks --stack-name" {
		t.Errorf("the record %s; want s3 ls --profile and cloudformation describe-stacks --stack-name, no value", data)
	}
}

// L86, the declined-ask residual at its root: safety-guard judges the
// program an agent's own `jhon sandbox run … -- <argv>` runs as it judges
// a wrapper's, so a crafted run of a line the owner declined is asked
// again (refused for a sub-agent, which nobody can ask), and the
// declined line's judgement, still waiting, covers nothing the owner did
// not answer. Its options are judged as what they are: --also-write as a
// write into its folder. The run pi builds around a line it judged gets
// the verdict of that line alone.
func TestT286ACraftedRunOfADeclinedLineIsAskedAgain(t *testing.T) {
	b, env, bash := s2Box(t)
	line := "aws s3 rm s3://b/x --recursive | cat"
	if _, a := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, line)+`}`, true); a.Out.Decision != "ask" {
		t.Fatalf("the line: %q; want an ask", a.Out.Decision)
	}
	// The owner declines: the wrapped command never runs, its judgement waits.
	judged := filepath.Join(b.home, ".local", "state", "jhon", "bridge-lines")
	if entries, _ := os.ReadDir(judged); len(entries) != 1 {
		t.Fatalf("the declined line's judgement: %d; want it waiting", len(entries))
	}
	deploy := "deploy: aws s3 rm"
	for _, crafted := range []string{
		"jhon sandbox run -- bash -c '" + line + "'",
		"jhon sandbox run --project " + b.proj + " --profile unsandboxed -- " + bash + " -c '" + line + "'",
		"/usr/local/bin/jhon sandbox run --no-project -- aws s3 rm s3://b/x --recursive",
		"nice jhon sandbox run -- env X=1 aws s3 rm s3://b/x --recursive",
	} {
		r, a := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, crafted)+`}`, true)
		if r.Code != 0 || a.Out.Decision != "ask" || !strings.Contains(a.Out.Reason, deploy) {
			t.Errorf("the owner's session, %q: exit %d, decision %q (%q), stderr %q; want the deploy asked again", crafted, r.Code, a.Out.Decision, a.Out.Reason, r.Stderr)
		}
		if r, _ := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, crafted)+`}`, false); r.Code != 2 || !strings.Contains(r.Stderr, grantHint) {
			t.Errorf("a sub-agent, %q: exit %d, stdout %q, stderr %q; want it refused with the grant", crafted, r.Code, r.Stdout, r.Stderr)
		}
		if r := piPreTool(t, b, env, crafted, true); r.Code != 2 || !strings.Contains(r.Stderr, grantHint) {
			t.Errorf("a pi sub-agent, %q: exit %d, stderr %q; want it refused with the grant", crafted, r.Code, r.Stderr)
		}
	}
	// --also-write is a write into its folder: a credentials folder is
	// refused as any write there is.
	ssh := filepath.Join(b.home, ".ssh")
	if r, _ := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, "jhon sandbox run --also-write "+ssh+" -- true")+`}`, true); r.Code != 2 || !strings.Contains(r.Stderr, ".ssh") {
		t.Errorf("--also-write ~/.ssh: exit %d, stdout %q, stderr %q; want it refused", r.Code, r.Stdout, r.Stderr)
	}
	// pi's own run of a line it judged adds nothing to that line's verdict.
	for _, inner := range []string{"echo hi | cat", line} {
		_, alone := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, inner)+`}`, true)
		_, wrapped := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, "jhon sandbox run --project "+b.proj+" --profile work -- "+bash+" -c '"+inner+"'")+`}`, true)
		if alone.Out.Decision != wrapped.Out.Decision || alone.Out.Reason != wrapped.Out.Reason {
			t.Errorf("%q alone %q (%q), in pi's run %q (%q); want the same verdict", inner, alone.Out.Decision, alone.Out.Reason, wrapped.Out.Decision, wrapped.Out.Reason)
		}
	}
}
