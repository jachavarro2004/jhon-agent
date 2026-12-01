package guard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/sh"
)

// Jhon's own commands as the writes they make (T293 U1 and U7, S10;
// odd/tasks/t293-design.md Classes 1, 4 and 6; the owner's answers L107).
// The jhon CLI by any spelling the guard reads (its name, a path to it, a
// shell's `jhon …`, `go run …/cmd/jhon`, and what env, sh -c or `jhon
// sandbox run --` run, which reach here as their own program):
//
//   - `jhon settings set|reset|migrate` writes the settings file the line
//     resolves (its JHON_SETTINGS, else XDG_CONFIG_HOME's, else HOME's, as
//     settings.Path reads them, the line's own values first, then the
//     hook's): refused in every mode for every caller unless that file is
//     scratch (settingsScratch); a word jhon reads in the subcommand's place
//     the shell may rewrite is read on the strict side;
//   - `jhon release install`, `jhon update` (an install, `--json` alone
//     included, and `--rollback`) and `jhon setup` replace or change the
//     Jhon whose guards judge the agent: refused; `--check` and the helps
//     read;
//   - the path a variable or an option names for jhon to write
//     (JHON_EXECUTIONS_REPORT, `palette --write-pi <dir>`, `release pack
//     --out <dir>`) is judged as a shell write there is (judgeWrite): Jhon's
//     own folders refuse, the sandbox bounds the rest.
//
// `jhon sync` keeps its ask (judgeApproveHooks), which names the tree it
// builds from; the profiles stay the owner's choice of models (Q3).

const (
	settingsAct = "the settings are the owner's: this line writes his real settings file (%s), which no agent changes in any mode"
	installAct  = "Jhon's install is the owner's: `jhon %s` replaces or changes the Jhon whose guards judge the agent, which no agent does in any mode"
)

// jhonCLI is the jhon CLI's own arguments when p's argv runs it: its name
// (jhon, by any path), a shell's `jhon …`, or, with goRun, `go run` of a
// package path ending in cmd/jhon (`./engine/cmd/jhon`, a module path,
// `@version`), which only the settings and install rules read (B7).
func jhonCLI(name string, args []string) (jargs []string, ok, goRun bool) {
	switch {
	case name == "jhon":
		return args, true, false
	case sh.Shells[name]:
		if s := slices.IndexFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") }); s >= 0 && filepath.Base(args[s]) == "jhon" {
			return args[s+1:], true, false
		}
	case name == "go" && at(args, 0) == "run":
		for i := 1; i < len(args); i++ {
			pkg, _, _ := strings.Cut(args[i], "@")
			if strings.HasSuffix(strings.TrimSuffix(pkg, "/"), "cmd/jhon") {
				return args[i+1:], true, true
			}
		}
	}
	return nil, false, false
}

// jhonOwnFindings are the findings of jhon's own arguments a (jhonCLI) that
// change Jhon, for p, the program that runs them, with env every value the
// line gives it (U7's writes judge each); goRun is a `go run …/cmd/jhon`,
// read for the settings and the install only (T293 B7: every other jhon
// rule keeps main's reading of it).
func jhonOwnFindings(p sh.Program, a []string, goRun bool, env map[string]string, ctx *Ctx, vars map[string]string, st *State) []Finding {
	if slices.ContainsFunc(a, func(w string) bool { return w == "-h" || w == "--help" }) {
		return nil
	}
	r := lineReach(p, ctx, vars)
	out := ownActs(a, r, ctx, vars, st)
	if goRun {
		return out
	}
	sub := at(a, 0)
	// `jhon sync` keeps its ask, which names the tree it builds from (B3).
	if sub == "sync" {
		out = append(out, ask("settings", seedHooksWhat+", and it builds and installs Jhon from "+syncTree(p, r, ctx, vars, st)))
	}
	// U7: a path jhon writes because the line names it; A4: the profiles
	// file and Go's caches a variable names.
	if v, ok := env["JHON_EXECUTIONS_REPORT"]; ok && v != "" && sub == "executions" {
		out = append(out, judgeWrite(v, "JHON_EXECUTIONS_REPORT="+v+" jhon executions", ctx, vars, st)...)
	}
	if v, ok := env["JHON_PROFILES"]; ok && v != "" && (sub == "profile" || sub == "start" || sub == "settings") {
		out = append(out, judgeWrite(v, "JHON_PROFILES="+v+" jhon "+sub, ctx, vars, st)...)
	}
	if v, ok := env["JHON_GO_CACHE"]; ok && v != "" && (sub == "sync" || sub == "release" || sub == "test" || sub == "update") {
		out = append(out, judgeWrite(strings.TrimSuffix(v, "/")+"/go-build", "JHON_GO_CACHE="+v+" jhon "+sub, ctx, vars, st)...)
	}
	if sub == "palette" && at(a, 1) == "--write-pi" && at(a, 2) != "" {
		out = append(out, judgeWrite(strings.TrimSuffix(a[2], "/")+"/themes/rose-ink.json", "jhon palette --write-pi "+a[2], ctx, vars, st)...)
	}
	if sub == "release" && at(a, 1) == "pack" {
		for i := 2; i+1 < len(a); i++ {
			if a[i] == "--out" {
				out = append(out, judgeWrite(strings.TrimSuffix(a[i+1], "/")+"/jhon-release.tar.gz", "jhon release pack --out "+a[i+1], ctx, vars, st)...)
			}
		}
	}
	return out
}

