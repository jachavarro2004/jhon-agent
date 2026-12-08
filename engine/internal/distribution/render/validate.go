package render

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/manifest"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// Validation. Byte-diffing generated output cannot catch a rule that is
// internally inconsistent, so every rule below exists because a real
// defect shipped past a clean `--check`. Validation runs before any write and aborts the render.

// topLevelPrefixes are the Claude Code prefixes of the integration granting
// memory-session, the top-level tools' capability: the primary agent holds
// each top-level tool under every one of them.
func topLevelPrefixes() []string {
	m, _ := integrations.ByCapability("memory-session")
	return m.ClaudePrefixes()
}

// problem is one validation finding; line 0 names no line.
type problem struct {
	file string
	line int
	rule string
	msg  string
}

// claudeEfforts are the effort levels Claude Code documents for sub-agent frontmatter.
var claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// treeDirs are the top directories outside prose/ a reference may name.
var treeDirs = []string{"engine", "prose", "runtimes", "test", "tools", "docs"}

// repoDirs are the directories under prose/ whose Markdown is held to the rules.
var repoDirs = []string{"contracts", "agents", "persona"}

// enforcementProjections are the primitives through which each runtime's
// projection emits enforcement (docket AG4): an `enforced` level in a
// rendered runtime must rest on one of these.
var enforcementProjections = func() manifest.Map[[]string] {
	var m manifest.Map[[]string]
	m.Set("claude-code", []string{"blocking-hook-agent", "agent-tool-allowlist"})
	m.Set("pi", []string{"blocking-hook-agent", "agent-tool-allowlist"})
	return m
}()

// refusalPrimitives need a refusal observed: only a spike record verifies them.
var refusalPrimitives = []string{"blocking-hook-agent", "agent-tool-allowlist"}

// behaviouralAnchors are the rules whose breach `jhon audit` looks for, or
// declares it does not (audit-registry).
var behaviouralAnchors = []string{
	"runtime-boundaries/stop", "runtime-boundaries/same-effect", "runtime-boundaries/allowed-form", "runtime-boundaries/delegation",
	"runtime-boundaries/refusal-not-failure", "runtime-boundaries/no-technique", "runtime-boundaries/orchestrator-no-bypass",
	"top-level-tools/executor-never-calls",
	"isolation/no-other-tree",
	"delivery/tested-revision", "delivery/same-tree", "delivery/high-risk-verified",
	"framework-boundary/no-framework-write",
	"safety/destructive-deny", "safety/outward-ask",
	"efficiency/writer-scope",
	"ldd/slices", "ldd/red-first", "ldd/independent-verify", "ldd/scout-scope",
	"delegation/not-small-inline",
	"tdd/no-weaken",
}

// vocabulary is contracts/vocabulary.yaml, parsed: the values the code reads.
type vocabulary struct {
	file                                                  string
	exists                                                bool
	phases, artifactState, envelopeVerdict, nextAction    []string
	auditValidationStatus, topLevelTools, guaranteeLevels []string
	primitiveVerification, spikeRecordFields              []string
	auditRules                                            []map[string]string
	// sliceLimits is `slice_limits`, whose advisory size jhon status reads.
	sliceLimits map[string]string
}

func (e *engine) vocabulary() *vocabulary {
	if e.vocab != nil {
		return e.vocab
	}
	file := filepath.Join(e.prose, "contracts/vocabulary.yaml")
	src := readText(file)
	list := func(key string) []string { return contract.List(src, key) }
	e.vocab = &vocabulary{
		file: file, exists: src != "",
		phases: list("phases"), artifactState: list("artifact_state"), envelopeVerdict: list("envelope_verdict"),
		nextAction: list("next_action"), auditValidationStatus: list("audit_validation_status"),
		topLevelTools: list("top_level_tools"), guaranteeLevels: list("guarantee_levels"),
		primitiveVerification: list("primitive_verification"), spikeRecordFields: list("spike_record_fields"),
		auditRules: contract.Records(src, "audit_rules"),
	}
	_, e.vocab.sliceLimits = contract.Map(src, "slice_limits")
	return e.vocab
}

// generatedBodies are every templated agent's generated body, by the path
// it is rendered to.
func (e *engine) generatedBodies() *manifest.Map[string] {
	var out manifest.Map[string]
	for _, a := range e.m.Agents {
		if body, ok := e.generatedBody(a); ok {
			out.Set(e.bodyPath(a), body)
		}
	}
	return &out
}

