package guards

// T307 (verifier): a gating hook's run gives the runtime either its whole
// answer with its exit code, or a refusal with exit 2 and nothing on
// stdout; never both, never a part of the answer. Spawned as the runtimes
// spawn it, against the built binary.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t307vGuards is the guard list the rendered agent's pre-tool carries.
func bufferedHookAnswerGuards(proj string) []string {
	return []string{"safety-guard", "vcs-guard", ".git", "framework-guard", filepath.Join(proj, "framework"), "secrets-guard", "route-guard"}
}

// t307vOneWinner fails unless r is the whole answer (exit 0, stdout one
// JSON value) or the refusal alone (exit 2, stdout empty).
func bufferedHookAnswerOneWinner(t *testing.T, what string, r support.Result, refusal string) (refused bool) {
	t.Helper()
	switch {
	case strings.Contains(r.Stderr, refusal):
		if r.Code != 2 || r.Stdout != "" {
			t.Errorf("%s: the refusal came with exit %d and %d bytes on stdout (%.120q); want 2 and nothing", what, r.Code, len(r.Stdout), r.Stdout)
		}
		return true
	case r.Code == 0:
		var v any
		if json.Unmarshal([]byte(r.Stdout), &v) != nil {
			t.Errorf("%s: exit 0 with %d bytes of stdout that are not one JSON answer (%.120q)", what, len(r.Stdout), r.Stdout)
		}
	default:
		t.Errorf("%s: exit %d, stderr %.200q; want the answer or the refusal", what, r.Code, r.Stderr)
	}
	return false
}

// A git read of the run that stalls (a FIFO at .git/HEAD, which a sandboxed
// command can plant) refuses the call; the allow the guards and the sandbox
// wrap wrote without the repository is not given with it.
func TestVAGitStallsRefusalComesWithNothingOnStdout(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = proj, support.Env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	head := filepath.Join(proj, ".git", "HEAD")
	if err := exec.Command("mv", head, head+".real").Run(); err != nil {
		t.Fatal(err)
	}
	fifo(t, head)
	env := gatingDeadlineEnv(t, home, "JHON_SANDBOX_PROJECT="+proj, "JHON_GIT_READ_MS=500", "JHON_HOOK_DEADLINE_MS=")
	r, _, hung := gatingDeadlineRun(t, env, bashPayload(t, proj, "ls", nil), append([]string{"pre-tool", "--agent", "jhon"}, bufferedHookAnswerGuards(proj)...)...)
	if hung {
		t.Fatal("pre-tool still running at the outer bound")
	}
	if !bufferedHookAnswerOneWinner(t, "pre-tool", r, "could not read the repository") {
		t.Errorf("no stall refusal: exit %d, stderr %.300q", r.Code, r.Stderr)
	}
}

// An answer larger than a pipe, read by a runtime that starts reading only
// after the deadline: the whole answer with exit 0, or the refusal alone;
// never 64 KiB of it next to the refusal.
func TestVALargeAnswerReadLateIsWholeOrNothing(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	env := gatingDeadlineEnv(t, home, "JHON_SANDBOX_PROJECT="+proj)
	payload := bashPayload(t, proj, "echo "+strings.Repeat("a", 300_000), nil)
	ctx, cancel := context.WithTimeout(context.Background(), gatingDeadlineOuter)
	defer cancel()
	cmd := exec.CommandContext(ctx, support.Bin(t), append([]string{"hook", "pre-tool", "--agent", "jhon"}, bufferedHookAnswerGuards(proj)...)...)
	cmd.Dir, cmd.Env, cmd.Stdin = proj, env, strings.NewReader(payload)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // past the 1.5 s deadline
	out, _ := io.ReadAll(stdout)
	werr := cmd.Wait()
	code := 0
	if x, ok := werr.(*exec.ExitError); ok {
		code = x.ExitCode()
	}
	bufferedHookAnswerOneWinner(t, "late reader", support.Result{Code: code, Stdout: string(out), Stderr: errb.String()}, "did not answer")
}

// The deadline's edge: stdin closed around the deadline, many times; each
// run has one winner.
func TestVAtTheDeadlinesEdgeOneWinner(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	env := gatingDeadlineEnv(t, home, "JHON_SANDBOX_PROJECT="+proj, "JHON_HOOK_DEADLINE_MS=200")
	payload := bashPayload(t, proj, "ls", nil)
	refused, answered := 0, 0
	for i := 0; i < 60; i++ {
		cmd := exec.Command(support.Bin(t), append([]string{"hook", "pre-tool", "--agent", "jhon"}, bufferedHookAnswerGuards(proj)...)...)
		cmd.Dir, cmd.Env = proj, env
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		in, _ := cmd.StdinPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		io.WriteString(in, payload)
		time.Sleep(time.Duration(170+(i*7)%80) * time.Millisecond)
		in.Close()
		werr := cmd.Wait()
		code := 0
		if x, ok := werr.(*exec.ExitError); ok {
			code = x.ExitCode()
		}
		if bufferedHookAnswerOneWinner(t, "edge run", support.Result{Code: code, Stdout: out.String(), Stderr: errb.String()}, "did not answer") {
			refused++
		} else {
			answered++
		}
		if t.Failed() {
			t.Fatalf("run %d", i)
		}
	}
	t.Logf("refused %d, answered %d", refused, answered)
}
