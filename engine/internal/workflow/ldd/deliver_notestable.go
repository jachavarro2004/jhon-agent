package ldd

import (
	"errors"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// A repository with no project with tests (T316, the owner's rule of L222,
// "Entregar con una nota"): its full run has nothing to run, so the full
// run a refusal named could never clear it. A complete full run whose
// record says discovery found no project with tests here
// (no_testable_project: discover.Runnable is empty, so no test command, no
// code check, no project unknown), and that the change's base, read the
// same way when the run ran, had none either, is the tested tree, with
// NoTestableProject's note. The base is the one baseOf names now, from a
// real default branch (not HEAD itself): a change that removes tests, their
// command or their project (a manifest, a test folder, an override of the
// LDD config) leaves the base with one, and is refused. Any other run of
// nothing keeps its refusal; one whose record says why names the fix.

// baseIsHead is why a run reads no base where baseOf answers HEAD itself.
const baseIsHead = "the change's base is HEAD itself: no default branch (origin/HEAD, origin/main, origin/master, main or master) differs from it"

// NoTestableAt is what a full run with no project with tests in root
// records: exempt, its structurally_exempt projects, and the change's base
// (baseOf, from a real default branch) with its tree's projects with
// something to run (discover.Runnable of discover.ProjectsAtCommit), or
// why the base was not read.
func NoTestableAt(root string, exempt []string) *execution.NoTestable {
	n := &execution.NoTestable{Exempt: exempt}
	base, label, ok := baseOf(root, nil)
	switch {
	case !ok:
		n.BaseUnread = "HEAD is not a commit"
	case label == "HEAD":
		n.BaseUnread = baseIsHead
	default:
		if r, err := projectsAtCommit(root, base); err != nil {
			n.BaseUnread = err.Error()
			var link *discover.LinkError
			if errors.As(err, &link) {
				n.BaseLink = link.Path
			}
		} else {
			n.Base, n.AtBase = base, discover.Runnable(r)
		}
	}
	return n
}

// SparseHides is why a full run in a sparse checkout that finds no project
// with tests in what the checkout shows records no such finding: what a
// sparse checkout shows is no evidence of what its commit holds, so HEAD's
// committed tree, read as the base is (discover.ProjectsAtCommit), has to
// have nothing to run either. A git read that fails is incomplete evidence:
// only git's plain negative answer (gitReads.result's code 1) reads as an
// ordinary checkout. "" when the checkout is not sparse, or HEAD has nothing
// to run.
func SparseHides(root string) string { return gitReads{}.sparseHides(root) }

func (g gitReads) sparseHides(root string) string {
	const after = ": `jhon deliver check` does not take this run as the tested tree; run the full run in a checkout that holds every file"
	switch c := g.result(root, "config", "--bool", "core.sparseCheckout"); {
	case c.code == 1, c.code == 0 && strings.TrimSpace(c.out) == "false":
		return ""
	case c.code != 0 || strings.TrimSpace(c.out) != "true":
		return "git could not say whether this checkout is sparse (core.sparseCheckout), so what it shows is no evidence that HEAD has no tests" + after
	}
	r, err := projectsAtCommit(root, "HEAD")
	if err != nil {
		return "this checkout is sparse, and HEAD's committed tree was not read (" + shown(err.Error()) + "), so the files the checkout hides could hold tests" + after
	}
	if at := discover.Runnable(r); len(at) > 0 {
		return "this checkout is sparse, and HEAD's committed tree has " + shownList(at) + " with tests, a code check, or tests with no certain command, which the checkout hides" + after
	}
	return ""
}

// projectsAtCommit is discover.ProjectsAtCommit, a variable so a test gives
// its answers.
var projectsAtCommit = discover.ProjectsAtCommit

// lddConfigShown is root's LDD config as a message names it: relative to
// root, through typed.Word.
func lddConfigShown(root string) string {
	rel, err := filepath.Rel(root, project.LddConfigFile(root))
	if err != nil {
		rel = project.LddConfigFile(root)
	}
	return typed.Word(filepath.ToSlash(rel))
}

// commandPlaceholder stands in the lines the fix names for the command
// that runs the repository's tests.
const commandPlaceholder = "<the command that runs them>"

// declareTests is how a repository with no project with tests gets tests
// Jhon runs (T316, the owner's rule, L222; A1 of the second round): what
// works for it, as lines to add. test_command_override applies only to a
// project discovery finds that is not structurally_exempt
// (ResolveProjects: override_undiscovered, override_exempt), so with no
// project it names a root package.json whose scripts.test the full run
// runs as `npm test`; for an exempt project with a package.json, that
// script; for any other, its tests under tests/ (which makes it unknown)
// and its override line.
func declareTests(root string, exempt []string) string {
	if len(exempt) == 0 {
		var markers []string
		for _, m := range discover.Markers {
			markers = append(markers, m.File)
		}
		return "Jhon finds a project by its " + strings.Join(markers[:len(markers)-1], ", ") + " or " + markers[len(markers)-1] +
			", and test_command_override applies only to a project it finds: to have Jhon run this repository's tests, add a package.json at its root holding `{\"private\": true, \"scripts\": {\"test\": \"" + commandPlaceholder + "\"}}`, which the full run runs as `npm test`"
	}
	are := " is"
	if len(exempt) > 1 {
		are = " are"
	}
	var fixes []string
	for _, p := range exempt {
		tests := "add its tests under " + typed.Word(path.Join(p, "tests")+"/") + " and, under test_command_override in " + lddConfigShown(root)
		var fix string
		if !typed.Typable(p) {
			fix = typed.Untypable(p)
		} else if project.Exists(filepath.Join(root, filepath.FromSlash(p), "package.json")) {
			fix = "add `\"scripts\": {\"test\": \"" + commandPlaceholder + "\"}` to " + typed.Word(path.Join(p, "package.json"))
		} else if key, ok := overrideKey(p); ok {
			fix = tests + ", the line `  " + key + ": \"" + commandPlaceholder + "\"`"
		} else {
			fix = tests + ", a line for it: its path holds a quote of each kind, or a backslash and a quote, which no key of that file reads as written, so no line to copy is given: name it by hand"
		}
		if len(exempt) > 1 {
			fix = shown(p) + ": " + fix
		}
		fixes = append(fixes, fix)
	}
	return shownList(exempt) + are + " structurally_exempt (no test command, no test configuration, no test or source file), for which test_command_override is ignored: to have Jhon run tests there, " + strings.Join(fixes, "; ")
}

// shown is a project's path as a note names it in words (T316, A5 of the
// second look): as it is when typed.Typable, else escaped as
// typed.Untypable escapes it, so no control or format character of a path
// reaches the terminal.
func shown(p string) string {
	if typed.Typable(p) {
		return p
	}
	return strings.ReplaceAll(strconv.QuoteToASCII(p), "`", `\x60`)
}

// shownList is paths, each shown, joined by ", ".
func shownList(paths []string) string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = shown(p)
	}
	return strings.Join(out, ", ")
}

