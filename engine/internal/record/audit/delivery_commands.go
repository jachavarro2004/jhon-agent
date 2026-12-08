package audit

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// DeliveryCommand is the delivery a command line performs besides a merge:
// `push` for a `git push` (not `--dry-run`) into the default branch, named
// by its refspec or, with none, after a `git checkout` or `git switch` to it
// earlier in the line, and for `jhon publish` (a change branch's push is
// review, not delivery: the owner's decision, docket AY B6); `deploy` for
// `cdk deploy`, `terraform apply`, `tofu apply`, `aws ecs update-service`, `aws lambda
// update-function-code`, a program whose name holds `deploy`,
// `serverless`/`sls`/`fly`/`flyctl deploy`, `kubectl apply|rollout|set`,
// `helm upgrade|install`, `gh workflow run` of a deploy workflow, and
// `docker push`; `release` for `gh release create` and a package publish.
// "" otherwise.
func DeliveryCommand(command string) string {
	onDefault := false
	for _, x := range codeless(plain(command)) {
		if x.Program == "git" && (x.Sub == "checkout" || x.Sub == "switch") {
			onDefault = slices.ContainsFunc(x.Args, func(a string) bool { return slices.Contains(defaultBranches, a) })
		}
		ws := append([]string{x.Program}, x.Args...)
		hasAll := func(w ...string) bool {
			for _, v := range w {
				if !slices.Contains(ws, v) {
					return false
				}
			}
			return true
		}
		arg := func(i int) string { a, _ := at(x.Args, i); return a }
		switch {
		case x.Program == "git" && x.Sub == "push" && !slices.ContainsFunc(x.Args, func(a string) bool { return a == "--dry-run" || a == "-n" }):
			if pushesDefault(x, onDefault) {
				return "push"
			}
		case x.Program == "jhon" && x.Sub == "publish":
			return "push"
		case infraDeploy(x):
			return "deploy"
		case x.Program == "aws" && (hasAll("ecs", "update-service") || hasAll("lambda", "update-function-code")):
			return "deploy"
		// A word with a glob in it is a pattern (a `case` branch the splitter
		// reads as a pipeline), never a program.
		case deployName.MatchString(baseName(x.Program)) && !strings.ContainsAny(x.Program, "*?["):
			return "deploy"
		case slices.Contains(deployFlows, x.Program) && arg(0) == "deploy":
			return "deploy"
		case x.Program == "kubectl" && slices.Contains([]string{"apply", "rollout", "set"}, x.Sub):
			return "deploy"
		case x.Program == "helm" && (x.Sub == "upgrade" || x.Sub == "install"):
			return "deploy"
		case x.Program == "docker" && x.Sub == "push":
			return "deploy"
		case x.Program == "gh" && arg(0) == "workflow" && arg(1) == "run" && len(x.Args) > 2 && slices.ContainsFunc(x.Args[2:], deployName.MatchString):
			return "deploy"
		case (x.Program == "gh" && arg(0) == "release" && arg(1) == "create") || (slices.Contains([]string{"npm", "pnpm", "yarn", "cargo"}, x.Program) && x.Sub == "publish"):
			return "release"
		}
	}
	return ""
}

// testRun is a test run of a change, read from a `jhon executions run`
// result, the change's execution record, or a direct test command.
type testRun struct {
	change, at string
	// passed is nil when the output is not in the transcript: redirected to a file, or unreadable.
	passed       *bool
	commit, tree string
	statuses     []string
	// durationMs is from the call to its result; nil for a run started in the background.
	durationMs *float64
	source     string
	// why a run that did not pass did not: its tests, or its tree (RunVerdict).
	why string
	// direct is, for a direct test command (directTest) with no recorded tree, the transcript it ran in.
	direct string
	// next is, for a record that failed only for starting uncommitted, the
	// commit that then committed the tree it tested (committedAs), and
	// nextTree that tree; "" when none did.
	next, nextTree string
}

// asNext is r as the passing run of the commit that committed the tree it
// tested, when one did; else r.
func (r testRun) asNext() testRun {
	if r.next == "" {
		return r
	}
	passed := true
	r.passed, r.why, r.commit, r.tree = &passed, "", r.next, r.nextTree
	return r
}

// readyCheck is a ready delivery check of a change, read from a `jhon
// deliver check` result or the change's delivery.json: HEAD's commit and
// tree when it ran, and the tree it found tested ("" when not shown).
// risked: the check read the change's risk tier.
type readyCheck struct {
	change, at, action string
	artifact           *string
	source             string
	commit, tree       string
	testedTree         string
	risked             bool
}

// riskRead is a `jhon risk` result, attributed to the change its transcript works on.
type riskRead struct{ change, at, tier, source string }

var jhonFlagValue = lazyregexp.New(`^--(?:affected|timeout|root|action|artifact)$`)

