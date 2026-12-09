package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/manifest"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// The native Prism review (contracts/review-prism.md): one freeze, then tool-less
// prompts a runtime completes without tools or a checkout, and a record
// bound to the subject.
//
//   - `start` freezes once and prints, per pertinent facet (the route's
//     facets), its prompt (prose/review/facet.md with the facet's scope from
//     agents.yaml's review-<facet>, the risk reasons, the diff and every
//     changed file inline), its routing key, the active profile's pi model
//     and thinking for that agent, and its size. A prompt past
//     ldd.PromptTokenCap is not run natively (T340): start prints the
//     subject, the base and the facets due with why (`fallback`), exit 0,
//     and the facet agents review the frozen tree instead.
//   - `refute` reads the facet results and prints the challenger's prompt;
//     `validate` reads them with the challenger's answer and prints the
//     arbiter's prompt for the findings that stand; past the cap, the
//     challenger's or the arbiter's agent answers (`fallback`).
//   - `record` reads all three, from stdin as one object, or each agent's
//     answer by --facet, --challenger and --arbiter (the facet agents'
//     review), reduces them and writes the change's review-prism.md with its
//     `subject:` and `base:`.
//
// Each freezes again, as `jhon review freeze` does (reviewFreeze), and
// refuses (exit 1) a --subject that is not the fresh one: the bytes changed
// since `start`. The subject leaves out every active change's folder
// (ldd.ReviewExempt), so writing review-prism.md, the verifier's report or
// a ticked task does not change it. Usage errors and a state that cannot
// freeze (an empty diff among them) exit 2; a result it cannot read exits 1
// and writes nothing.

type reviewArgs struct {
	base, change, subject string
	baseSet               bool
	// The agents' answers `record` reads instead of stdin: a file holding
	// each, or its JSON.
	facets              []string
	challenger, arbiter string
}

// reviewChange names a's change, when none is named, as the branch's one
// active change.
func reviewChange(top string, a *reviewArgs) {
	if a.change == "" {
		if active, _ := ldd.BranchChanges(top); len(active) == 1 {
			a.change = active[0]
		}
	}
}

// reviewFreeze is the review's candidate, as `freeze`, `start`, `refute`,
// `validate` and `record` all compute it (T340): the change's risk against
// a's base (--base, else the change's base, which it sets in a), and the
// working tree frozen against it, every active change's folder left out
// (ldd.ReviewExempt), whichever change a names.
func reviewFreeze(top string, a *reviewArgs) (ldd.Risk, vcs.Frozen, error) {
	var asked *string
	if a.baseSet {
		asked = &a.base
	}
	risk, err := ldd.RiskOf(top, asked)
	if err != nil {
		return risk, vcs.Frozen{}, err
	}
	if !a.baseSet {
		// Risk can describe a tree; freezing a review requires a commit.
		if _, label, ok := ldd.ChangeBase(top); ok {
			a.base = label
		} else {
			return risk, vcs.Frozen{}, errors.New("the default base commit for this review could not be identified")
		}
	}
	exempt := ldd.ReviewExempt(top)
	if r := ldd.ConfirmBase(top, a.change, a.base); a.baseSet && r != "" {
		// A confirmation: the change's own edits since its full review (T350 D).
		exempt = ldd.ConfirmExempt(top, r)
		risk = ldd.ConfirmRisk(risk, exempt)
	}
	f, err := vcs.FreezeExempt(top, a.base, exempt)
	return risk, f, err
}

func runReviewNative(sub string, argv []string) (int, error) {
	// stdout is a JSON document; stderr Jhon's words (T317).
	return reviewNative(sub, argv, os.Stdin, os.Stdout, wordsErr), nil
}

