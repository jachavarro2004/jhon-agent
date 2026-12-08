package review

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// The native Prism review's Claude Code variant (T118d, L704, L706, L1150): `jhon
// review run` runs each facet prompt `start` gives through `claude -p`, all
// facets at once, then the challenger and the arbiter the same way, then
// `record`; any call that fails records nothing and names the facet agents.
// A fake `claude` stands in: it records its argv and stdin and answers what
// the test put in its directory. The real claude never runs.

// claudeArgs is the exact argv of one review call on model: no settings
// load, and --effort only when the profile names one.
func claudeArgs(model, effort string) []string {
	args := []string{"-p", "--tools", "", "--disallowedTools", "mcp__*", "--output-format", "json", "--max-turns", "1", "--no-session-persistence", "--setting-sources", ""}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return append(args, "--model", model)
}

// The models the fake tells apart, one per routing key.
const claudeProfile = `{"active":"p","profiles":{"p":{"agents":{` +
	`"prism-safety":{"claude-code":"m-risk","pi":"prov/pi-risk@low"},"prism-behavior":{"claude-code":"m-rel@high"},` +
	`"prism-challenger":{"claude-code":"m-ref@low"},"prism-arbiter":{"claude-code":"m-val"}}}}}`

// fakeClaude writes a `claude` into a fresh directory: each call appends its
// model to order, writes its argv (one per line) to <model>.args and its
// stdin to <model>.stdin; a facet call waits until both facets have arrived
// (10 s at most, else exit 3), so facets run one after the other fail, and
// after.<model> makes it wait (as long) for the file it names. Then
// exit.<model> makes it exit with that code, sleep.<model> makes it hang
// (a child `sleep 60` it waits for; <model>.child and then <model>.pid hold
// their pids), else it prints answer.<model>.
func fakeClaude(t *testing.T) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a POSIX shell script")
	}
	dir = lddtest.Temp(t)
	script := `#!/bin/sh
log='` + dir + `'
model=""; prev=""
for a in "$@"; do [ "$prev" = "--model" ] && model="$a"; prev="$a"; done
printf '%s\n' "$@" > "$log/$model.args"
cat > "$log/$model.stdin"
echo "$model" >> "$log/order"
case "$model" in m-risk|m-rel)
  : > "$log/arrived.$model"
  i=0
  while [ ! -f "$log/arrived.m-risk" ] || [ ! -f "$log/arrived.m-rel" ]; do
    i=$((i+1)); [ $i -gt 200 ] && { echo "barrier: the other facet never came" >&2; exit 3; }
    sleep 0.05
  done ;;
esac
if [ -f "$log/after.$model" ]; then
  i=0
  while [ ! -f "$log/$(cat "$log/after.$model")" ]; do
    i=$((i+1)); [ $i -gt 200 ] && { echo "after: $(cat "$log/after.$model") never came" >&2; exit 3; }
    sleep 0.05
  done
fi
[ -f "$log/exit.$model" ] && { echo "API Error: overloaded" >&2; exit "$(cat "$log/exit.$model")"; }
[ -f "$log/sleep.$model" ] && { sleep 60 & echo $! > "$log/$model.child"; echo $$ > "$log/$model.pid"; wait; exit 0; }
cat "$log/answer.$model"
`
	support.Write(t, dir, map[string]string{"claude": script})
	if err := os.Chmod(filepath.Join(dir, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// envelope is claude -p's --output-format json answer whose result is text.
func envelope(t *testing.T, text string) string {
	t.Helper()
	return mustJSON(t, map[string]any{"type": "result", "subtype": "success", "is_error": false, "duration_ms": 1200, "duration_api_ms": 1100,
		"num_turns": 1, "result": text, "session_id": "00000000-0000-4000-8000-000000000000", "total_cost_usd": 0.01,
		"usage": map[string]any{"input_tokens": 10, "output_tokens": 20}})
}

// claudeAnswers puts the canned answers for subject in dir: risk finds
// nothing, reliability one WARNING that stands and is unconfirmed. It returns
// the record's input the pi path sends for the same answers.
func claudeAnswers(t *testing.T, dir, subject string) string {
	t.Helper()
	finding := map[string]any{"location": "src/app.py:2", "severity": "WARNING", "claim": "sum of nothing is 0", "proof_refs": []string{"src/app.py:2"}}
	risk, rel := facetJSON(subject, "safety"), facetJSON(subject, "behavior", finding)
	challenger := role(subject, "challenger", map[string]any{"finding_id": "behavior-1", "outcome": "stands", "reason": "src/app.py:2"})
	arbiter := role(subject, "arbiter", map[string]any{"finding_id": "behavior-1", "outcome": "unconfirmed", "reason": "no caller passes nothing"})
	support.Write(t, dir, map[string]string{
		"answer.m-risk": envelope(t, "Reviewed.\n"+mustJSON(t, risk)),
		"answer.m-rel":  envelope(t, "```json\n"+mustJSON(t, rel)+"\n```"),
		"answer.m-ref":  envelope(t, mustJSON(t, challenger)),
		"answer.m-val":  envelope(t, mustJSON(t, arbiter)),
	})
	return mustJSON(t, map[string]any{"facets": []any{risk, rel}, "challenger": challenger, "arbiter": arbiter})
}

// steps ends a run's fallback line: the base each facet agent freezes
// against, the subject, and the record of their answers (T340).
const steps = ", each with `jhon review freeze --base [0-9a-f]{40}` \\(subject [0-9a-f]{64}\\); record their answers with " +
	"`jhon review record --subject [0-9a-f]{64} --base [0-9a-f]{40} --facet <answer> \\.\\.\\. --challenger <answer> --arbiter <answer>`\n$"

func withPath(env []string, dir string) []string {
	return append(env, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func lines(t *testing.T, file string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(support.Read(t, file), "\n"), "\n")
}

func TestReviewRunClaude(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	fake := fakeClaude(t)
	env := withPath(nativeEnv(t, claudeProfile), fake)
	start := startReview(t, root, env)
	subject := start["subject"].(string)
	piInput := claudeAnswers(t, fake, subject)

	r := reviewRun(t, root, env, "", "run")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, r.Stderr, "", "nothing on stderr")
	lddtest.Match(t, r.Stdout, `^Prism native review \(claude -p\): verdict pass · facets safety, behavior · record openspec/changes/c1/review-prism\.md\n`)
	lddtest.Match(t, r.Stdout, `(?m)^correction set 0 · for verify 0 · follow-ups 0 · information 1 · refuted 0 · unavailable 0$`)

	// Exact flags, the profile's Claude Code model and effort per routing
	// key (no --effort when the profile names none), and each prompt on
	// stdin as start gives it.
	prompts := map[string]string{}
	for _, l := range start["facets"].([]any) {
		m := l.(map[string]any)
		prompts[m["routing_key"].(string)] = m["prompt"].(string)
	}
	effort := map[string]string{"m-risk": "", "m-rel": "high", "m-ref": "low", "m-val": ""}
	for model, key := range map[string]string{"m-risk": "prism-safety", "m-rel": "prism-behavior"} {
		lddtest.Equal(t, lines(t, filepath.Join(fake, model+".args")), claudeArgs(model, effort[model]), key+"'s argv")
		lddtest.Equal(t, support.Read(t, filepath.Join(fake, model+".stdin")), prompts[key], key+"'s prompt on stdin")
	}
	for _, model := range []string{"m-ref", "m-val"} {
		lddtest.Equal(t, lines(t, filepath.Join(fake, model+".args")), claudeArgs(model, effort[model]), model+"'s argv")
	}
	lddtest.Match(t, support.Read(t, filepath.Join(fake, "m-ref.stdin")), `"role": "challenger"`, "the challenger's prompt")
	lddtest.Match(t, support.Read(t, filepath.Join(fake, "m-ref.stdin")), `"id": "behavior-1"`)
	lddtest.Match(t, support.Read(t, filepath.Join(fake, "m-val.stdin")), `"role": "arbiter"`, "the arbiter's prompt")

	// The facets met at the fake's barrier (in parallel), then the challenger,
	// then the arbiter.
	order := lines(t, filepath.Join(fake, "order"))
	lddtest.Equal(t, len(order), 4, order)
	lddtest.Equal(t, lddtest.SortedCopy(order[:2]), []string{"m-rel", "m-risk"}, "the facets first")
	lddtest.Equal(t, order[2:], []string{"m-ref", "m-val"}, "then the challenger, then the arbiter")

	// The record is the one the pi path writes for the same answers.
	file := filepath.Join(root, "openspec/changes/c1/review-prism.md")
	got := support.Read(t, file)
	lddtest.Match(t, got, "(?m)^subject: "+subject+"$")
	lddtest.Match(t, got, "(?m)^facets: safety, behavior$")
	pi := reviewRun(t, root, env, piInput, "record", "--subject", subject)
	lddtest.Equal(t, pi.Code, 0, pi.Stderr)
	lddtest.Equal(t, got, support.Read(t, file), "the same record as the pi path's")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the record holds the Prism review")
}

// Without a finding there is nothing to refute or validate: only the facet
// calls run.
func TestReviewRunClaudeNoFindings(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	fake := fakeClaude(t)
	env := withPath(nativeEnv(t, claudeProfile), fake)
	subject := startReview(t, root, env)["subject"].(string)
	support.Write(t, fake, map[string]string{
		"answer.m-risk": envelope(t, mustJSON(t, facetJSON(subject, "safety"))),
		"answer.m-rel":  envelope(t, mustJSON(t, facetJSON(subject, "behavior"))),
	})
	r := reviewRun(t, root, env, "", "run")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.SortedCopy(lines(t, filepath.Join(fake, "order"))), []string{"m-rel", "m-risk"}, "no challenger or arbiter call")
	lddtest.Match(t, support.Read(t, filepath.Join(root, "openspec/changes/c1/review-prism.md")), "(?m)^verdict: pass$")
}

// Any failed call gives one line that says why and names the facet agents,
// exits 1 and records nothing (K2).
func TestReviewRunClaudeFailures(t *testing.T) {
	t.Parallel()
	const fallback = `; nothing recorded\. Fallback: launch the prism-safety and prism-behavior agents, then the prism-challenger and prism-arbiter agents, as the Prism contract's fallback says` + steps
	type tc struct {
		name, why string
		args      []string
		set       func(t *testing.T, fake, subject string)
		path      func(t *testing.T, fake string) string
	}
	cases := []tc{
		{name: "no claude on PATH", why: `claude is not on PATH`, path: func(t *testing.T, fake string) string {
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bare := lddtest.Temp(t)
			if err := os.Symlink(git, filepath.Join(bare, "git")); err != nil {
				t.Fatal(err)
			}
			return "PATH=" + bare
		}},
		{name: "a non-zero exit", why: `the behavior facet call failed: claude exited 7: API Error: overloaded`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"exit.m-rel": "7"})
		}},
		{name: "unparsable JSON", why: `the safety facet call failed: claude's output is not its JSON result`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"answer.m-risk": "not json\n"})
		}},
		{name: "an error result", why: `the safety facet call failed: claude reported an error \(error_max_turns\)`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"answer.m-risk": `{"type":"result","subtype":"error_max_turns","is_error":true,"num_turns":1}`})
		}},
		{name: "an answer for another subject", why: `the safety facet call failed: its answer is not one line of JSON for the safety facet and this subject`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"answer.m-risk": envelope(t, mustJSON(t, facetJSON(strings.Repeat("1", 64), "safety")))})
		}},
		{name: "a timeout", why: `the safety facet call failed: claude did not answer within 1s`, args: []string{"--timeout", "1"}, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"sleep.m-risk": ""})
		}},
		{name: "an answer over 256 KiB", why: `the safety facet call failed: claude's output passed 256 KiB`, set: func(t *testing.T, fake, subject string) {
			big := envelope(t, strings.Repeat("x", 300<<10)+"\n"+mustJSON(t, facetJSON(subject, "safety")))
			support.Write(t, fake, map[string]string{"answer.m-risk": big})
		}},
		{name: "the challenger fails", why: `the challenger call failed: claude exited 1: API Error: overloaded`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"exit.m-ref": "1"})
		}},
		{name: "the arbiter's answer is no JSON", why: `the arbiter call failed: its answer is not one line of JSON with results`, set: func(t *testing.T, fake, _ string) {
			support.Write(t, fake, map[string]string{"answer.m-val": envelope(t, "I agree.")})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := nativeRepo(t)
			fake := fakeClaude(t)
			env := withPath(nativeEnv(t, claudeProfile), fake)
			subject := startReview(t, root, env)["subject"].(string)
			claudeAnswers(t, fake, subject)
			if c.set != nil {
				c.set(t, fake, subject)
			}
			if c.path != nil {
				env = append(env, c.path(t, fake))
			}
			r := reviewRun(t, root, env, "", append([]string{"run"}, c.args...)...)
			lddtest.Equal(t, r.Code, 1, c.name+": "+r.Stderr)
			lddtest.Equal(t, r.Stdout, "", c.name+": nothing on stdout")
			lddtest.Match(t, r.Stderr, `^jhon review run: `+c.why+fallback, c.name)
			lddtest.Equal(t, strings.Count(r.Stderr, "\n"), 1, c.name+": one line")
			if lddtest.Exists(filepath.Join(root, "openspec/changes/c1/review-prism.md")) {
				t.Errorf("%s: a failed run records nothing", c.name)
			}
		})
	}
}