// jhonOperand is the <change> operand of a `jhon <sub> <verb>` invocation
// in command, or ""; a `--dry-run` runs nothing and is none.
func jhonOperand(command, sub, verb string) string {
	for _, x := range codeless(plain(command)) {
		if x.Program != "jhon" || x.Sub != sub {
			continue
		}
		rest := x.Args[indexOf(x.Args, sub)+1:]
		if len(rest) == 0 || rest[0] != verb || slices.Contains(rest, "--dry-run") {
			continue
		}
		all := rest[1:]
		k := slices.IndexFunc(all, func(a string) bool { return !strings.HasPrefix(a, "-") })
		for k > 0 && jhonFlagValue.MatchString(all[k-1]) {
			k = indexAfter(all, k+1, func(a string) bool { return !strings.HasPrefix(a, "-") })
		}
		if k >= 0 && all[k] != "" {
			return all[k]
		}
	}
	return ""
}

// jhonRisk is whether command runs `jhon risk`.
func jhonRisk(command string) bool {
	return slices.ContainsFunc(codeless(plain(command)), func(x Invocation) bool {
		return x.Program == "jhon" && x.Sub == "risk"
	})
}

var riskLine = lazyregexp.New(`(?m)` + jscompat.LineStart + `risk:` + space + `*(passive|medium|high)\b`)

// riskTier is the tier a `jhon risk` output reports, as JSON or as its `risk: <tier>` line; "" when none.
func riskTier(text string) string {
	if t, ok := strProp(jsonObject(text), "tier"); ok {
		return t
	}
	if m := riskLine.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

var (
	pythonProgram = lazyregexp.New(`^python[\d.]*$`)
	pytestRunner  = lazyregexp.New(`^(?:pytest|py\.test)$`)
)

// DirectTest is whether a command line runs a project's tests directly,
// with a common runner: `npm|pnpm|yarn|bun test` (or `run test`), `pytest`,
// `python -m pytest`, `uv|poetry|pipenv|hatch run pytest`, `go test`,
// `cargo test`, `deno test`, or `node --test`. The project's own discovered
// command is not read here: discovery runs git, and the audit runs nothing.
func DirectTest(command string) bool {
	for _, x := range codeless(plain(command)) {
		a := x.Args
		after := func(w string) string { s, _ := at(a, indexOf(a, w)+1); return s }
		arg := func(i int) string { s, _ := at(a, i); return s }
		switch {
		case slices.Contains([]string{"npm", "pnpm", "yarn", "bun"}, x.Program) && (x.Sub == "test" || (x.Sub == "run" && after("run") == "test")):
			return true
		case x.Program == "pytest" || x.Program == "py.test":
			return true
		case pythonProgram.MatchString(x.Program) && arg(0) == "-m" && arg(1) == "pytest":
			return true
		case slices.Contains([]string{"uv", "poetry", "pipenv", "hatch"}, x.Program) && x.Sub == "run" && pytestRunner.MatchString(after("run")):
			return true
		case slices.Contains([]string{"go", "cargo", "deno"}, x.Program) && x.Sub == "test":
			return true
		case x.Program == "node" && slices.Contains(a, "--test"):
			return true
		}
	}
	return false
}

// statusOperand is the <change> operand of a `jhon status <change>` invocation in command, or "".
func statusOperand(command string) string {
	for _, x := range codeless(plain(command)) {
		if x.Program != "jhon" || x.Sub != "status" {
			continue
		}
		rest := x.Args[indexOf(x.Args, "status")+1:]
		k := slices.IndexFunc(rest, func(a string) bool { return !strings.HasPrefix(a, "-") })
		for k > 0 && rest[k-1] == "--root" {
			k = indexAfter(rest, k+1, func(a string) bool { return !strings.HasPrefix(a, "-") })
		}
		if k >= 0 && rest[k] != "" {
			return rest[k]
		}
	}
	return ""
}

// namedBy is the change one tool call names: a `jhon status|deliver
// check|executions run <change>` command, or the one
// `openspec/changes/<change>` path its input touches (the archive aside); a
// delegation is attributed by its own launch (changeOf), never here. ""
// when it names none.
func namedBy(u ToolUse) string {
	if u.Name == "Agent" || u.Name == "Task" {
		return ""
	}
	if c, ok := strProp(u.Input, "command"); ok && u.Name == "Bash" {
		for _, named := range []string{jhonOperand(c, "executions", "run"), jhonOperand(c, "deliver", "check"), statusOperand(c)} {
			if named != "" {
				return named
			}
		}
	}
	if paths := changesNamed(jscompat.StringifyValueCompact(withoutBodies(u.Input))); len(paths) == 1 {
		return paths[0]
	}
	return ""
}

// bodyKeys are the tool inputs that carry a file's text, not a path the call
// works on: what it writes or replaces. A path in a test fixture there
// names no change the session works on.
var bodyKeys = []string{"content", "old_string", "new_string", "edits", "oldText", "newText"}

// withoutBodies is a tool's input without the text it writes: the body keys
// dropped, and a command's heredocs emptied, so only paths and commands name
// a change.
func withoutBodies(input any) any {
	o, ok := input.(*jscompat.Object)
	if !ok {
		return input
	}
	c := o.Clone()
	for _, k := range bodyKeys {
		c.Delete(k)
	}
	if cmd, ok := strProp(c, "command"); ok {
		c.Set("command", WithoutHeredocs(cmd))
	}
	return c
}