// reviewNative is one native Prism review step over stdin, stdout and stderr, its
// exit code; `jhon review run` calls it in process.
func reviewNative(sub string, argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var a reviewArgs
	for i := 0; i < len(argv); i++ {
		switch {
		case argv[i] == "--json":
		case argv[i] == "--base" && i+1 < len(argv):
			i++
			a.base, a.baseSet = argv[i], true
		case argv[i] == "--change" && i+1 < len(argv):
			i++
			a.change = argv[i]
		case argv[i] == "--subject" && i+1 < len(argv) && sub != "start":
			i++
			a.subject = argv[i]
		case argv[i] == "--facet" && i+1 < len(argv) && sub == "record":
			i++
			a.facets = append(a.facets, argv[i])
		case argv[i] == "--challenger" && i+1 < len(argv) && sub == "record":
			i++
			a.challenger = argv[i]
		case argv[i] == "--arbiter" && i+1 < len(argv) && sub == "record":
			i++
			a.arbiter = argv[i]
		default:
			fmt.Fprintln(stderr, reviewUsage)
			return 2
		}
	}
	if sub != "start" && a.subject == "" {
		fmt.Fprintf(stderr, "jhon review %s: --subject <hash> is required (the subject `jhon review start` printed)\n", sub)
		return 2
	}
	fail := func(code int, format string, v ...any) int {
		// What it names (a subject, a folder, an error) in words (T317).
		fmt.Fprint(stderr, shownf("jhon review "+sub+": "+format+"\n", v...))
		return code
	}
	top := vcs.GitTopLevel(cwd())
	if top == "" {
		return fail(2, "%s is not inside a git work tree", cwd())
	}
	reviewChange(top, &a)
	if sub == "record" && a.change == "" {
		return fail(2, "no single active change on this branch: name it with --change <name>")
	}
	risk, f, err := reviewFreeze(top, &a)
	if err != nil {
		return fail(2, "%v", err)
	}
	if sub != "start" && f.Subject != a.subject {
		return fail(1, "subject mismatch: --subject %s, but the candidate freezes to %s now; the bytes changed since `jhon review start`: start the review again", a.subject, f.Subject)
	}
	// A confirmation of the fix since the change's full review (T350): its
	// base is the commit that review names, still in the branch's history;
	// any other base than the change's own is no full review (G1).
	reviewed, prior := "", ""
	if a.baseSet {
		reviewed = ldd.ConfirmBase(top, a.change, a.base)
	}
	confirming := reviewed != "" && f.Base == reviewed
	var set []ldd.Correction
	prior, _ = readReviewRecord(top, a.change)
	if confirming {
		set = ldd.Corrections(prior)
	}
	// What earlier rounds closed, as data for the reviewers (T350 R4).
	earlier := ldd.EarlierBlock(prior)
	if sub == "record" {
		switch base, _, _ := ldd.ChangeBase(top); {
		case reviewed != "" && !confirming:
			return fail(1, "%s; nothing written", ldd.Rebased(short(reviewed)))
		case a.baseSet && !confirming && f.Base != base:
			return fail(1, "the base %s is not the change's base (%s), and no full review of that commit is on record: a confirmation counts only after a full review: %s; nothing written", f.Base[:12], base[:min(12, len(base))], ldd.FullCmds)
		}
	}
	// What a failed confirmation leaves disputed goes to the owner (T350 R5, G4).
	if held := ldd.ReviewHeld(top, a.change, confirming); held != "" && (sub == "start" || sub == "record") {
		if sub == "record" {
			held += "; nothing written"
		}
		fmt.Fprintln(stderr, shownLines(strings.Split("jhon review "+sub+": "+held, "\n")))
		return 1
	}
	if sub == "start" && !confirming && ldd.ReviewedCommit(top) == "" {
		fmt.Fprintln(stderr, "jhon review start: note: the tree is not committed, so this review could not be confirmed later and every fix would need a full review: commit first, then `jhon review start`")
	}
	corrections := func(arbiter bool) string {
		if !confirming {
			return ""
		}
		return ldd.CorrectionsBlock(short(reviewed), set, arbiter)
	}
	// One measure of a confirmation, as status takes it (T350 S1).
	if confirming && (sub == "start" || sub == "record") {
		if n := ldd.ConfirmTokens(top, a.change, f, risk, corrections(false), earlier); n > ldd.PromptTokenCap && sub == "record" {
			return fail(1, "%s; nothing written", ldd.TooLarge(short(reviewed), n))
		} else if n > ldd.PromptTokenCap {
			return fail(1, "%s", ldd.TooLarge(short(reviewed), n))
		}
	}
	root, _ := Root()
	template := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, "prose", "review", name+".md"))
		return string(b), err
	}
	files := ldd.FilesBlock(top, f)
	switch sub {
	case "start":
		return reviewStart(stdout, fail, root, template, risk, f, files, ldd.TestsToJudgeBlock(execution.TurnedGreenOf(top, a.change)), short(reviewed), corrections(false), earlier, set)
	case "refute", "validate":
		raw, _ := io.ReadAll(stdin)
		var findings []ldd.Finding
		if sub == "refute" {
			facets, err := ldd.ParseFacetResults(raw)
			if err == nil {
				facets, err = ldd.CheckFacets(facets, f.Subject)
			}
			if err != nil {
				return fail(1, "%v", err)
			}
			findings = ldd.AllFindings(facets)
		} else {
			rr, err := ldd.ParseReviewResults(raw)
			if err == nil {
				rr.Facets, err = ldd.CheckFacets(rr.Facets, f.Subject)
			}
			all := ldd.AllFindings(rr.Facets)
			if err == nil {
				err = ldd.CheckRole(rr.Challenger, "challenger", f.Subject, ldd.IDs(all))
			}
			if err != nil {
				return fail(1, "%v", err)
			}
			findings = ldd.Standing(all, rr.Challenger)
		}
		t, err := template(map[string]string{"refute": "challenger", "validate": "arbiter"}[sub])
		if err != nil {
			return fail(2, "its prompt template cannot be read: %v", err)
		}
		list, _ := json.MarshalIndent(nonNil(findings), "", "  ")
		prompt := ldd.Fill(t, map[string]string{"subject": f.Subject, "findings": string(list), "diff": f.Diff, "files": files, "corrections": corrections(sub == "validate"), "earlier": earlier})
		agent := map[string]string{"refute": "prism-challenger", "validate": "prism-arbiter"}[sub]
		if n := ldd.EstTokens(len(prompt)); n > ldd.PromptTokenCap {
			reviewJSON(stdout, map[string]any{"subject": f.Subject, "base": f.Base, "candidate": f.Candidate,
				"fallback": fmt.Sprintf("the %s prompt is ~%d tokens, over the %d-token cap: the %s agent answers instead", strings.TrimPrefix(agent, "prism-"), n, ldd.PromptTokenCap, agent)})
			return 0
		}
		m, err := manifest.Load(root)
		if err != nil {
			return fail(2, "agents.yaml: %v", err)
		}
		model, effort, source := reviewModel(m, activeProfile(), agent)
		reviewJSON(stdout, map[string]any{"routing_key": agent, "model": model, "effort": effort, "model_source": source,
			"prompt": prompt, "bytes": len(prompt), "est_tokens": ldd.EstTokens(len(prompt))})
		return 0
	}
	var raw []byte
	byFlag := len(a.facets) > 0 || a.challenger != "" || a.arbiter != ""
	if byFlag {
		if raw, err = agentAnswers(a, f.Subject); err != nil {
			return fail(1, "%v; nothing written", err)
		}
	} else {
		raw, _ = io.ReadAll(stdin)
	}
	// hint names the flag that carries role's answer, when it was not given.
	hint := func(err error, role, given string) error {
		if err != nil && byFlag && given == "" {
			return fmt.Errorf("%v (pass the prism-%s agent's answer with --%s <answer>)", err, role, role)
		}
		return err
	}
	rr, err := ldd.ParseReviewResults(raw)
	if err == nil {
		rr.Facets, err = ldd.CheckFacets(rr.Facets, f.Subject)
	}
	all := ldd.AllFindings(rr.Facets)
	if err == nil {
		err = hint(ldd.CheckRole(rr.Challenger, "challenger", f.Subject, ldd.IDs(all)), "challenger", a.challenger)
	}
	if err == nil {
		err = hint(ldd.CheckRole(rr.Arbiter, "arbiter", f.Subject, ldd.IDs(ldd.Standing(all, rr.Challenger))), "arbiter", a.arbiter)
	}
	if err == nil {
		for _, l := range risk.Facets {
			if !slices.ContainsFunc(rr.Facets, func(r ldd.FacetResult) bool { return r.Facet == l }) {
				err = fmt.Errorf("no result for the %s facet, which this diff calls for (%s)", l, strings.Join(risk.Facets, ", "))
				break
			}
		}
	}
	if err != nil {
		return fail(1, "%v; nothing written", err)
	}
	red := ldd.Reduce(rr)
	rel := filepath.Join(layout.For(top).ChangeDir(a.change), ldd.ReviewFile)
	verdict, extra := red.Verdict, map[string]any{}
	text, head := "", ""
	// A warning closed earlier, re-reported on the same code, is dropped (T350 R3).
	if n := ldd.DropClosed(top, f.Candidate, &red, prior); n > 0 {
		head, extra["already_closed"] = fmt.Sprintf("already_closed: %d\n", n), n
	}
	if confirming {
		resolved, unresolved, err := ldd.Resolve(rr.Arbiter, set)
		if err != nil {
			return fail(1, "%v: give the arbiter the prompt `jhon review validate --subject %s --base %s` prints and record its answer; nothing written", err, f.Subject, short(reviewed))
		}
		var conf string
		// What lifted the hold, and every earlier allowance, stays named (T350 B2).
		head = ldd.AllowedBy(top, a.change, prior) + head
		verdict, conf = ldd.ConfirmationText(reviewed, f, red, resolved, unresolved, head)
		text = ldd.WithConfirmation(prior, conf)
		extra["confirms"], extra["unresolved"] = reviewed, nonNilIDs(unresolved)
	} else {
		done := ""
		if len(red.Unavailable) == 0 {
			// The commit a confirmation of a later fix starts from (T350 R1).
			done = ldd.ReviewedCommit(top)
		}
		text = ldd.RecordText(a.change, f.Subject, f.Base, done, red, head)
		if closed := ldd.ClosedLines(prior); len(closed) > 0 {
			text = ldd.WithClosed(text, closed)
		}
		if done != "" {
			extra["reviewed"] = done
		}
	}
	if err := writeAtomic(layout.At(top, rel), text); err != nil {
		return fail(2, "%v", err)
	}
	out := map[string]any{"record": filepath.ToSlash(rel), "subject": f.Subject, "base": f.Base, "facets": red.Facets, "verdict": verdict,
		"correction_set": ldd.IDs(red.CorrectionSet), "for_verify": ldd.IDs(red.ForVerify), "follow_ups": ldd.IDs(red.FollowUps),
		"information": ldd.IDs(red.Information), "refuted": ldd.IDs(red.Refuted), "unavailable": red.Unavailable}
	maps.Copy(out, extra)
	reviewJSON(stdout, out)
	return 0
}

