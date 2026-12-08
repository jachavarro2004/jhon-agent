package render

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/manifest"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/auditcheck"
)

// auditRegistry holds `audit_rules` to the behavioural anchors and the
// audit's checks, and the runtime capability model to its rules.
func (e *engine) auditRegistry(vocab *vocabulary, add func(string, int, string, string)) {
	classes := []string{"deterministic", "heuristic"}
	rules := vocab.auditRules
	reg := func(msg string) { add(vocab.file, 0, "audit-registry", msg) }
	if len(rules) == 0 {
		reg("declares no audit_rules")
	}
	var named, seen []string
	for _, r := range rules {
		anchor, hasAnchor := r["anchor"]
		a := anchor
		if !hasAnchor {
			a = "(no anchor)"
		}
		if anchor == "" {
			reg("an audit_rules entry has no anchor")
		} else if !slices.Contains(behaviouralAnchors, anchor) {
			reg(a + " is not a behavioural anchor the renderer enumerates (audit-registry)")
		}
		if anchor != "" && slices.Contains(seen, anchor) {
			reg(a + " has more than one audit_rules entry")
		}
		if anchor != "" {
			seen = append(seen, anchor)
		}
		check := r["check"]
		if check == "" {
			reg(a + ": entry has no check")
			continue
		}
		if check == "none" {
			if r["reason"] == "" {
				reg(a + ": check none needs a reason")
			}
			continue
		}
		// One check, or an inline list of the forms that read one rule.
		checks := contract.InlineList(check)
		if checks == nil {
			checks = []string{check}
		}
		for _, c := range checks {
			named = append(named, c)
			if !slices.Contains(auditcheck.Names, c) {
				reg(fmt.Sprintf("%s: %s is not a check internal/audit exports", a, c))
			}
		}
		// pending_on names the runtimes where a verified rule's check has no
		// real fixtures yet: there it reports a would-be violation.
		if p, ok := r["pending_on"]; ok {
			runtimes := contract.InlineList(p)
			if len(runtimes) == 0 || slices.ContainsFunc(runtimes, func(rt string) bool { return !slices.Contains(e.m.Matrix.Runtimes, rt) }) {
				reg(fmt.Sprintf("%s: pending_on must list runtimes agents.yaml declares, found '%s'", a, p))
			}
		}
		if !slices.Contains(classes, r["evidence_class"]) {
			reg(fmt.Sprintf("%s: evidence_class must be deterministic or heuristic, found '%s'", a, r["evidence_class"]))
		}
		statuses := strings.Join(vocab.auditValidationStatus, "|")
		if r["evidence_class"] == "deterministic" {
			if r["validation_status"] == "" {
				reg(fmt.Sprintf("%s: a deterministic check declares validation_status (%s)", a, statuses))
			} else if !slices.Contains(vocab.auditValidationStatus, r["validation_status"]) {
				reg(fmt.Sprintf("%s: validation_status must be one of %s, found '%s'", a, statuses, r["validation_status"]))
			}
		}
		_, positive := r["real_positive"]
		_, negative := r["real_negative"]
		if positive || negative {
			reg(a + ": real_positive and real_negative are renamed real_clean and real_violation")
		}
		clean, violation := contract.InlineList(r["real_clean"]), contract.InlineList(r["real_violation"])
		if r["validation_status"] == "verified" && (len(clean) == 0 || len(violation) == 0) {
			reg(a + ": verified needs real_clean and real_violation fixtures")
		}
		for _, dir := range append(clean, violation...) {
			if e.inRelease() {
				break // the fixtures are the checkout's evidence (T10f)
			}
			at := filepath.Join(e.root, "test/testdata/audit", dir)
			if fi, err := os.Stat(at); !fixtureName.MatchString(dir) || err != nil || !fi.IsDir() {
				reg(fmt.Sprintf("%s: %s is not a fixture directory under test/testdata/audit", a, dir))
				continue
			}
			if !realFixture(at) {
				reg(fmt.Sprintf(`%s: %s is not marked real (source.json): it needs "real": true and the session of its main transcript`, a, dir))
			}
		}
	}
	for _, anchor := range behaviouralAnchors {
		if !slices.Contains(seen, anchor) {
			reg(anchor + " has no audit_rules entry")
		}
	}
	for _, c := range auditcheck.Names {
		if !slices.Contains(named, c) {
			reg(c + " is exported by internal/audit and named by no entry")
		}
	}

	// Docket AG: every anchor declares a guarantee level for every runtime,
	// and the primitive matrix backs each one. The level names are the
	// vocabulary's, in this order, because the rules read them by position.
	levels := []string{"enforced", "behavioural", "unsupported"}
	verification := []string{"verified", "documented", "unknown"}
	if j := strings.Join(vocab.guaranteeLevels, ", "); j != strings.Join(levels, ", ") {
		add(vocab.file, 0, "runtime-guarantee", fmt.Sprintf("guarantee_levels must be [%s], found [%s]", strings.Join(levels, ", "), j))
	}
	if j := strings.Join(vocab.primitiveVerification, ", "); j != strings.Join(verification, ", ") {
		add(vocab.file, 0, "runtime-matrix", fmt.Sprintf("primitive_verification must be [%s], found [%s]", strings.Join(verification, ", "), j))
	}
	if len(vocab.spikeRecordFields) == 0 {
		add(vocab.file, 0, "runtime-matrix", "spike_record_fields is not declared")
	}
	manifestFile := filepath.Join(e.prose, "agents.yaml")
	for _, p := range e.matrixProblems() {
		add(manifestFile, 0, p.Rule, p.Msg)
	}
	// A runtime this render projects never receives a configuration that
	// does not fit: its inline bundle is held to its budget here.
	for _, rt := range enforcementProjections.Keys() {
		if why := manifest.BudgetProblem(e.m.Matrix, rt, len(e.alwaysOnBundle(rt))); why != "" {
			add(manifestFile, 0, "runtime-matrix", rt+": "+why)
		}
	}
}