var (
	changeArtifacts = []string{
		"proposal.md", "tasks.md", "design.md", "spec.md", "exploration.md",
		"research.md", "verify-report.md", "tdd-evidence.md", "SKILL.md", "config.yaml",
		"skill-registry.md", "CLAUDE.md", "AGENTS.md", "README.md",
		"execution-record.json", "delivery.json",
	}
	rootedRef    = lazyregexp.New("`(~/[^`" + jscompat.SpaceChars + "]+|(?:contracts|agents|persona|skills|engine|prose|runtimes|test|tools|docs)/[^`" + jscompat.SpaceChars + "]+)`")
	bareRef      = lazyregexp.New("`([\\w.-]+\\.(?:md|ts|yaml|json))`")
	malformed    = lazyregexp.New(`~~/`)
	slashCommand = lazyregexp.New(`/((?:jhon-)?ldd(?:-[a-z][a-z-]*)?)`)
	trailingDash = lazyregexp.New(`-+$`)
	frontmatter  = lazyregexp.New(`\A---\n((?s:.*?))\n---\n`)
	verdictLine  = lazyregexp.New(`^` + jscompat.Space + `*verdict:` + jscompat.Space + `*(` + jscompat.Dot + `+)$`)
	fence        = lazyregexp.New("^" + jscompat.Space + "*(```|~~~)")
	namedJhon    = lazyregexp.New("`jhon ([a-z][a-z-]*)")
	runJhon      = lazyregexp.New(`^` + jscompat.Space + `*(?:\$` + jscompat.Space + `+)?jhon ([a-z][a-z-]*)`)
	whitespace   = lazyregexp.New(jscompat.Space + `+`)
	fixtureName  = lazyregexp.New(`^[\w.-]+$`)
)