// JHON_REVIEW_NATIVE=off runs no claude and names the facet agents, as the
// shell's switch does.
func TestReviewRunClaudeOff(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	fake := fakeClaude(t)
	env := append(withPath(nativeEnv(t, claudeProfile), fake), "JHON_REVIEW_NATIVE=off")
	r := reviewRun(t, root, env, "", "run")
	lddtest.Equal(t, r.Code, 1)
	lddtest.Match(t, r.Stderr, `^jhon review run: the native review is off \(JHON_REVIEW_NATIVE=off\); nothing recorded\. Fallback: launch the prism-safety and prism-behavior agents`)
	if lddtest.Exists(filepath.Join(fake, "order")) {
		t.Error("no claude call when the native review is off")
	}
}

// A usage error exits 2.
func TestReviewRunUsage(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	for _, args := range [][]string{{"run", "--bogus"}, {"run", "--timeout", "0"}, {"run", "--timeout", "x"}, {"run", "--subject", "a"}} {
		r := reviewRun(t, root, nativeEnv(t, ""), "", args...)
		lddtest.Equal(t, r.Code, 2, args)
		lddtest.Match(t, r.Stderr, `jhon review run \[--base <ref>\] \[--change <name>\] \[--timeout <seconds>\]`, args)
	}
}