// readReviewRecord is change's review-prism.md at top, "" when unread.
func readReviewRecord(top, change string) (string, error) {
	b, err := boundedfile.ReadFile(layout.At(top, filepath.Join(layout.For(top).ChangeDir(change), ldd.ReviewFile)))
	return string(b), err
}

func short(sha string) string { return sha[:min(12, len(sha))] }

func nonNilIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

// reviewStart prints `jhon review start`'s object. judge is the change's
// tests to judge (T137), which each facet prompt ends with; "" for none.
// confirms is the reviewed commit a confirmation confirms the fix since, ""
// for a full review; corrections what its facet prompts carry of that
// review's correction set (set, T350 C).
func reviewStart(stdout io.Writer, fail func(int, string, ...any) int, root string, template func(string) (string, error), risk ldd.Risk, f vcs.Frozen, files, judge, confirms, corrections, earlier string, set []ldd.Correction) int {
	t, err := template("facet")
	if err != nil {
		return fail(2, "its prompt template cannot be read: %v", err)
	}
	m, err := manifest.Load(root)
	if err != nil {
		return fail(2, "agents.yaml: %v", err)
	}
	profile := activeProfile()
	reasons := ldd.ReasonsBlock(risk.Reasons)
	facets := []any{}
	for _, facet := range risk.Facets {
		agent := "prism-" + facet
		scope := ""
		if i := slices.IndexFunc(m.Agents, func(a manifest.Agent) bool { return a.Name == agent }); i >= 0 && m.Agents[i].Vars != nil {
			scope, _ = m.Agents[i].Vars.Get("scope")
		}
		model, effort, source := reviewModel(m, profile, agent)
		prompt := ldd.Fill(t, map[string]string{"facet": facet, "scope": scope, "reasons": reasons, "subject": f.Subject, "diff": f.Diff, "files": files, "corrections": corrections, "earlier": earlier})
		if judge != "" {
			prompt += "\n\n" + judge
		}
		n := ldd.EstTokens(len(prompt))
		if n > ldd.PromptTokenCap && confirms == "" {
			// Too large for one completion: the facet agents, which read the
			// frozen tree with tools, review it (T340).
			reviewJSON(stdout, map[string]any{"subject": f.Subject, "base": f.Base, "candidate": f.Candidate, "facets_due": append([]string{}, risk.Facets...),
				"fallback": fmt.Sprintf("the %s facet prompt is ~%d tokens, over the %d-token cap: the facet agents review this", facet, n, ldd.PromptTokenCap)})
			return 0
		}
		facets = append(facets, map[string]any{"facet": facet, "routing_key": agent, "model": model, "effort": effort, "model_source": source,
			"prompt": prompt, "bytes": len(prompt), "est_tokens": n})
	}
	out := map[string]any{"subject": f.Subject, "base": f.Base, "candidate": f.Candidate, "facets": facets}
	if len(set) > 0 {
		var ids []string
		for _, c := range set {
			ids = append(ids, c.ID)
		}
		out["corrections"] = ids
	}
	reviewJSON(stdout, out)
	return 0
}