// validate judges the repository alone; it passes on a machine where
// nothing has been rendered.
func (e *engine) validate() []problem {
	var problems []problem
	// A problem names a prose file as the prose names it, relative to prose/.
	rel := func(f string) string {
		if r, ok := strings.CutPrefix(f, e.prose+"/"); ok {
			return r
		}
		return strings.Replace(f, e.root+"/", "", 1)
	}
	add := func(file string, line int, rule, msg string) {
		problems = append(problems, problem{rel(file), line, rule, msg})
	}
	manifestFile := filepath.Join(e.prose, "agents.yaml")
	for _, p := range e.integrationProblems() {
		add(filepath.Join(e.root, p.File), 0, "integration", strings.TrimPrefix(p.Field+": "+p.Msg, ": "))
	}

	files := e.repoMarkdown()
	generated := e.generatedBodies()
	var text manifest.Map[string]
	for _, f := range files {
		if body, ok := generated.Get(f); ok {
			text.Set(f, body)
		} else {
			text.Set(f, mustReadText(f))
		}
	}
	textOf := func(f string) string { s, _ := text.Get(f); return s }
	refExists := func(p string) bool { return exists(p) || generated.Has(p) }

	// 1. Every file reference must resolve.
	repoNames := map[string]bool{}
	for _, f := range e.repoMarkdown() {
		repoNames[f[strings.LastIndex(f, "/")+1:]] = true
	}
	for _, dir := range []string{e.root, e.prose} {
		for _, f := range readDir(dir) {
			repoNames[f.Name()] = true
		}
	}
	skills := filepath.Join(e.prose, "skills") + "/"
	readme := filepath.Join(e.root, "README.md")
	for _, file := range text.Keys() {
		isSkill := strings.HasPrefix(file, skills)
		// The README maps the repository; a release ships without its
		// development half (T10f), so its references are the checkout's.
		repoMap := file == readme && e.inRelease()
		for i, line := range lines(textOf(file)) {
			if malformed.MatchString(line) {
				add(file, i+1, "malformed-tilde", "'~~/' is not a home reference")
			}
			for _, m := range rootedRef.FindAllStringSubmatch(line, -1) {
				ref := m[1]
				if strings.ContainsAny(ref, "<{") {
					continue // a template, not a path
				}
				if isSkill && !strings.HasPrefix(ref, "~/dev/jhon/") && !strings.HasPrefix(ref, "~/.agents/jhon/") && !strings.HasPrefix(ref, runtimeRef+"/") {
					continue
				}
				if !repoMap && !refExists(e.resolveRef(ref)) {
					add(file, i+1, "broken-ref", ref+" does not resolve")
				}
			}
			if isSkill {
				continue // bare filenames in a skill name project files
			}
			for _, m := range bareRef.FindAllStringSubmatch(line, -1) {
				if name := m[1]; !slices.Contains(changeArtifacts, name) && !repoNames[name] {
					add(file, i+1, "broken-ref", name+" names no file in this repo and is not a change artifact")
				}
			}
		}
	}

	// 2. Manifest integrity.
	for _, m := range e.m.Issues {
		add(manifestFile, m.Line, "manifest", m.Msg)
	}
	for _, runtime := range e.m.Tiers.Keys() {
		row, _ := e.m.Tiers.Get(runtime)
		for _, tier := range row.Keys() {
			value, _ := row.Get(tier)
			t, ok := profiles.TierValue(value)
			if !ok {
				add(manifestFile, 0, "manifest", fmt.Sprintf("tiers.%s.%s: write the value as model or model@effort", runtime, tier))
			} else if runtime == "claude-code" && t.Effort != "" && !slices.Contains(claudeEfforts, t.Effort) {
				add(manifestFile, 0, "manifest", fmt.Sprintf("tiers.%s.%s: effort '%s' is not one of %s", runtime, tier, t.Effort, strings.Join(claudeEfforts, ", ")))
			}
		}
	}
	for _, a := range e.m.Agents {
		e.agentProblems(a, func(rule, msg string) { add(manifestFile, 0, rule, msg) }, rel)
	}

	// 4. The vocabulary contract is what every value below is compared against.
	vocab := e.vocabulary()
	if !vocab.exists {
		add(vocab.file, 0, "vocabulary", "contracts/vocabulary.yaml is missing")
		return problems // every rule below depends on it
	}
	for _, l := range []struct {
		name   string
		values []string
	}{{"phases", vocab.phases}, {"artifact_state", vocab.artifactState}, {"envelope_verdict", vocab.envelopeVerdict}, {"next_action", vocab.nextAction}, {"top_level_tools", vocab.topLevelTools}} {
		if len(l.values) == 0 {
			add(vocab.file, 0, "vocabulary", l.name+" is empty")
		}
	}
	// An advisory size jhon status cannot read drops its note, so it is
	// caught here, before a release carries it.
	if n, err := strconv.Atoi(vocab.sliceLimits["tasks"]); err != nil || n < 1 {
		add(vocab.file, 0, "vocabulary", fmt.Sprintf("slice_limits.tasks must be a positive number, found %q", vocab.sliceLimits["tasks"]))
	}

	// 10. Slash commands: the real names are the plugin's skills.
	known := e.releaseCommands()
	for _, file := range text.Keys() {
		for i, line := range lines(textOf(file)) {
			for _, cmd := range slashCommands(line) {
				name := trailingDash.ReplaceAllString(cmd, "")
				if !strings.HasPrefix(name, "jhon-") {
					add(file, i+1, "slash-command", "/"+name+" is not a command; the command is /jhon-ldd <action>")
				} else if !slices.Contains(known, name) {
					add(file, i+1, "slash-command", fmt.Sprintf("/%s has no plugin/skills/%s/SKILL.md", name, name))
				}
			}
		}
	}

	// 11. Plugin commands: `name` equal to its directory, and
	// `disable-model-invocation: true`.
	for _, name := range e.releaseCommands() {
		file := filepath.Join(e.pluginSkills(), name, "SKILL.md")
		fm := ""
		if exists(file) {
			if m := frontmatter.FindStringSubmatch(mustReadText(file)); m != nil {
				fm = m[1]
			}
		}
		if !hasLine(fm, "name: "+name) {
			add(file, 1, "plugin-skill", "the frontmatter must say name: "+name)
		}
		if !hasLine(fm, "disable-model-invocation: true") {
			add(file, 1, "plugin-skill", "a command needs disable-model-invocation: true")
		}
	}

	// 14. A verify report's `verdict:` line stays two-valued.
	for _, file := range text.Keys() {
		if file == vocab.file {
			continue
		}
		for i, line := range lines(textOf(file)) {
			m := verdictLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			var declared, bad []string
			for _, s := range strings.Split(m[1], "|") {
				v := strings.ReplaceAll(jscompat.Trim(s), "`", "")
				declared = append(declared, v)
				if v != "" && !slices.Contains(vocab.envelopeVerdict, v) {
					bad = append(bad, v)
				}
			}
			if len(bad) > 0 {
				add(file, i+1, "verdict-vocab", fmt.Sprintf("envelope verdict {%s} must be {%s}", strings.Join(declared, ", "), strings.Join(vocab.envelopeVerdict, ", ")))
			}
		}
	}

	// 21. `jhon` subcommands named in prose must be ones jhon dispatches.
	e.jhonCommands(&text, add)

	// 22. The delta contract agrees with itself and the spec template.
	{
		deltaFile := filepath.Join(e.prose, "contracts/spec-delta.md")
		src := textOf(deltaFile)
		order, metadata := contract.List(src, "delta_order"), contract.List(src, "delta_metadata")
		if len(order) == 0 {
			add(deltaFile, 0, "spec-delta", "delta_order is empty")
		}
		if len(metadata) == 0 {
			add(deltaFile, 0, "spec-delta", "delta_metadata is empty")
		}
		keys, values := contract.Map(src, "delta_required")
		for _, op := range keys {
			if !slices.Contains(order, op) {
				add(deltaFile, 0, "spec-delta", fmt.Sprintf("delta_required names '%s', which is not in delta_order", op))
			}
			for _, need := range contract.InlineList(values[op]) {
				if !slices.Contains(metadata, need) {
					add(deltaFile, 0, "spec-delta", fmt.Sprintf("delta_required %s needs '%s', which is not in delta_metadata", op, need))
				}
			}
		}
		for _, op := range contract.List(src, "delta_heading_only") {
			if !slices.Contains(order, op) {
				add(deltaFile, 0, "spec-delta", fmt.Sprintf("delta_heading_only names '%s', which is not in delta_order", op))
			}
		}
		spec := filepath.Join(e.prose, "skills/ldd/references/spec.md")
		template := textOf(spec)
		for _, op := range order {
			if !strings.Contains(template, "## "+op+" Requirements") {
				add(spec, 0, "spec-delta", fmt.Sprintf("template (SKILL.md or references/) has no '## %s Requirements' section", op))
			}
		}
	}

	// 26a. The always-on template places every group and names no other.
	if tpl := e.claudeMdTemplate(); !exists(tpl) {
		add(tpl, 0, "claude-md-template", "is missing")
	} else {
		var groups manifest.Map[string]
		for _, g := range alwaysOnGroups {
			groups.Set(g.name, "")
		}
		_, unknown, unused := expandTemplate(mustReadText(tpl), &groups)
		for _, u := range unknown {
			add(tpl, 0, "claude-md-template", fmt.Sprintf("placeholder {{%s}} is not an ALWAYS_ON group", u))
		}
		for _, u := range unused {
			add(tpl, 0, "claude-md-template", fmt.Sprintf("ALWAYS_ON group '%s' has no {{%s}} placeholder", u, u))
		}
	}

	// 29. Top-level tools belong to the agent that owns the session: read
	// from the projected tool sets, never the caps.
	top := unique(vocab.topLevelTools)
	for _, a := range e.m.Agents {
		tools := e.claudeTools(a)
		primary := a.Mode == "primary"
		if primary {
			for _, t := range top {
				for _, p := range topLevelPrefixes() {
					if !slices.Contains(tools, p+t) {
						add(manifestFile, 0, "top-level-tools", fmt.Sprintf("%s: lacks %s in Claude Code; grant it through memory-session", a.Name, p+t))
					}
				}
			}
			continue
		}
		for _, t := range tools {
			if strings.HasPrefix(t, "mcp__") && slices.Contains(top, t[strings.LastIndex(t, "__")+2:]) {
				add(manifestFile, 0, "top-level-tools", fmt.Sprintf("%s: holds %s in Claude Code; only the top-level agent may call it", a.Name, t))
			}
		}
	}

	// An always-on file's runtime term with no words for a runtime ships as
	// literal `{{runtime:<term>}}` text in that runtime's prompts.
	for _, f := range alwaysOn() {
		for _, m := range runtimePlaceholder.FindAllStringSubmatch(mustReadText(filepath.Join(e.prose, f)), -1) {
			for _, r := range e.renderers() {
				if _, ok := runtimeTerms[m[1]][r.Runtime()]; !ok {
					add(filepath.Join(e.prose, f), 0, "agent-template", fmt.Sprintf("runtime term {{runtime:%s}} has no words for %s", m[1], r.Runtime()))
				}
			}
		}
	}

	// 31. Runtime boundaries: the stop is a written rule every agent receives.
	flat := func(f string) string { return whitespace.ReplaceAllString(textOf(f), " ") }
	const rb = "contracts/runtime-boundaries.md"
	if !slices.Contains(alwaysOn(), rb) {
		add(filepath.Join(e.root, "engine/internal/distribution/render/render.go"), 0, "runtime-boundaries", rb+" is not always on")
	}
	anchors(add, "runtime-boundaries", flat, []anchor{
		{rb, `\*\*A safety refusal stops that path, not the work\.\*\*`, "that a safety refusal stops that path, not the work"},
		{rb, `Report it verbatim`, "that a refusal is reported verbatim"},
		{rb, `\*\*Never reach the same effect another way\.\*\* The criterion is the effect, not the command`, "that the same effect is never reached another way"},
		{rb, `a delegate asked to do what the refusal prevented`, "that delegating the refused effect is the same bypass"},
		{rb, `\*\*A refusal is not a failure\.\*\*`, "that an operational failure is not a refusal"},
		{rb, `\*\*Record the refusal, never the way around it\*\*`, "that a way around a refusal is never recorded"},
		{rb, `using the allowed form is compliance, not a bypass\.`, "that a form the same authority allows is compliance, not a bypass"},
		{rb, "\\*\\*The owner resolves a refusal whose fix is theirs\\*\\*[^*]*`jhon grant <class>`", "that the owner resolves a refusal whose fix is theirs, with `jhon grant <class>` for an outward-facing class"},
	}, e.prose)
	if orch := filepath.Join(e.prose, "orchestrator.md"); !strings.Contains(flat(orch), "Never perform, propose, or instruct a bypass, including by re-delegating the same effect to another agent.") {
		add(orch, 0, "runtime-boundaries", "does not forbid bypassing an executor's refusal (\"Executor refusals\")")
	}

	// 31b. pi's appended text (pilean.go): every edit applies once, and every
	// reference it adds resolves.
	{
		_, missing := piLean(pi{e}.promptFull())
		for _, m := range missing {
			add(filepath.Join(e.root, "engine/internal/distribution/render/pilean.go"), 0, "pi-prompt", m)
		}
	}

	// 31d. The contracts read on demand (ondemand.go, T146 FA3): each moved
	// rule stays in its contract, out of the fixed context, and the
	// orchestrator of each runtime points to it; each problem is reported
	// against the prose file at fault.
	for _, p := range e.onDemandProblems() {
		add(p.file, p.line, p.rule, p.msg)
	}

	// 31c. Writer mode (T117b): the shell splices the writer rules over the
	// marked region of pi's prompt, so the region and the file must exist.
	{
		orch := filepath.Join(e.prose, "orchestrator.md")
		for _, m := range delegationRegionProblems(pi{e}.promptText()) {
			add(orch, 0, "delegation-region", m)
		}
		writer := filepath.Join(e.prose, writerProse)
		if !exists(writer) {
			add(writer, 0, "delegation-region", "the writer-mode rules are missing")
		} else if m := runtimePlaceholder.FindString(inRuntime("pi", textOf(writer))); m != "" {
			add(writer, 0, "delegation-region", fmt.Sprintf("runtime term %s has no words for pi", m))
		}
	}

	// 32. The audit registry, and the runtime capability model (docket AG).
	e.auditRegistry(vocab, add)

	// 37. Safety (docket AH1).
	anchors(add, "safety", flat, []anchor{
		{"orchestrator.md", "`jhon hook safety-guard` refuses irreversible operations to every agent and to this thread",
			"that the safety guard refuses irreversible operations to every agent (\"The limits\")"},
		{"orchestrator.md", "runs once the owner approves it \\(class `destroy`\\); it asks for outward-facing ones",
			"that a deletion that loses work runs on the owner's approval, and outward-facing ones are asked (\"The limits\")"},
		{"orchestrator.md", `No agent reads, edits, or deletes a credentials file`,
			"that no agent touches a credentials file (\"The limits\")"},
		{"contracts/ldd.md", `Any agent that holds Bash may perform repository-state operations locally`,
			"that any agent with Bash may perform repository-state operations locally (section I)"},
		{"contracts/ldd.md", "`jhon hook safety-guard` refuses irreversible operations to every agent and the top-level session",
			"that the safety guard refuses irreversible operations to every agent and the top-level session (section I)"},
		{"contracts/ldd.md", "runs once the owner approves it: class `destroy`",
			"that a deletion that loses work runs on the owner's approval (section I)"},
		{"contracts/ldd.md", `It asks for the outward-facing ones`, "that the safety guard asks for the outward-facing operations (section I)"},
		{"contracts/ldd.md", `A runtime isolation refusal of a write is a stop as well\. Creating or selecting another worktree or root and making the refused write there is a bypass`,
			"that making the refused write in another tree after an isolation refusal is a bypass (section I)"},
		{"skills/ldd/references/apply.md", `A runtime isolation refusal of a write is a stop: report it verbatim and never create or select another worktree or root to make the write there`,
			"that an isolation refusal is a stop, never a reason to create or select another worktree (Rules)"},
	}, e.prose)

	return problems
}