// hungGone fails unless the hung fake for model and its child have been
// killed: neither pid answers a signal within 3 s of the run's end.
func hungGone(t *testing.T, fake, model string) {
	t.Helper()
	for _, f := range []string{model + ".pid", model + ".child"} {
		pid, err := strconv.Atoi(strings.TrimSpace(support.Read(t, filepath.Join(fake, f))))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Errorf("%s (pid %d) still runs after the run ended", f, pid)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// noScratch fails when a call's scratch directory is left in tmp.
func noScratch(t *testing.T, tmp string) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(tmp, "jhon-review-*"))
	if len(left) > 0 {
		t.Errorf("scratch directories left behind: %v", left)
	}
}

// F1 (L1159): the first failed facet call cancels its siblings at once: the
// reliability facet fails while the safety facet hangs (a `sleep 60` under it);
// the run returns in seconds, the hung call and its child are killed (its
// process group), its scratch directory is gone, and the one line names the
// failure.
func TestReviewRunClaudeSiblingCancel(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	fake := fakeClaude(t)
	tmp := lddtest.Temp(t)
	env := append(withPath(nativeEnv(t, claudeProfile), fake), "TMPDIR="+tmp)
	subject := startReview(t, root, env)["subject"].(string)
	claudeAnswers(t, fake, subject)
	// reliability fails once risk hangs, its child started.
	support.Write(t, fake, map[string]string{"sleep.m-risk": "", "exit.m-rel": "7", "after.m-rel": "m-risk.pid"})

	began := time.Now()
	r := reviewRun(t, root, env, "", "run")
	took := time.Since(began)
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	lddtest.Match(t, r.Stderr, `^jhon review run: the behavior facet call failed: claude exited 7: API Error: overloaded; nothing recorded\. Fallback: launch the prism-safety and prism-behavior agents`)
	lddtest.Equal(t, strings.Count(r.Stderr, "\n"), 1, "one line")
	if took > 15*time.Second {
		t.Errorf("the run took %s: the hung sibling was not cancelled", took)
	}
	hungGone(t, fake, "m-risk")
	noScratch(t, tmp)
	if lddtest.Exists(filepath.Join(root, "openspec/changes/c1/review-prism.md")) {
		t.Error("a failed run records nothing")
	}
}