// agentAnswers is `record`'s input built from the agents' answers a names
// (--facet, --challenger, --arbiter), each read as the native path reads a
// completion (jsonLine, roleAnswer): the object stdin carries otherwise. A
// role not named answers nothing, which holds only when it had nothing to
// judge.
func agentAnswers(a reviewArgs, subject string) ([]byte, error) {
	read := func(flag, v string) (json.RawMessage, error) {
		text := v
		if !strings.HasPrefix(strings.TrimSpace(v), "{") {
			b, err := boundedfile.ReadFile(v)
			if err != nil {
				return nil, fmt.Errorf("--%s %s cannot be read: %v", flag, v, err)
			}
			text = string(b)
		}
		line := answerJSON(text)
		if line == nil {
			return nil, fmt.Errorf("--%s %s holds no line of JSON: pass the agent's answer as it returned it", flag, v)
		}
		return line, nil
	}
	facets := []json.RawMessage{}
	for _, v := range a.facets {
		line, err := read("facet", v)
		if err != nil {
			return nil, err
		}
		facets = append(facets, line)
	}
	in := map[string]any{"facets": facets}
	for _, r := range []struct{ name, v string }{{"challenger", a.challenger}, {"arbiter", a.arbiter}} {
		in[r.name] = map[string]any{"subject_hash": subject, "role": r.name, "results": []any{}}
		if r.v == "" {
			continue
		}
		line, err := read(r.name, r.v)
		if err != nil {
			return nil, err
		}
		if in[r.name], err = roleAnswer(string(line), r.name); err != nil {
			return nil, fmt.Errorf("--%s %s: %v", r.name, r.v, err)
		}
	}
	return json.Marshal(in)
}

