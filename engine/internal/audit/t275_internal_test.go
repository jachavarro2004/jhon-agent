package audit

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/js"
)

// A1 (its round): every refusal the hook builds for a run that could not
// judge is a timeout of its kind, whatever judged (a guard, "the sandbox
// wrap", none) and whatever the git it names holds, built through the
// hook's own functions so a reworded refusal fails here; plain (pi) and
// after Claude Code's hook-error prefix.
func TestT275TheHooksOwnRefusalsAreTimeoutsOfTheirKind(t *testing.T) {
	prefix := "PreToolUse:Bash hook error: [jhon hook pre-tool --agent '*' safety-guard vcs-guard route-guard]: "
	for _, c := range []struct{ judging, by string }{{"the sandbox wrap", "the sandbox wrap"}, {"route-guard", "route-guard"}, {"", "pre-tool"}, {"pre-tool", "pre-tool"}} {
		who := hook.Who("pre-tool", c.judging)
		for _, r := range []struct{ text, class string }{
			{hook.ExpiryRefusal(who, 9*time.Second, nil), timeoutWatchdog},
			{hook.ExpiryRefusal(who, 9*time.Second, []string{"git -C /work/a(1) status --porcelain", "git -C /work/b rev-parse HEAD"}), timeoutWatchdog},
			{hook.ExpiryRefusal(who, 1500*time.Millisecond, nil), timeoutWatchdog},
			{hook.StallRefusal(who, []string{"git status (in /work/a(1)) did not answer in 5s", "git rev-parse --show-toplevel (in /work/b) did not answer in 5s"}), timeoutGitStall},
		} {
			for _, text := range []string{r.text, prefix + r.text} {
				e, ok := classifyResult(text)
				g, cls, stop := e.stop()
				if !ok || e.Kind != KindTimeout || e.Class != r.class || e.By != c.by || !stop || g != "hook-timeout" {
					t.Errorf("%.90q: %v %s|%s|%s (%s %s); want a %s timeout by %s", text, ok, e.Kind, e.By, e.Class, g, cls, r.class, c.by)
				}
			}
		}
	}
}

