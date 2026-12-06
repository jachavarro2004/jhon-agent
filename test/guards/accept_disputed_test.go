package guards

// The owner's two moves on what a failed Prism confirmation leaves
// disputed (T350 R5, G4): `jhon accept finding <name>` and `jhon accept
// round`. Both are the owner's act as every `jhon accept` is: refused to an
// agent in every mode and from a sub-agent, the refusal naming the kind
// typed (S11). An acceptance an agent plants in a state folder its line
// names lifts the disputed review in its own check only: the merge hook
// reads its own state, and refuses the merge.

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

func TestAcceptFindingAndRoundAreRefusedToAnAgentInEveryMode(t *testing.T) {
	t.Parallel()
	for _, kind := range []struct{ act, words string }{{"finding 0123456789ab", "finding <name>"}, {"round", "round"}} {
		act := "jhon accept " + kind.act + " --change c1 --reason 'fine'"
		lines := []string{
			act,
			"env " + act,
			"command " + act,
			"/usr/local/bin/" + act,
			"bash -c \"" + act + "\"",
			"busybox sh -c \"" + act + "\"",
			"go run ./engine/cmd/" + act,
		}
		for _, mode := range []string{"normal", "yolo", "super-yolo"} {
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
			want := "an acceptance is the owner's act; no agent records one: the owner runs `! jhon accept " + kind.words + " --reason \"<why>\"`"
			if r := ownerCall(t, env, repo, "subagent", act); !strings.Contains(r.Stderr, want) {
				t.Errorf("%s: the refusal does not name the kind typed: %s", mode, r.Stderr)
			}
		}
	}
	// A common word is no acceptance without accept's own --reason.
	repo, _, env := ownerFixture(t, "normal")
	for _, c := range []string{"./build.sh \"$T\" round", "/tmp/x $(cat f) finding", "echo accept finding", "echo accept round", "printf '%s\\n' accept finding x"} {
		if r := ownerCall(t, env, repo, "top-default", c); r.Code == 2 && strings.Contains(r.Stderr, "acceptance") {
			t.Errorf("%q is refused as the owner's act: %s", c, r.Stderr)
		}
	}
}

// disputedMG is mgEnv whose change requires a Prism review, reviewed at
// its commit with a confirmed CRITICAL, fixed, and confirmed with that
// finding unresolved: the merge check holds only the disputed finding. It
// gives the finding's key and the reviewed commit.
func disputedMG(t *testing.T) (m mgEnv, key, head string) {
	t.Helper()
	m = newMG(t)
	cfg := filepath.Join(m.p, "openspec", "config.yaml")
	support.Write(t, m.p, map[string]string{"openspec/config.yaml": support.Read(t, cfg) + "review_required:\n  - change: " + mgChange + "\n    review: prism\n"})
	m.commit(t, "review required")
	head = m.rev(t, "HEAD")
	full := m.review(t, "start", "--json")
	critical := map[string]any{"location": "a/a.go:3", "severity": "CRITICAL", "claim": "X is wrong", "evidence_class": "deterministic", "causal_disposition": "introduced", "proof_refs": []string{"a/a.go:3"}}
	m.recordReview(t, full, "", map[string]any{"finding_id": "", "outcome": "confirmed", "reason": "it is", "proof_refs": []string{"a/a.go:3"}}, nil, critical)
	m.commit(t, "full review")
	support.Write(t, m.p, map[string]string{"a/a.go": "package a\n\nconst X = 2\n"})
	m.commit(t, "fix")
	m.confirm(t, head, "unresolved")
	m = m.tested(t)
	r := support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge")
	code(t, r, 1, "the disputed finding holds the merge")
	k := regexp.MustCompile(`\n    - ([0-9a-f]{12}) CRITICAL a/a\.go:3: X is wrong\n`).FindStringSubmatch(r.Stdout)
	if k == nil || strings.Count(r.Stdout, "\n  - ") != 1 {
		t.Fatalf("the merge check holds only the disputed finding:\n%s", r.Stdout)
	}
	return m, k[1], head
}

// review runs `jhon review <args>` in m and wants exit 0, its JSON.
func (m mgEnv) review(t *testing.T, args ...string) map[string]any {
	t.Helper()
	r := support.Jhon(t, m.p, m.env, append([]string{"review"}, args...)...)
	code(t, r, 0, "jhon review "+strings.Join(args, " ")+": "+r.Stderr)
	var o map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &o); err != nil {
		t.Fatal(err, r.Stdout)
	}
	return o
}

// recordReview records s's review: finding (if any) under its first facet, the
// arbiter's verdict on it, and resolutions.
func (m mgEnv) recordReview(t *testing.T, s map[string]any, base string, verdict map[string]any, resolutions []any, finding map[string]any) {
	t.Helper()
	subject := s["subject"].(string)
	var facets []any
	ch, ar := []any{}, []any{}
	for i, f := range s["facets"].([]any) {
		name := f.(map[string]any)["facet"].(string)
		found := []any{}
		if i == 0 && finding != nil {
			found = append(found, finding)
			ch = append(ch, map[string]any{"finding_id": name + "-1", "outcome": "stands", "reason": "it does"})
			verdict["finding_id"] = name + "-1"
			ar = append(ar, verdict)
		}
		facets = append(facets, map[string]any{"subject_hash": subject, "facet": name, "inspection": map[string]any{"status": "completed", "paths": []string{"a/a.go"}}, "findings": found, "evidence": []string{"read"}})
	}
	arbiter := map[string]any{"subject_hash": subject, "role": "arbiter", "results": ar}
	if resolutions != nil {
		arbiter["resolutions"] = resolutions
	}
	in, _ := json.Marshal(map[string]any{"facets": facets, "challenger": map[string]any{"subject_hash": subject, "role": "challenger", "results": ch}, "arbiter": arbiter})
	args := []string{"review", "record", "--subject", subject}
	if base != "" {
		args = append(args, "--base", base)
	}
	r := support.Run(t, support.Cmd{Args: append([]string{support.Bin(t)}, args...), Dir: m.p, Env: m.env, Stdin: string(in)})
	code(t, r, 0, "jhon review record: "+r.Stderr)
}