// matrixProblems are the capability model's problems against the
// vocabulary, the audit rules, and the projections.
func (e *engine) matrixProblems() []manifest.Finding {
	vocab := e.vocabulary()
	return manifest.MatrixProblems(e.m.Matrix, manifest.MatrixContext{
		Levels: []string{"enforced", "behavioural", "unsupported"}, Verifications: []string{"verified", "documented", "unknown"},
		Anchors: behaviouralAnchors, AuditRules: vocab.auditRules, Projections: enforcementProjections,
		// A release ships without the evidence under test/ (T10f): the
		// checkout judged it; the release takes a cited path for the kind
		// its shape names.
		Exists: func(p string) bool { return e.inRelease() || exists(joinPath(e.root, p)) },
		Evidence: func(p string, c manifest.Claim) manifest.Evidence {
			if e.inRelease() && !exists(joinPath(e.root, p)) {
				switch {
				case spikeRecord.MatchString(p):
					return manifest.Evidence{Kind: "spike"}
				case auditFixture.MatchString(p):
					return manifest.Evidence{Kind: "real-session"}
				}
				return manifest.Evidence{}
			}
			return e.evidenceKind(p, vocab.spikeRecordFields, c)
		},
		RefusalPrimitives: refusalPrimitives,
	})
}

// realFixture is whether a fixture directory's source.json says real and
// names the session of its main transcript.
func realFixture(dir string) bool {
	var source any = jscompat.Undefined{}
	if b, err := os.ReadFile(filepath.Join(dir, "source.json")); err == nil {
		if v, err := jscompat.ParseJSON(jscompat.DecodeUTF8(b)); err == nil {
			source = v
		}
	}
	main := ""
	for _, f := range readDir(dir) {
		if strings.HasSuffix(f.Name(), ".jsonl") {
			main = f.Name()
			break
		}
	}
	session, ok := jscompat.Prop(source, "session").(string)
	return jscompat.Prop(source, "real") == true && main != "" && ok && session == strings.TrimSuffix(main, ".jsonl")
}

var (
	spikeRecord    = lazyregexp.New(`^test/testdata/spikes/[\w.-]+/record\.json$`)
	auditFixture   = lazyregexp.New(`^test/testdata/audit/([\w.-]+)/?$`)
	guardMechanism = lazyregexp.New(`^hooks/[\w-]+-guard\.mjs$`)
)

// evidenceKind is what a path cited by a `verified` primitive proves: a
// spike record holding every `spike_record_fields` field and corresponding
// to the claim that cites it (docket AR: a filled form is not a proof), or
// a real-session fixture. Anything else, a unit test included, proves
// nothing about the runtime.
func (e *engine) evidenceKind(rel string, fields []string, claim manifest.Claim) manifest.Evidence {
	at := joinPath(e.root, rel)
	if spikeRecord.MatchString(rel) {
		b, err := os.ReadFile(at)
		var record any
		if err == nil {
			record, err = jscompat.ParseJSON(jscompat.DecodeUTF8(b))
		}
		o, ok := record.(*jscompat.Object)
		if err != nil || !ok {
			return manifest.Evidence{Invalid: "is not a JSON object"}
		}
		var missing []string
		for _, f := range fields {
			if emptyValue(jscompat.Prop(o, f)) {
				missing = append(missing, f)
			}
		}
		if len(missing) > 0 {
			return manifest.Evidence{Invalid: "lacks " + strings.Join(missing, ", ")}
		}
		guard := jscompat.String(jscompat.Prop(o, "guard"))
		// A record pins the guard's version, so a guard since removed still
		// evidences the runtime primitive it exercised.
		mechanism := guard == claim.Primitive || (claim.Primitive == "blocking-hook-agent" && guardMechanism.MatchString(guard))
		var wrong []string
		if rt := jscompat.Prop(o, "runtime"); rt != any(claim.Runtime) {
			wrong = append(wrong, fmt.Sprintf("runtime %s is not %s", jscompat.String(rt), claim.Runtime))
		}
		if v := jscompat.Prop(o, "runtime_version"); v != any(claim.Version) {
			wrong = append(wrong, fmt.Sprintf("runtime_version %s is not %s", jscompat.String(v), claim.Version))
		}
		if !mechanism {
			wrong = append(wrong, fmt.Sprintf("guard %s is not a mechanism of %s", guard, claim.Primitive))
		}
		if len(wrong) > 0 {
			return manifest.Evidence{Invalid: "does not correspond to the claim: " + strings.Join(wrong, "; ")}
		}
		return manifest.Evidence{Kind: "spike"}
	}
	if auditFixture.MatchString(rel) {
		if fi, err := os.Stat(at); err == nil && fi.IsDir() && realFixture(at) {
			return manifest.Evidence{Kind: "real-session"}
		}
	}
	return manifest.Evidence{}
}

// emptyValue is a record field a spike leaves unfilled: absent, null, "",
// or an object or list with nothing in it.
func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil, jscompat.Undefined:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case *jscompat.Object:
		return len(x.Keys()) == 0
	}
	return false
}