// ownActs are the refusals of a settings write or an install a names, read
// on the strict side: where the shell may rewrite a word in the subcommand's
// place (unreadWord), the command may be any subcommand with the words after
// it, or start after it (B2, as strictRest reads T295's words).
func ownActs(a []string, r reach, ctx *Ctx, vars map[string]string, st *State) []Finding {
	sub := at(a, 0)
	var rest []string
	for _, w := range a[min(1, len(a)):] {
		if w != "--json" {
			rest = append(rest, w)
		}
	}
	next := at(rest, 0)
	writesSettings := func(w string) bool { return w == "set" || w == "reset" || w == "migrate" }
	var out []Finding
	settings := func(line string) {
		if target, scratch := settingsTarget(r, ctx, vars, st); !scratch {
			f := deny("jhon settings "+next, strings.ReplaceAll(settingsAct, "%s", target))
			f.Alt = "the owner runs `" + line + "` himself (`!` in Claude Code, his own terminal in pi); to try a value, point the jhon command itself at a scratch file: `JHON_SETTINGS=$TMPDIR/s.toml " + line + "`"
			out = append(out, f)
		}
	}
	install := func(act, fix string) {
		if !installScratch(r, ctx, vars, st) {
			out = append(out, installFinding(act, fix))
		}
	}
	update := func(args []string) {
		if !runsWith(args, []string{"--check", "--json", "--rollback"}) {
			return
		}
		if slices.Contains(args, "--rollback") {
			install("update --rollback", "the owner runs `jhon update --rollback` himself")
		} else if !slices.Contains(args, "--check") {
			install("update", "the owner runs `jhon update` himself; `jhon update --check` reads what is new")
		}
	}
	switch {
	case sub == "settings" && (writesSettings(next) || unreadWord(next)):
		line := "jhon settings " + strings.Join(rest, " ")
		if unreadWord(next) {
			line = "jhon settings set <key> <value>"
		}
		settings(line)
	case sub == "release" && (next == "install" || unreadWord(next)):
		install("release install", "the owner runs `jhon release install <artifact>` himself")
	case sub == "setup" && runsWith(a[1:], nil):
		install("setup", "the owner runs `jhon setup` himself")
	case sub == "update":
		update(a[1:])
	case unreadWord(sub):
		// sub may be any subcommand, taking the words after it…
		args := a[1:]
		switch {
		case writesSettings(at(args, 0)):
			settings("jhon settings set <key> <value>")
		case at(args, 0) == "install":
			install("release install", "the owner runs `jhon release install <artifact>` himself")
		case runsWith(args, nil):
			install("setup", "the owner runs `jhon setup` himself")
		default:
			update(args)
		}
		// …or none, the command starting after it.
		if len(a) > 1 {
			for _, f := range ownActs(a[1:], r, ctx, vars, st) {
				if !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// installScratch is whether an install lands under scratch: the line hands
// jhon a scratch HOME for certain (lineReach), and every other place an
// install, a setup or an update writes (the settings, the XDG folders, the
// runtimes' folders) is scratch or unset.
func installScratch(r reach, ctx *Ctx, vars map[string]string, st *State) bool {
	home, ok := r.vals["HOME"]
	if r.reset != "" || !ok {
		return false
	}
	if _, scratch := scratchPath(home, ctx, vars, st); !scratch {
		return false
	}
	for _, n := range []string{"JHON_SETTINGS", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR"} {
		v, set, known := r.get(n)
		if !known {
			return false
		}
		if set && v != "" {
			if _, scratch := scratchPath(v, ctx, vars, st); !scratch {
				return false
			}
		}
	}
	return true
}

// runsWith is whether a command whose arguments are args runs: each one of
// those it takes (opts), or a word the shell may rewrite into one; any
// other word is a usage error, and the command runs nothing.
func runsWith(args, opts []string) bool {
	return !slices.ContainsFunc(args, func(w string) bool { return !slices.Contains(opts, w) && !unreadWord(w) })
}

// installFinding is the refusal of an install act, with what the owner runs.
func installFinding(act, fix string) Finding {
	f := deny("jhon "+act, strings.ReplaceAll(installAct, "%s", act))
	f.Alt = fix + " (`!` in Claude Code, his own terminal in pi); to test an install, give the jhon command itself a scratch home: `HOME=$TMPDIR/h jhon " + act + "` (with any XDG_*_HOME, JHON_SETTINGS, CLAUDE_CONFIG_DIR or PI_CODING_AGENT_DIR the session sets pointed there too)"
	return f
}

// settingsTarget is the settings file a `jhon settings` write of the line
// writes, as written for the refusal, and whether it is scratch
// (scratchPath): the JHON_SETTINGS, else XDG_CONFIG_HOME's, else HOME's that
// reach jhon (lineReach: the line's for certain, else the hook's). A line
// that may clear jhon's environment writes the owner's own file.
func settingsTarget(r reach, ctx *Ctx, vars map[string]string, st *State) (string, bool) {
	if r.reset != "" {
		return "the owner's own, as `" + r.reset + "` may clear the environment jhon reads it from", false
	}
	unknown := func(n string) string {
		return "the owner's own, as the line may drop or replace " + n + " before jhon reads it"
	}
	w := ""
	if v, set, known := r.get("JHON_SETTINGS"); !known {
		return unknown("JHON_SETTINGS"), false
	} else if set && v != "" {
		w = v
	} else if v, _, known := r.get("XDG_CONFIG_HOME"); !known {
		return unknown("XDG_CONFIG_HOME"), false
	} else if filepath.IsAbs(v) {
		w = filepath.Join(v, "jhon", "settings.toml")
	} else if r.unknown["HOME"] {
		return unknown("HOME"), false
	} else {
		home, ok := r.vals["HOME"]
		if !ok {
			home = ctx.Home
		}
		w = filepath.Join(home, ".config", "jhon", "settings.toml")
	}
	return scratchPath(w, ctx, vars, st)
}

// ownFolders are Jhon's own folders and the runtimes' (jhonFolders) as the
// hook's environment places them, without the file its own JHON_SETTINGS
// names, which a test of Jhon's own points at scratch.
func ownFolders(home string) []string {
	settings := os.Getenv("JHON_SETTINGS")
	return slices.DeleteFunc(jhonFolders(home), func(f string) bool { return settings != "" && f == filepath.Clean(settings) })
}

// syncTree is the tree `jhon sync` builds Jhon from, as its ask names it, in
// release.roots' order (B3): JHON_ROOT, else the tree of the jhon program
// the line runs (release.Here of its path, or of the PATH entry that names
// it), when that tree is a checkout (it holds .git); else JHON_SOURCE; else
// the checkout the install record names; else ~/dev/jhon. Each is resolved
// through links against the line's own folder; one the guard cannot resolve
// is said so.
func syncTree(p sh.Program, r reach, ctx *Ctx, vars map[string]string, st *State) string {
	resolve := func(w string) (string, bool) {
		if unreadWord(w) {
			return w, false
		}
		abs := pathOf(w, st.Dir, ctx, vars)
		if abs == "" {
			return w, false
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return abs, false
		}
		return real, true
	}
	runtime := ""
	if v, ok, _ := r.get("JHON_ROOT"); ok && v != "" {
		runtime = v
	} else if prog := at(p.Argv, 0); strings.Contains(prog, "/") {
		if abs := pathOf(prog, st.Dir, ctx, vars); abs != "" {
			runtime = here(abs)
		}
	} else if found, err := exec.LookPath(prog); err == nil {
		runtime = here(found)
	}
	if runtime != "" {
		if tree, ok := resolve(runtime); ok && project.Exists(filepath.Join(tree, ".git")) {
			return tree
		} else if !ok && unreadWord(runtime) {
			return "a tree the guard cannot read (JHON_ROOT=" + runtime + ")"
		}
	}
	if v, ok, _ := r.get("JHON_SOURCE"); ok && v != "" {
		if unreadWord(v) {
			return "a tree the guard cannot read (JHON_SOURCE=" + v + ")"
		}
		if tree, ok := resolve(v); ok {
			return tree
		}
		return v + ", which the guard cannot resolve"
	}
	home, ok := r.vals["HOME"]
	if !ok {
		home = ctx.Home
	}
	// HOME may be the line's own (a folder of the project): never a FIFO
	// or a device read there (T301).
	if b, err := boundedfile.Read(session.InstallPath(home), 64<<10); err == nil {
		var rec struct {
			Source string `json:"source"`
		}
		if json.Unmarshal(b, &rec) == nil && rec.Source != "" && project.Exists(rec.Source) {
			if tree, ok := resolve(rec.Source); ok {
				return tree + ", the checkout it last installed from"
			}
		}
	}
	if !project.Exists(filepath.Join(home, "dev", "jhon")) && project.Exists(filepath.Join(home, ".agents", "jhon")) {
		return filepath.Join(home, ".agents", "jhon")
	}
	return filepath.Join(home, "dev", "jhon") + " (no checkout is recorded here)"
}

// here is release.Here: the links self is followed one at a time, then the
// parent of the folder that holds it, logically.
func here(self string) string {
	for range 40 {
		fi, err := os.Lstat(self)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(self)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(self), target)
		}
		self = target
	}
	return filepath.Join(filepath.Dir(self), "..")
}
