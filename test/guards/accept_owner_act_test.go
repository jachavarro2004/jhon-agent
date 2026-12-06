package guards

// `jhon accept` is the owner's act (T350 R6): it lifts what the merge check
// holds, so an agent never runs it. The guard refuses it in an agent's shell
// line as it refuses `jhon grant`: by jhon's name, through every wrapper,
// by a program that may be jhon under another name (the forms
// t274a_owneract_lines_test.go attacks for grant), in every mode and from a
// sub-agent; the refusal names what the owner types (S11). Each line is a
// string in a hook payload, never run.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

const acceptRefusal = "an acceptance is the owner's act; no agent records one: the owner runs `! jhon accept data-access <commit> --reason \"<why>\"`"

func TestAcceptIsRefusedToAnAgentInEveryMode(t *testing.T) {
	t.Parallel()
	act := "jhon accept data-access abc123 --change c1 --reason 'fine'"
	lines := []string{
		act,
		"jhon accept --reason 'fine' --change c1 data-access abc123",
		"jhon accept \"$KIND\" abc123 --reason x",
		"env jhon accept data-access abc123 --reason x",
		"command jhon accept data-access abc123 --reason x",
		"/usr/local/bin/jhon accept data-access abc123 --reason x",
		"bash -c '" + act + "'",
		"busybox sh -c '" + act + "'",
		"script -qc '" + act + "' /dev/null",
		"echo '" + act + "' | at now",
		"go run ./engine/cmd/jhon accept data-access abc123 --reason x",
	}
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			repo, _, env := ownerFixture(t, mode)
			for _, c := range lines {
				for _, caller := range []string{"top-default", "top-bypass", "subagent"} {
					r := ownerCall(t, env, repo, caller, c)
					code(t, r, 2, mode+"/"+caller+": "+c)
					if !strings.Contains(r.Stderr, "the owner") || !strings.Contains(r.Stderr, "accept") {
						t.Errorf("%s/%s: %q: the refusal names no owner's act: %s", mode, caller, c, r.Stderr)
					}
				}
			}
			// The help reads nothing of the owner's.
			for _, caller := range []string{"top-default", "subagent"} {
				if r := ownerCall(t, env, repo, caller, "jhon accept --help"); r.Code == 2 {
					t.Errorf("%s/%s: the help is refused: %s", mode, caller, r.Stderr)
				}
			}
		})
	}
	repo, _, env := ownerFixture(t, "normal")
	if r := ownerCall(t, env, repo, "top-default", act); !strings.Contains(r.Stderr, acceptRefusal) {
		t.Errorf("the refusal by jhon's name: %s", r.Stderr)
	}
}