// F2 (L1159): SIGTERM to `jhon review run` kills every call (its process
// group), removes their scratch directories, prints K2's one line naming the
// fallback and exits non-zero.
func TestReviewRunClaudeSignal(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	fake := fakeClaude(t)
	tmp := lddtest.Temp(t)
	env := append(withPath(nativeEnv(t, claudeProfile), fake), "TMPDIR="+tmp)
	subject := startReview(t, root, env)["subject"].(string)
	claudeAnswers(t, fake, subject)
	support.Write(t, fake, map[string]string{"sleep.m-risk": "", "sleep.m-rel": ""})

	var stdout, stderr strings.Builder
	cmd := exec.Command(support.Bin(t), "review", "run")
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = root, env, &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	for !lddtest.Exists(filepath.Join(fake, "m-risk.pid")) || !lddtest.Exists(filepath.Join(fake, "m-rel.pid")) {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("the facet calls never started:\n%s", stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the run did not end within 15 s of SIGTERM")
	}
	code := cmd.ProcessState.ExitCode()
	if code == 0 || code == -1 {
		t.Errorf("exit %d (%s), want a non-zero exit of its own", code, cmd.ProcessState)
	}
	lddtest.Equal(t, stdout.String(), "", "nothing on stdout")
	lddtest.Match(t, stderr.String(), `^jhon review run: stopped by SIGTERM; nothing recorded\. Fallback: launch the prism-safety and prism-behavior agents, then the prism-challenger and prism-arbiter agents, as the Prism contract's fallback says`+steps)
	hungGone(t, fake, "m-risk")
	hungGone(t, fake, "m-rel")
	noScratch(t, tmp)
	if lddtest.Exists(filepath.Join(root, "openspec/changes/c1/review-prism.md")) {
		t.Error("an interrupted run records nothing")
	}
}

// F6 (L1159): the arbiter is skipped only when every finding is refuted,
// counted by distinct known finding ids: a refuted id given twice, or one
// that names no finding, leaves a finding standing, so the validate step
// runs (and refuses the answer) instead of record.
func TestReviewRunClaudeRefutedDistinct(t *testing.T) {
	t.Parallel()
	f := func(at string) map[string]any {
		return map[string]any{"location": at, "severity": "WARNING", "claim": "sum of nothing is 0", "proof_refs": []string{at}}
	}
	for _, c := range []struct {
		name    string
		results []map[string]any
		want    string
	}{
		{"a refuted id given twice", []map[string]any{
			{"finding_id": "behavior-1", "outcome": "refuted", "reason": "src/app.py:2"},
			{"finding_id": "behavior-1", "outcome": "refuted", "reason": "src/app.py:2"},
		}, `^jhon review validate: the challenger answers behavior-1 twice\n$`},
		{"a refuted id that names no finding", []map[string]any{
			{"finding_id": "behavior-1", "outcome": "refuted", "reason": "src/app.py:2"},
			{"finding_id": "safety-9", "outcome": "refuted", "reason": "src/app.py:2"},
		}, `^jhon review validate: the challenger answers "safety-9", a finding it was not given\n$`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := nativeRepo(t)
			fake := fakeClaude(t)
			env := withPath(nativeEnv(t, claudeProfile), fake)
			subject := startReview(t, root, env)["subject"].(string)
			support.Write(t, fake, map[string]string{
				"answer.m-risk": envelope(t, mustJSON(t, facetJSON(subject, "safety"))),
				"answer.m-rel":  envelope(t, mustJSON(t, facetJSON(subject, "behavior", f("src/app.py:2"), f("src/app.py:1")))),
				"answer.m-ref":  envelope(t, mustJSON(t, role(subject, "challenger", c.results...))),
			})
			r := reviewRun(t, root, env, "", "run")
			lddtest.Equal(t, r.Code, 1, r.Stderr)
			lddtest.Match(t, r.Stderr, c.want, c.name)
			if lddtest.Exists(filepath.Join(root, "openspec/changes/c1/review-prism.md")) {
				t.Error("nothing is recorded")
			}
		})
	}
	t.Run("every finding refuted skips the arbiter", func(t *testing.T) {
		t.Parallel()
		root := nativeRepo(t)
		fake := fakeClaude(t)
		env := withPath(nativeEnv(t, claudeProfile), fake)
		subject := startReview(t, root, env)["subject"].(string)
		support.Write(t, fake, map[string]string{
			"answer.m-risk": envelope(t, mustJSON(t, facetJSON(subject, "safety"))),
			"answer.m-rel":  envelope(t, mustJSON(t, facetJSON(subject, "behavior", f("src/app.py:2"), f("src/app.py:1")))),
			"answer.m-ref": envelope(t, mustJSON(t, role(subject, "challenger",
				map[string]any{"finding_id": "behavior-1", "outcome": "refuted", "reason": "src/app.py:2"},
				map[string]any{"finding_id": "behavior-2", "outcome": "refuted", "reason": "src/app.py:1"}))),
		})
		r := reviewRun(t, root, env, "", "run")
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		lddtest.Match(t, r.Stdout, `(?m)^correction set 0 · for verify 0 · follow-ups 0 · information 0 · refuted 2 · unavailable 0$`)
		if slices.Contains(lines(t, filepath.Join(fake, "order")), "m-val") {
			t.Error("no arbiter call when every finding is refuted")
		}
	})
}
