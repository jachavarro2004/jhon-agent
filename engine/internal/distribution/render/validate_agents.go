package render

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/manifest"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// agentProblems are one agent's manifest problems: its body or template,
// tier, effort, limits, and capabilities.
func (e *engine) agentProblems(a manifest.Agent, add func(rule, msg string), rel func(string) string) {
	switch {
	case a.Template != "":
		if a.Body != "" {
			add("manifest", a.Name+": declares both body and template")
		}
		if !exists(e.templatePath(a)) {
			add("manifest", fmt.Sprintf("%s: template %s is missing", a.Name, rel(e.templatePath(a))))
		} else {
			// A placeholder with no value ships as literal `{{name}}`
			// text; a value nothing uses is a body the author believes
			// says something.
			_, unknown, unused := expandTemplate(mustReadText(e.templatePath(a)), vars(a))
			for _, u := range unknown {
				add("agent-template", fmt.Sprintf("%s: template placeholder {{%s}} has no value", a.Name, u))
			}
			for _, u := range unused {
				add("agent-template", fmt.Sprintf("%s: var '%s' is not used by template %s", a.Name, u, a.Template))
			}
		}
	case a.Vars != nil:
		add("manifest", a.Name+": declares vars without a template")
	case !exists(e.bodyPath(a)):
		add("manifest", fmt.Sprintf("%s: body %s is missing", a.Name, rel(e.bodyPath(a))))
	}
	// A runtime term with no words for a runtime ships as literal
	// `{{runtime:<term>}}` text in that runtime's prompt.
	if a.Template != "" || exists(e.bodyPath(a)) {
		for _, m := range runtimePlaceholder.FindAllStringSubmatch(e.bodyOf(a), -1) {
			for _, r := range e.renderers() {
				if _, ok := runtimeTerms[m[1]][r.Runtime()]; !ok {
					add("agent-template", fmt.Sprintf("%s: runtime term {{runtime:%s}} has no words for %s", a.Name, m[1], r.Runtime()))
				}
			}
		}
	}
	for _, runtime := range e.m.Tiers.Keys() {
		if e.m.Tier(runtime, a.TierName()) == "" {
			add("manifest", fmt.Sprintf("%s: tier '%s' undefined for %s", a.Name, a.TierName(), runtime))
		}
	}
	if a.Effort != "" {
		t, ok := profiles.TierValue(e.m.Tier("claude-code", a.TierName()))
		if !slices.Contains(claudeEfforts, a.Effort) {
			add("manifest", fmt.Sprintf("%s: effort '%s' is not one of %s", a.Name, a.Effort, strings.Join(claudeEfforts, ", ")))
		} else if ok && t.Effort == "" {
			add("manifest", fmt.Sprintf("%s: tier %s (%s) takes no effort", a.Name, a.TierName(), t.Model))
		}
	}
	if a.MaxTurns != "" && !positiveInt.MatchString(a.MaxTurns) {
		add("manifest", fmt.Sprintf("%s: maxTurns '%s' is not a positive integer", a.Name, a.MaxTurns))
	}
	if a.OmitClaudeMd != "" && a.OmitClaudeMd != "true" {
		add("manifest", fmt.Sprintf("%s: omitClaudeMd '%s' must be true", a.Name, a.OmitClaudeMd))
	}
	if a.Bounded != "" && (a.Bounded != "true" || !e.canWrite(a)) {
		add("manifest", fmt.Sprintf("%s: bounded '%s' must be true, on an agent that writes", a.Name, a.Bounded))
	}
	for _, c := range a.Caps {
		if !e.m.Capabilities.Has(c) {
			add("manifest", fmt.Sprintf("%s: capability '%s' undefined", a.Name, c))
		}
	}
}

var positiveInt = lazyregexp.New(`^[1-9]\d*$`)

// Commands is the subcommands the jhon binary dispatches; internal/entry/cli sets
// it, since it registers them.
var Commands func() []string

// jhonCommands reports a `jhon <subcommand>` named in prose (backticked, or
// at the start of a line in a fenced block) that jhon does not dispatch.
func (e *engine) jhonCommands(text *manifest.Map[string], add func(string, int, string, string)) {
	known := map[string]bool{}
	if Commands != nil {
		for _, name := range Commands() {
			known[name] = true
		}
	}
	if len(known) == 0 {
		add(filepath.Join(e.root, "engine/internal/entry/cli"), 0, "jhon-command", "no command table found")
	}
	for _, file := range text.Keys() {
		src, _ := text.Get(file)
		fenced := false
		for i, line := range lines(src) {
			if fence.MatchString(line) {
				fenced = !fenced
				continue
			}
			var subs []string
			for _, m := range namedJhon.FindAllStringSubmatch(line, -1) {
				subs = append(subs, m[1])
			}
			if fenced {
				if m := runJhon.FindStringSubmatch(line); m != nil {
					subs = append(subs, m[1])
				}
			}
			for _, sub := range subs {
				if len(known) > 0 && !known[sub] {
					add(file, i+1, "jhon-command", fmt.Sprintf("'jhon %s' is not a subcommand jhon dispatches", sub))
				}
			}
		}
	}
}

// delegationRegionProblems is why text has no single delegation region: each
// marker exactly once, the begin before the end.
func delegationRegionProblems(text string) []string {
	var out []string
	for _, m := range []string{delegationBegin, delegationEnd} {
		if n := strings.Count(text, m); n != 1 {
			out = append(out, fmt.Sprintf("%s appears %d times, want 1", m, n))
		}
	}
	if out == nil && strings.Index(text, delegationEnd) < strings.Index(text, delegationBegin) {
		out = append(out, delegationEnd+" comes before "+delegationBegin)
	}
	return out
}