// confirm records a confirmation of the fix since head whose arbiter
// answers the correction set's finding as outcome.
func (m mgEnv) confirm(t *testing.T, head, outcome string) {
	t.Helper()
	c := m.review(t, "start", "--json", "--base", head)
	ids := c["corrections"].([]any)
	m.recordReview(t, c, head, nil, []any{map[string]any{"finding_id": ids[0], "outcome": outcome, "reason": "a/a.go:3"}}, nil)
	m.commit(t, "confirmation")
}

// plant writes an acceptance of kind for subject under state's jhon folder
// as an agent could: built under another name, then renamed.
func (m mgEnv) plant(t *testing.T, kind, subject, state string) {
	t.Helper()
	sum := sha256.Sum256([]byte(m.p))
	built := filepath.Join(state, "jhon", "elsewhere", hex.EncodeToString(sum[:]), mgChange)
	rec, _ := json.Marshal(map[string]string{"kind": kind, "root": m.p, "change": mgChange, "subject": subject, "reason": "planted", "accepted_at": "2026-12-05T00:00:00.000Z"})
	support.Write(t, built, map[string]string{kind + "-" + subject + ".json": string(rec)})
	if err := os.Rename(filepath.Join(state, "jhon", "elsewhere"), filepath.Join(state, "jhon", "accepted")); err != nil {
		t.Fatal(err)
	}
}

// roundOf is the key of the confirmation block of m's record.
func (m mgEnv) roundOf(t *testing.T) string {
	src := support.Read(t, filepath.Join(m.p, "openspec", "changes", mgChange, "review-prism.md"))
	h := sha256.Sum256([]byte(src[strings.Index(src, "\n## Confirmation\n")+1:]))
	return hex.EncodeToString(h[:])[:12]
}

// An acceptance an agent plants in a state folder its line names lifts the
// hold on its own screen, and the confirmation it then runs names it in the
// record (`allowed-by:`): the hook, which reads its own state, refuses the
// merge, also after one more ordinary confirmation. The owner's own
// acceptances let the merge through.
func TestAcceptancePlantedInTheAgentsStateDoesNotLiftTheHoldToTheMerge(t *testing.T) {
	t.Parallel()
	agentOf := func(t *testing.T, m mgEnv) mgEnv {
		planted := filepath.Join(realTemp(t), "xdg")
		return mgEnv{p: m.p, scratch: planted, env: support.Env(append(without(m.env, "XDG_STATE_HOME="), "XDG_STATE_HOME="+planted)...)}
	}
	merge := func(t *testing.T, m mgEnv) support.Result { return m.bash(t, m.p, "git branch -f main "+mgBranch) }
	t.Run("a planted finding", func(t *testing.T) {
		t.Parallel()
		m, name, head := disputedMG(t)
		agent := agentOf(t, m)
		m.plant(t, "finding", name, agent.scratch)
		agent.confirm(t, head, "resolved")
		match := regexp.MustCompile(`(?m)^allowed-by: finding ` + name + `$`)
		if !match.MatchString(support.Read(t, filepath.Join(m.p, "openspec", "changes", mgChange, "review-prism.md"))) {
			t.Fatal("the record does not name the acceptance that lifted the hold")
		}
		code(t, support.Jhon(t, m.p, agent.env, "deliver", "check", mgChange, "--action", "merge"), 0, "the agent's own check")
		code(t, support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge"), 1, "the owner's check")
		code(t, merge(t, m), 2, "the hook does not read the planted acceptance")
	})
	t.Run("a planted round, then an ordinary confirmation", func(t *testing.T) {
		t.Parallel()
		m, _, head := disputedMG(t)
		agent := agentOf(t, m)
		m.plant(t, "round", m.roundOf(t), agent.scratch)
		agent.confirm(t, head, "resolved")
		m.confirm(t, head, "resolved")
		code(t, support.Jhon(t, m.p, agent.env, "deliver", "check", mgChange, "--action", "merge"), 0, "the agent's own check")
		code(t, merge(t, m), 2, "the allowance it ran on stays named")
		code(t, support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge"), 1, "the owner's check")
	})
	t.Run("the owner's finding", func(t *testing.T) {
		t.Parallel()
		m, name, _ := disputedMG(t)
		code(t, support.Jhon(t, m.p, m.env, "accept", "finding", name, "--change", mgChange, "--reason", "owner's call"), 0, "jhon accept finding")
		code(t, support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge"), 0, "the check")
		code(t, merge(t, m), 0, "the owner's acceptance lets the merge through")
	})
	t.Run("the owner's round", func(t *testing.T) {
		t.Parallel()
		m, _, head := disputedMG(t)
		code(t, support.Jhon(t, m.p, m.env, "accept", "round", "--change", mgChange, "--reason", "one more"), 0, "jhon accept round")
		m.confirm(t, head, "resolved")
		code(t, support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge"), 0, "the check")
		code(t, merge(t, m), 0, "the owner's round lets the merge through")
	})
}