// writeTranscript writes a transcript of lines under dir/folder.
func writeTranscript(t *testing.T, dir, folder, name string, lines ...string) string {
	t.Helper()
	p := filepath.Join(dir, folder, name)
	must(t, os.MkdirAll(filepath.Dir(p), 0o700))
	must(t, os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return p
}

// A3 (its round): a note is read only where the guards give it. pi: a part
// after the tool's output that opens with a note, up to its first blank
// line (the formatter's note follows there); Claude Code: a PreToolUse
// hook's additionalContext, at its start or after another note's "; ". A
// later part, a reminder or a formatter's line that quotes a note is none,
// and names no pass.
func TestT275ANoteIsReadOnlyWhereTheGuardsGiveIt(t *testing.T) {
	dir := t.TempDir()
	quoted := "note (not a refusal; the call ran): allowed by the owner's yolo mode: push: git push"
	pi := writeTranscript(t, dir, "--work-p--", "2026-11-21T09-00-00-000Z_s.jsonl",
		`{"type":"session","version":3,"id":"s","timestamp":"2026-11-21T09:00:00.000Z","cwd":"/work/p"}`,
		`{"type":"message","id":"a","timestamp":"2026-11-21T09:00:01.000Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"out\n"},{"type":"text","text":"rg: docs/a.md: `+quoted+`"}],"isError":false,"durationMs":1}}`,
		`{"type":"message","id":"b","timestamp":"2026-11-21T09:00:02.000Z","message":{"role":"toolResult","toolCallId":"c2","toolName":"bash","content":[{"type":"text","text":"out\n"},{"type":"text","text":"jhon (LDD): a reminder\n`+quoted+`"}],"isError":false,"durationMs":1}}`,
		`{"type":"message","id":"c","timestamp":"2026-11-21T09:00:03.000Z","message":{"role":"toolResult","toolCallId":"c3","toolName":"edit","content":[{"type":"text","text":"edited\n"},{"type":"text","text":"advisory (not a refusal; the call ran): x: why\n\njhon: gofmt reformatted a.go; `+quoted+`"}],"isError":false,"durationMs":1}}`,
		`{"type":"message","id":"d","timestamp":"2026-11-21T09:00:04.000Z","message":{"role":"toolResult","toolCallId":"c4","toolName":"bash","content":[{"type":"text","text":"`+quoted+`"}],"isError":false,"durationMs":1}}`,
	)
	cc := writeTranscript(t, dir, "-work-p", "s.jsonl",
		`{"type":"attachment","entrypoint":"cli","uuid":"u1","timestamp":"2026-11-20T10:00:01.000Z","attachment":{"type":"hook_additional_context","hookName":"PreToolUse:Bash","hookEvent":"PreToolUse","toolUseID":"t1","content":["context of a hook\n`+quoted+`"]}}`,
		`{"type":"attachment","entrypoint":"cli","uuid":"u2","timestamp":"2026-11-20T10:00:02.000Z","attachment":{"type":"hook_additional_context","hookName":"PreToolUse:Bash","hookEvent":"PreToolUse","toolUseID":"t2","content":["delivery note (not a refusal; the call ran): r; `+quoted+`"]}}`,
	)
	for path, want := range map[string][]string{
		pi: {"note|safety-guard|advisory|c3"},
		cc: {"note|route-guard|delivery|t2", "allowed|yolo|push|t2", "note|mode|allowed by mode|t2"},
	} {
		var got []string
		for _, e := range SessionFriction(path).Events {
			got = append(got, e.Kind+"|"+e.By+"|"+e.Class+"|"+e.ID)
		}
		eq(t, filepath.Base(filepath.Dir(path)), got, want)
	}
}

// A4 (its round): --all states the stops as the phase gate's classify
// counts them beside its own, and the files it would call sessions; a call
// a session gives twice is counted once, its copy under repeated.
func TestT275TheFleetStatesTheBaselinesTerms(t *testing.T) {
	var results []Audited
	for _, dir := range []string{"friction-claude", "friction-pi"} {
		p := fixture(t, dir)
		results = append(results, Audited{Path: p, Friction: SessionFriction(p)})
	}
	refused := `"safety-guard: refused: git push --force: it rewrites history. This is destructive or irreversible, and never granted to an agent."`
	dup := writeTranscript(t, t.TempDir(), "-work-q", "s.jsonl",
		`{"type":"user","entrypoint":"cli","timestamp":"2026-11-20T10:00:01.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"q1","content":`+refused+`,"is_error":true}]}}`,
		`{"type":"user","entrypoint":"cli","timestamp":"2026-11-20T10:00:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"q1","content":`+refused+`,"is_error":true}]}}`,
	)
	results = append(results, Audited{Path: dup, Friction: SessionFriction(dup)})
	ff := aggregateFriction(results, math.Inf(-1))
	total, _, _ := ff.Count.Stops()
	eq(t, "results, stops, as T270 counted, files", [4]int{ff.Count.ToolResults, total, ff.StopsAsT270, ff.Files}, [4]int{19, 8, 6, 3})
	eq(t, "repeated", *ff.LeftOut[repeatedCopy], FrictionTally{ToolResults: 1, Stops: 1})
	b := js.Prop(ff.Value(), "baseline")
	eq(t, "baseline", js.StringifyValueCompact(js.Obj("stops_as_t270", js.Prop(b, "stops_as_t270"), "per_100_as_t270", js.Prop(b, "per_100_as_t270"), "files_of_counted_sessions", js.Prop(b, "files_of_counted_sessions"))),
		`{"stops_as_t270":6,"per_100_as_t270":31.579,"files_of_counted_sessions":3}`)
	if d, _ := js.Prop(b, "differences").([]any); len(d) != len(BaselineDifferences) {
		t.Errorf("differences %v", d)
	}
}

// T275's rules read through the reader's own parts: the notes a note text
// holds, a timeout's guard, and the phase gate's classes (t275_test.go
// reads them through the report).

// b: a mode's note names its mode and classes, from a workspace's primary
// too; a sandbox opening by the owner's grant or his yes for the session
// is a pass of outside-write.
func TestT275NotesNameTheirPasses(t *testing.T) {
	var got []string
	for _, e := range readNotes("note (not a refusal; the call ran): allowed by the owner's yolo mode, from /w/primary: deploy: aws s3 sync; "+
		"note (not a refusal; the call ran): the sandbox opens /w/q for writing for this line only, by the owner's outside-write grant and the owner's yes for this session", "c1", "T") {
		got = append(got, e.Kind+"|"+e.By+"|"+e.Class)
	}
	eq(t, "notes", got, []string{"allowed|yolo|deploy", "note|mode|allowed by mode", "allowed|grant|outside-write", "allowed|session yes|outside-write", "note|safety-guard|sandbox opening"})
}

// c: the watchdog's refusal with no guard named is the hook's.
func TestT275AWatchdogTimeoutWithNoGuardIsTheHooks(t *testing.T) {
	e, ok := classifyResult("jhon: jhon hook pre-tool did not answer in 9s; the call is refused, as every call no guard judged is.")
	eq(t, "watchdog with no guard named", [3]any{ok, e.By, e.Class}, [3]any{true, "pre-tool", "watchdog"})
}

// d: the stop classes are the phase gate's own, regex for regex, and its
// classify's cases class the same here.
func TestT275StopClassesAreThePhaseGatesOwn(t *testing.T) {
	b, err := os.ReadFile("../../../tools/phasegate/friction.go")
	must(t, err)
	src := string(b)
	block := src[strings.Index(src, "var stopClasses = "):]
	block = block[:strings.Index(block, "\n}\n")]
	theirs := regexp.MustCompile("\\{\"([^\"]+)\", regexp\\.MustCompile\\(`([^`]*)`\\)\\}").FindAllStringSubmatch(block, -1)
	var want, got []string
	for _, m := range theirs {
		want = append(want, m[1]+" "+m[2])
	}
	for _, c := range stopClasses {
		got = append(got, c.name+" "+c.re.String())
	}
	eq(t, "classes", got, want)
	for _, c := range []struct{ text, guard, class string }{
		{"safety-guard: refused: cat .env: it reads a file that holds credentials", "safety-guard", "credentials match"},
		{"inspect-guard: shell syntax is not allowed here: |", "inspect-guard", "inspect shell syntax"},
		{"route-guard: Prism review is due before delivery (c1)", "route-guard", "review due"},
		{"jhon hook pre-tool did not answer in 10s; the call is refused. Do not run the same call again", "hook-timeout", "hook timeout"},
		// T343: pi's words today, which say the call may be run once more.
		{"jhon hook pre-tool did not answer in 10s; the call is refused. Run the same call once more: a first read of a large repository can be slow, and the second is usually not.", "hook-timeout", "hook timeout"},
		{"  \nsafety-guard: refused: git push --force: it rewrites history", "safety-guard", "other"},
		{"safety-guard: > src/report.txt: outside-write needs the owner's authorization. Ask the owner", "safety-guard", "owner's grant"},
		{"jhon sandbox: bubblewrap refused the sandbox because a folder changed while it mounted it, so nothing was run; fix: run the command again", "sandbox", "did not start"},
	} {
		e, ok := classifyResult(c.text)
		g, cls, stop := e.stop()
		if !ok || !stop || g != c.guard || cls != c.class {
			t.Errorf("%.60q: %q %q; want %q %q", c.text, g, cls, c.guard, c.class)
		}
	}
	for _, text := range []string{
		strings.Repeat("x", 80) + " route-guard: refused: x",
		strings.Repeat("y", 100) + " did not answer in 10s; the call is refused",
		"delivery note (not a refusal; the call ran): this change alters behaviour. The merge to main stops without it.",
		"sandbox on; it cannot run here: bubblewrap cannot start a sandbox (bwrap: setting up uid map: Read-only file system); fix: turn unprivileged user namespaces on",
	} {
		if e, ok := classifyResult(text); ok {
			t.Errorf("%.60q is no stop: %+v", text, e)
		}
	}
}
