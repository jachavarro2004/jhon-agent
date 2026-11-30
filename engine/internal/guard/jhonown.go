package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
// (jhon, by any path), a shell's `jhon …`, or `go run` of a package path
// ending in cmd/jhon (`./engine/cmd/jhon`, a module path, `@version`).
func jhonCLI(name string, args []string) ([]string, bool) {
	switch {
	case name == "jhon":
		return args, true
	case sh.Shells[name]:
		if s := slices.IndexFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") }); s >= 0 && filepath.Base(args[s]) == "jhon" {
			return args[s+1:], true
		}
	case name == "go" && at(args, 0) == "run":
		for i := 1; i < len(args); i++ {
			pkg, _, _ := strings.Cut(args[i], "@")
			if strings.HasSuffix(strings.TrimSuffix(pkg, "/"), "cmd/jhon") {
				return args[i+1:], true
			}
		}
	}
	return nil, false
}

// jhonOwnFindings are the findings of jhon's own arguments a (jhonCLI) that
// change Jhon, with env the line's assignments for the program.
func jhonOwnFindings(a []string, env map[string]string, ctx *Ctx, vars map[string]string, st *State) []Finding {
	help := slices.ContainsFunc(a, func(w string) bool { return w == "-h" || w == "--help" })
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
	switch {
	case help:
	case sub == "settings" && (writesSettings(next) || unreadWord(next)), unreadWord(sub) && writesSettings(at(a, 1)):
		if target, scratch := settingsTarget(env, ctx, vars, st); !scratch {
			f := deny("jhon settings "+next, strings.ReplaceAll(settingsAct, "%s", target))
			line := "jhon settings " + strings.Join(rest, " ")
			if unreadWord(sub) || unreadWord(next) {
				line = "jhon settings set <key> <value>"
			}
			f.Alt = "the owner runs `" + line + "` himself (`!` in Claude Code, his own terminal in pi); to try a value, point the line at a scratch file: `JHON_SETTINGS=$TMPDIR/s.toml " + line + "`"
			out = append(out, f)
		}
	case sub == "release" && next == "install":
		out = append(out, installFinding("release install", "the owner runs `jhon "+strings.Join(a, " ")+"` himself"))
	case sub == "setup" && runsWith(a[1:], nil):
		out = append(out, installFinding("setup", "the owner runs `jhon setup` himself"))
	case sub == "update" && runsWith(a[1:], []string{"--check", "--json", "--rollback"}):
		if slices.Contains(a, "--rollback") {
			out = append(out, installFinding("update --rollback", "the owner runs `jhon update --rollback` himself"))
		} else if !slices.Contains(a, "--check") {
			out = append(out, installFinding("update", "the owner runs `jhon update` himself; `jhon update --check` reads what is new"))
		}
	}
	// U7: a path jhon writes because the line names it.
	if r, ok := env["JHON_EXECUTIONS_REPORT"]; ok && r != "" && sub == "executions" {
		out = append(out, judgeWrite(r, "JHON_EXECUTIONS_REPORT="+r+" jhon executions", ctx, vars, st)...)
	}
	if sub == "palette" && at(a, 1) == "--write-pi" && at(a, 2) != "" {
		out = append(out, judgeWrite(strings.TrimSuffix(a[2], "/")+"/themes/rose-ink.json", "jhon palette --write-pi "+a[2], ctx, vars, st)...)
	}
	if sub == "release" && next == "pack" {
		for i := 2; i+1 < len(a); i++ {
			if a[i] == "--out" {
				out = append(out, judgeWrite(strings.TrimSuffix(a[i+1], "/")+"/jhon-release.tar.gz", "jhon release pack --out "+a[i+1], ctx, vars, st)...)
			}
		}
	}
	return out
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
	f.Alt = fix + " (`!` in Claude Code, his own terminal in pi)"
	return f
}

// settingsTarget is the settings file a `jhon settings` write of the line
// writes, as written for the refusal, and whether it is scratch: a path
// the guard resolves, outside Jhon's own folders (ownFolders), inside the
// session's project or worktrees, a temporary root ($TMPDIR, /tmp,
// /var/tmp) or ~/.cache. A file the guard cannot resolve is the owner's.
func settingsTarget(env map[string]string, ctx *Ctx, vars map[string]string, st *State) (string, bool) {
	get := func(k string) (string, bool) {
		if v, ok := env[k]; ok {
			return v, true
		}
		return os.LookupEnv(k)
	}
	w := ""
	if v, ok := get("JHON_SETTINGS"); ok && v != "" {
		w = v
	} else if v, _ := get("XDG_CONFIG_HOME"); filepath.IsAbs(v) {
		w = filepath.Join(v, "jhon", "settings.toml")
	} else {
		home, ok := env["HOME"]
		if !ok {
			home = ctx.Home
		}
		w = filepath.Join(home, ".config", "jhon", "settings.toml")
	}
	abs := pathOf(w, st.Dir, ctx, vars)
	if abs == "" {
		return w, false
	}
	abs = followLinks(abs, st)
	real := project.Realish(abs)
	for _, f := range ownFolders(ctx.Home) {
		if project.Within(abs, f) || project.Within(real, f) || project.Within(real, project.Realish(f)) {
			return abs, false
		}
	}
	areas := slices.Concat(ctx.Roots, ctx.Worktrees, ctx.Tmp, []string{"/tmp", "/var/tmp", filepath.Join(ctx.Home, ".cache")})
	if slices.ContainsFunc(areas, func(r string) bool {
		return r != "" && (project.Within(abs, r) || project.Within(real, project.Realish(r)))
	}) {
		return abs, true
	}
	return abs, false
}

// ownFolders are Jhon's own folders and the runtimes' (jhonFolders) as the
// hook's environment places them, without the file its own JHON_SETTINGS
// names, which a test of Jhon's own points at scratch.
func ownFolders(home string) []string {
	settings := os.Getenv("JHON_SETTINGS")
	return slices.DeleteFunc(jhonFolders(home), func(f string) bool { return settings != "" && f == filepath.Clean(settings) })
}

// syncTree is the tree `jhon sync` builds Jhon from, as its ask names it:
// the line's JHON_SOURCE, else the hook's, else the checkout the install
// record names (session.InstallPath; read, never migrated).
func syncTree(env map[string]string) string {
	v, ok := env["JHON_SOURCE"]
	if !ok {
		v, ok = os.LookupEnv("JHON_SOURCE")
	}
	if ok && v != "" {
		if unreadWord(v) {
			return "a tree the guard cannot read (JHON_SOURCE=" + v + ")"
		}
		return v
	}
	if b, err := os.ReadFile(session.InstallPath(project.Home())); err == nil {
		var r struct {
			Source string `json:"source"`
		}
		if json.Unmarshal(b, &r) == nil && r.Source != "" {
			return r.Source + ", the checkout it last installed from"
		}
	}
	return "the checkout jhon runs from, or the one it last installed from (none is recorded here)"
}