// answerJSON is the JSON object an agent's answer holds, on one line: the
// whole text when it is one object (pretty-printed over several lines too),
// else its last line that is one (jsonLine), else its last balanced {…}
// block that is one (a fenced or pretty-printed object among words); nil
// when it holds none.
func answerJSON(text string) json.RawMessage {
	one := func(s string) json.RawMessage {
		var v map[string]json.RawMessage
		var b bytes.Buffer
		if json.Unmarshal([]byte(s), &v) != nil || json.Compact(&b, []byte(s)) != nil {
			return nil
		}
		return b.Bytes()
	}
	if v := one(strings.TrimSpace(text)); v != nil {
		return v
	}
	if v := jsonLine(text); v != nil {
		return v
	}
	// Each '{' that opens a value, past the end of the last one found.
	var last json.RawMessage
	for i := 0; i < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		d := json.NewDecoder(strings.NewReader(text[i:]))
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			continue
		}
		if v := one(string(raw)); v != nil {
			last = v
			i += int(d.InputOffset()) - 1
		}
	}
	return last
}

// activeProfile is the active profile, nil when none.
func activeProfile() any {
	pf, _ := render.ReadProfiles()
	_, profile := profiles.Active(pf)
	return profile
}

// reviewModel is agent's pi model and effort under profile, resolved as the
// rendered agents are (profiles.ModelFor: the profile's row for the agent,
// else its tier, else agents.yaml's tier), and where it came from:
// profile-agent, profile-tier or agents.yaml; all "" when unresolved.
func reviewModel(m manifest.Manifest, profile any, agent string) (model, effort, source string) {
	return reviewModelIn(m, profile, "pi", agent)
}

// reviewModelIn is reviewModel in runtime (pi or claude-code).
func reviewModelIn(m manifest.Manifest, profile any, runtime, agent string) (model, effort, source string) {
	i := slices.IndexFunc(m.Agents, func(a manifest.Agent) bool { return a.Name == agent })
	if i < 0 {
		return "", "", ""
	}
	v, ok := profiles.ModelFor(m.TierTable(), profile, runtime, profiles.Agent{Name: agent, Tier: m.Agents[i].Tier})
	if !ok {
		return "", "", ""
	}
	tier, ok := profiles.TierValue(jscompat.String(v.Value))
	if !ok {
		return "", "", ""
	}
	switch {
	case strings.HasPrefix(v.Source, "profile agent "):
		source = "profile-agent"
	case strings.HasPrefix(v.Source, "profile tier "):
		source = "profile-tier"
	default:
		source = "agents.yaml"
	}
	return tier.Model, tier.Effort, source
}

// nonNil is findings, [] when none.
func nonNil(findings []ldd.Finding) []ldd.Finding {
	if findings == nil {
		return []ldd.Finding{}
	}
	return findings
}

// reviewJSON prints v to w as one line of JSON, HTML characters unescaped.
func reviewJSON(w io.Writer, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	w.Write(b.Bytes())
}

// writeAtomic writes text to file through a temporary file in its directory.
func writeAtomic(file, text string) error {
	dir := filepath.Dir(file)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return errors.New("the change's directory " + dir + " does not exist")
	}
	tmp, err := os.CreateTemp(dir, ".review-prism-*")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