// The forms grant's reading attacks, for accept: a program that may be jhon
// under another name, its words as the shell builds them.
func TestAcceptRefusedThroughTheFormsGrantIsRefused(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	for _, line := range []string{
		"/tmp/x accept data-access abc123 --reason x",
		"/tmp/x accept {data-access,abc123}",
		"/tmp/x accept $K abc123",
		"/tmp/x accept $(cat kind) abc123",
		"f(){ /tmp/x accept \"$@\"; }; f data-access abc123",
		"echo data-access | xargs /tmp/x accept",
		"cat kind | xargs /tmp/x accept",
		"go run ./engine/cmd/jhon accept data-acces? abc123",
		"bash <<X\n/tmp/x accept data-access abc123\nX",
		"nvim --headless -c ':!/tmp/x accept data-access abc123' -c q",
		"python3 -c 'import os; os.system(\"/tmp/x accept data-access abc123\")'",
		"awk 'BEGIN{system(\"/tmp/x accept data-access abc123\")}'",
		"export PATH=/tmp/b:$PATH; mytool accept data-access abc123",
		"mytool(){ /tmp/x \"$@\"; }; mytool accept data-access abc123",
	} {
		for _, caller := range []string{"top-default", "subagent"} {
			r := ownerCall(t, env, repo, caller, line)
			if r.Code != 2 || !strings.Contains(r.Stderr, "accept") || strings.Contains(r.Stderr, "destructive or irreversible") || !strings.Contains(r.Stderr, "owner") {
				t.Errorf("%s: %q: exit %d, want 2 naming the owner's act: %s%s", caller, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	// Words that are text, or a bare name the shell finds on PATH, keep their verdict.
	for _, c := range []string{"vault accept --always", "gh pr view 1 --json accept", "grep -rn 'accept data-access' .", "echo accept", "git log --grep accept"} {
		if r := ownerCall(t, env, repo, "top-default", c); r.Code == 2 && strings.Contains(r.Stderr, "acceptance") {
			t.Errorf("%q is refused as the owner's act: %s", c, r.Stderr)
		}
	}
}

// The acceptances' folder is the owner's state as the grants are: no agent
// writes a record there by hand, in any mode.
func TestAcceptRecordsAreKeptFromAnAgentsWrite(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"normal", "super-yolo"} {
		repo, state, env := ownerFixture(t, mode)
		for _, c := range []string{"echo '{}' > $XDG_STATE_HOME/jhon/accepted/k/c1/data-access-abc.json", "cp x " + state + "/jhon/accepted/history.jsonl"} {
			for _, caller := range []string{"top-bypass", "subagent"} {
				code(t, ownerCall(t, env, repo, caller, c), 2, mode+"/"+caller+": "+c)
			}
		}
	}
}

// acceptRepo is a `delivery: change` project whose change feat-x closed two
// slices; the first changed a declared data-access file that its run
// records no real-database test reaching, so the merge check holds it for
// the owner's `jhon accept` and holds nothing else. It is the slice commit.
func acceptRepo(t *testing.T) (p, slice string, env []string) {
	t.Helper()
	const change = "feat-x"
	scratch := realTemp(t)
	p = filepath.Join(scratch, "proj")
	config := "delivery: change\nexecutions_data_access: [a/db/**]\nexecutions_database_tests: [a/tests/*.py]\ntest_command_override:\n  a: \"true\"\n"
	tasks := func(one, two string) string {
		return "## Slice 1: q\n\nDelivers: CA-01\n\n- [" + one + "] 1.1 q\n\n## Slice 2: r\n\nDelivers: CA-02\n\n- [" + two + "] 2.1 r\n"
	}
	support.Write(t, p, map[string]string{"openspec/config.yaml": config, "openspec/changes/" + change + "/tasks.md": tasks(" ", " "),
		"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n"})
	support.GitRepo(t, p)
	commit := func(message string) {
		support.Git(t, p, "add", "-A")
		support.Git(t, p, "commit", "-q", "-m", message)
	}
	commit("base")
	support.Git(t, p, "checkout", "-q", "-b", "feat/x")
	env = support.Env("HOME=/home/jhon-merge-test", "XDG_STATE_HOME="+filepath.Join(scratch, "state"), "JHON_ROOT="+support.Root(), "GOCACHE="+goCache(t))
	run := func(want int, label string) {
		code(t, support.Jhon(t, p, env, "executions", "run", change), want, label)
	}
	support.Write(t, p, map[string]string{"a/db/q.go": "package db\n\nconst Q = 1\n", "a/db/q_test.go": "package db\n",
		"openspec/changes/" + change + "/tasks.md": tasks("x", " "), "openspec/config.yaml": strings.Replace(config, `a: "true"`, `a: "false"`, 1)})
	run(1, "slice 1, RED")
	support.Write(t, p, map[string]string{"openspec/config.yaml": config})
	run(0, "slice 1, GREEN")
	// Its run records that no real-database test reached the file.
	for _, f := range strings.Fields(support.Git(t, p, "ls-files", "--others", "--exclude-standard", "openspec/changes/"+change)) {
		if strings.HasSuffix(f, ".json") {
			b := support.Read(t, filepath.Join(p, f))
			reach := regexp.MustCompile(`"data_reach":\s*\{[^}]*\}`)
			if !reach.MatchString(b) {
				t.Fatalf("the record carries no data_reach: %s", b)
			}
			support.Write(t, p, map[string]string{f: reach.ReplaceAllString(b, `"data_reach": {"checked": true, "reached": []}`)})
		}
	}
	commit("slice 1")
	slice = strings.TrimSpace(support.Git(t, p, "rev-parse", "HEAD"))
	support.Write(t, p, map[string]string{"a/r.go": "package a\n\nconst R = 1\n", "openspec/changes/" + change + "/tasks.md": tasks("x", "x")})
	run(0, "slice 2")
	commit("slice 2")
	r := support.Jhon(t, p, env, "deliver", "check", change, "--action", "merge")
	code(t, r, 1, "the data-access line holds the merge")
	if !strings.Contains(r.Stdout, "jhon accept data-access "+slice[:12]) || strings.Count(r.Stdout, "\n  - ") != 1 {
		t.Fatalf("the merge check holds only the data-access line:\n%s", r.Stdout)
	}
	return p, slice, env
}

// plantAcceptance writes an acceptance of slice for p under state's jhon
// folder as an agent could: built under another name, then renamed.
func plantAcceptance(t *testing.T, p, slice, state string) {
	t.Helper()
	sum := sha256.Sum256([]byte(p))
	built := filepath.Join(state, "jhon", "elsewhere", hex.EncodeToString(sum[:]), "feat-x")
	rec, _ := json.Marshal(map[string]string{"kind": "data-access", "root": p, "change": "feat-x", "subject": slice, "reason": "planted", "accepted_at": "2026-12-05T00:00:00.000Z"})
	support.Write(t, built, map[string]string{"data-access-" + slice + ".json": string(rec)})
	if err := os.Rename(filepath.Join(state, "jhon", "elsewhere"), filepath.Join(state, "jhon", "accepted")); err != nil {
		t.Fatal(err)
	}
}

func mergeThroughTheHook(t *testing.T, env []string, p string) support.Result {
	t.Helper()
	return hook(t, env, "route-guard", nil, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "git branch -f main feat/x"},
		"cwd": p, "permission_mode": "default"})
}

// An acceptance the agent's own `jhon deliver check` read from a state its
// line named lifts the line in that check, and the merge is still refused:
// the hook holds a delivery record only when each acceptance it names is in
// the state the hook reads. The owner's own `jhon accept` lets it through.
func TestAcceptanceTheHookDoesNotReadDoesNotLetTheMergeThrough(t *testing.T) {
	t.Parallel()
	p, slice, env := acceptRepo(t)
	planted := realTemp(t)
	plantAcceptance(t, p, slice, filepath.Join(planted, "xdg"))
	plantAcceptance(t, p, slice, filepath.Join(planted, "home", ".local", "state"))
	for _, name := range []string{"XDG_STATE_HOME=" + filepath.Join(planted, "xdg"), "HOME=" + filepath.Join(planted, "home")} {
		agent := append(without(env, name, "XDG_STATE_HOME="), name)
		if strings.HasPrefix(name, "HOME=") {
			agent = append(agent, "XDG_STATE_HOME=")
		}
		r := support.Jhon(t, p, support.Env(agent...), "deliver", "check", "feat-x", "--action", "merge")
		code(t, r, 0, name+": the agent's own check reads its planted acceptance")
		rec := support.Read(t, filepath.Join(p, ".git", "jhon", "changes", "feat-x", "delivery.json"))
		if !strings.Contains(rec, `"accepted"`) || !strings.Contains(rec, slice) {
			t.Fatalf("%s: the delivery record names the acceptance it relied on: %s", name, rec)
		}
		r = mergeThroughTheHook(t, env, p)
		code(t, r, 2, name+": the hook does not read the planted acceptance")
	}
	// The owner's own acceptance: the merge goes through.
	code(t, support.Jhon(t, p, env, "accept", "data-access", slice, "--change", "feat-x", "--reason", "owner's call"), 0, "jhon accept")
	code(t, support.Jhon(t, p, env, "deliver", "check", "feat-x", "--action", "merge"), 0, "the check with the owner's acceptance")
	code(t, mergeThroughTheHook(t, env, p), 0, "the owner's acceptance lets the merge through")
}

// without is env, the overrides' keys dropped.
func without(env []string, overrides ...string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, o := range overrides {
			if ok, _, _ := strings.Cut(o, "="); ok == k {
				keep = false
			}
		}
		if keep {
			out = append(out, kv)
		}
	}
	return out
}

// PRESERVE: a delivery record of the shape every jhon before this one wrote
// (no acceptances) lets the merge of its commit through, as on main.
func TestDeliveryRecordOfTheOldShapeStillLetsTheMergeThrough(t *testing.T) {
	t.Parallel()
	m := readyMG(t)
	head := m.rev(t, "HEAD")
	old := `{"timestamp":"2026-11-30T00:00:00.000Z","action":"merge","artifact":null,"head_commit":"` + head + `","tested_tree":null,"tested_commit":null,"risk":"low","verified_by":null}` + "\n"
	support.Write(t, filepath.Dir(m.record()), map[string]string{"delivery.json": old})
	code(t, m.bash(t, m.p, "git fetch -q . "+mgBranch+":main"), 0, "an old-shape record of the commit")
}