// bareKey is a key the LDD config's reader (discover.ConfigMap) and YAML
// both read bare as itself; yamlWords are the words YAML (1.1 or 1.2)
// reads bare as no string.
var (
	bareKey   = regexp.MustCompile(`^[A-Za-z_.][A-Za-z0-9_./-]*$`)
	yamlWords = []string{"y", "yes", "n", "no", "true", "false", "on", "off", "null"}
)

// overrideKey is project path p as a key of test_command_override, written
// so that both YAML and the config's own reader (discover.ConfigMap, which
// takes a quoted key literally) read it as p (T316, A4 of the second look):
// bare when bareKey and no YAML word; else single-quoted when it holds no
// `'` (YAML reads a single-quoted scalar literally but for `”`); else
// double-quoted when it holds neither `"` nor `\` (YAML's only escapes there).
// ok is false when no form is read as p by both, and for a path typed
// refuses (a control or format character).
func overrideKey(p string) (string, bool) {
	switch {
	case p == "" || !typed.Typable(p):
		return "", false
	case bareKey.MatchString(p) && !slices.Contains(yamlWords, strings.ToLower(p)):
		return p, true
	case !strings.Contains(p, "'"):
		return "'" + p + "'", true
	case !strings.ContainsAny(p, `"\`):
		return `"` + p + `"`, true
	}
	return "", false
}

// NoTestableProject is the note of a tested tree whose last run, a full
// one, found no project with tests here nor at the change's base (T316):
// deliver check's, a slice commit's and the merge's, with the fix that
// works for the repository at hand (declareTests).
func NoTestableProject(root string, n *execution.NoTestable) string {
	if len(n.Exempt) == 0 {
		return "the last test run (the full run) found no project here, nor one with tests at the change's base, so there was nothing to run; " + declareTests(root, nil)
	}
	return "the last test run (the full run) found no project with tests here, nor at the change's base, so there was nothing to run; " + declareTests(root, n.Exempt)
}

// NoTestableSaid is the note a full run that found no project with tests
// here says with its record (T316): whether delivery takes it, and why not.
func NoTestableSaid(root string, n *execution.NoTestable) string {
	switch {
	case n.BaseLink != "":
		return "no project with tests was found here, but the change's base holds the link " + shown(n.BaseLink) +
			", which Jhon never follows and whose presence could change what discovery finds there, so `jhon deliver check` does not take this run as the tested tree, the same at every run: " +
			declareTests(root, n.Exempt) + "; or replace the link in the default branch with the file or folder it names"
	case n.Base == "":
		return "no project with tests was found here, but the change's base was not read the same way (" + shown(n.BaseUnread) + "), so `jhon deliver check` does not take this run as the tested tree"
	case len(n.AtBase) > 0:
		return "no project with tests was found here, but the change's base has " + shownList(n.AtBase) + " with tests, a code check, or tests with no certain command: the change removes them or what runs them, so `jhon deliver check` does not take this run as the tested tree"
	}
	return "no project with tests was found here, nor at the change's base: `jhon deliver check` takes this run as the tested tree, with a note; " + declareTests(root, n.Exempt)
}

// noTestable is whether run is a complete full run of nothing whose record
// says it found no project with tests here, and that the change's base,
// the one baseOf names now from a real default branch, had none either
// (T316). why is, for a run whose record says one of those and is not
// taken, the reason's words after "the last test run did not pass", with
// full the run that clears it; "" for any other run.
func noTestable(root string, run *execution.LastRun, full string) (ok bool, why string) {
	if run == nil || !run.Empty() || run.Unit || run.AffectedFrom != "" || run.Scope != execution.Full {
		return false, ""
	}
	if len(run.Unknown) > 0 {
		return false, ": it ran no project, since discovery marks " + shownList(run.Unknown) +
			" unknown (tests may exist, but no test command is certain; `jhon status` says why): declare the command under test_command_override in " +
			lddConfigShown(root) + ", then run " + full + " (the full run) and `jhon deliver check`"
	}
	n := run.NoTestable
	if n == nil {
		return false, ""
	}
	const found = ": it ran no project and found none with tests here"
	base, label, ok := baseOf(root, nil)
	switch {
	case !ok || label == "HEAD":
		return false, found + ", but " + baseIsHead + ", so it cannot show the base had none either: deliver the change from a branch of its own off the default branch, then run " + full + " (the full run)"
	case n.BaseLink != "":
		// A link fails the same way at every read: the ways out are the
		// tests declared, or the link replaced (the third look's A1).
		return false, found + ", but the change's base holds the link " + shown(n.BaseLink) +
			", which Jhon never follows and whose presence could change what discovery finds there, so no reading shows the base had no tests either, the same at every run: " +
			declareTests(root, n.Exempt) + "; or replace the link in the default branch with the file or folder it names, then run " + full +
			" (the full run); if neither fits, tell the owner, who decides"
	case n.Base == "":
		return false, found + ", but the change's base was not read the same way (" + shown(n.BaseUnread) + "): run " + full + " (the full run) again; if it is not read again, tell the owner, who decides"
	case n.Base != base:
		return false, found + ", measured at the change's base " + short(n.Base) + ", and the change's base is now " + short(base) + ": run " + full + " (the full run) again, then `jhon deliver check`"
	case len(n.AtBase) > 0:
		return false, found + ", but the change's base has " + shownList(n.AtBase) +
			" with tests, a code check, or tests with no certain command: the change removes them or what runs them, which no run here tests; restore them and run " +
			full + " (the full run), or, if the change means to remove them, tell the owner, who decides"
	}
	return true, ""
}

// nothingToTest is whether run is a run of nothing delivery takes as the
// tested tree, and the note it is said with: one that selected nothing
// from the change's base (selectedNothing, NothingSelected), or a full one
// that found no project with tests here nor at the base (noTestable,
// NoTestableProject).
func nothingToTest(root string, run *execution.LastRun) (bool, string) {
	if selectedNothing(root, run) {
		return true, NothingSelected
	}
	if ok, _ := noTestable(root, run, ""); ok {
		return true, NoTestableProject(root, run.NoTestable)
	}
	return false, ""
}
