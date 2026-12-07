package guard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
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
//
// Jhon's own command package run through `go run` (T302, phase2-guards
// L161-L162, the owner's decision): `start --approve-hooks` gets the ask
// the command gets by its name; `sync` keeps its verdict (every go-run sync
// of the owner's is his release flow, 340 of 351 run by sub-agents) and is
// noted with the tree it builds and installs from.

const (
	settingsAct = "the settings are the owner's: this line writes his real settings file (%s), which no agent changes in any mode"
	installAct  = "Jhon's install is the owner's: `jhon %s` replaces or changes the Jhon whose guards judge the agent, which no agent does in any mode"
)

// goRunOf is how a `go run` reaches jhon. path: a word of it ends in
// cmd/jhon (`./engine/cmd/jhon`, a module path, `@version`), which only the
// settings and install rules read (T293 B7). own: the package go builds is
// Jhon's own command (goRunPackage), args the words it hands jhon, dir the
// folder go runs it in ("" when the guard cannot resolve it), which sync's
// note and --approve-hooks's ask read (T302). closed: the guard cannot place
// the package, and a word could be Jhon's command, so --approve-hooks is
// judged on args, the words from `start` on (T302 B3: fail closed).
type goRunOf struct {
	path, own, closed bool
	args              []string
	dir               string
}

func (g goRunOf) any() bool { return g.path || g.own || g.closed }

// jhonCLI is the jhon CLI's own arguments when p's argv runs it: its name
// (jhon, by any path), a shell's `jhon …`, or a `go run` (goRunOf), the
// folder it runs in being st's. go's own `-C <dir>` before `run` (`-C=`,
// `--C`, as cmd/go's handleChdirFlag reads it) moves that folder; T293's
// reading stays that of `go run` itself.
func jhonCLI(name string, args []string, ctx *Ctx, vars map[string]string, st *State) (jargs []string, ok bool, goRun goRunOf) {
	switch {
	case name == "jhon":
		return args, true, goRunOf{}
	case shellparse.Shells[name]:
		if s := slices.IndexFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") }); s >= 0 && filepath.Base(args[s]) == "jhon" {
			return args[s+1:], true, goRunOf{}
		}
	case name == "go":
		words, dir, lead := args, st.Dir, false
		switch a := at(args, 0); {
		case (a == "-C" || a == "--C") && len(args) > 1:
			words, dir, lead = args[2:], pathOf(args[1], dir, ctx, vars), true
		case strings.HasPrefix(a, "-C=") || strings.HasPrefix(a, "--C="):
			_, c, _ := strings.Cut(a, "=")
			words, dir, lead = args[1:], pathOf(c, dir, ctx, vars), true
		}
		if at(words, 0) != "run" {
			break
		}
		goRun = goRunPackage(words[1:], dir, ctx, vars)
		for i := 1; i < len(args) && !lead; i++ {
			pkg, _, _ := strings.Cut(args[i], "@")
			if strings.HasSuffix(strings.TrimSuffix(pkg, "/"), "cmd/jhon") {
				goRun.path = true
				return args[i+1:], true, goRun
			}
		}
		if goRun.own || goRun.closed {
			return goRun.args, true, goRun
		}
	}
	return nil, false, goRunOf{}
}

// goValueFlags are the flags of `go run` that take the next word as their
// value unless written with `=`, and goBoolFlags those that take none
// (src/cmd/go/internal/work/build.go AddBuildFlags and AddCoverFlags,
// base/flag.go, run/run.go's -exec; a Var whose value has IsBoolFlag is a
// boolean, as base/goflags.go reads it). gorun_test.go holds both to the
// installed toolchain's sources.
var (
	goValueFlags = set("C", "p", "covermode", "coverpkg", "asmflags", "buildmode", "compiler", "gccgoflags", "gcflags",
		"installsuffix", "ldflags", "mod", "modfile", "overlay", "pgo", "pkgdir", "tags", "toolexec", "exec",
		"debug-actiongraph", "debug-runtime-trace", "debug-trace")
	goBoolFlags = set("a", "n", "x", "v", "asan", "buildvcs", "cover", "json", "linkshared", "modcacherw", "msan", "race", "trimpath", "work")
)

// goRunPackage reads `go run`'s words as go does (T302): its build flags,
// -C's folder (from dir, the folder go runs in), `--` ending them, then the
// package: a path, a module path (`@version` too), or the .go files of one
// folder, whose arguments follow. own is whether that package is Jhon's
// command (jhonCommand). Where the guard cannot place the package (a flag go
// does not take, a word the shell rewrites, a `...` pattern), it fails
// closed (goRunUnplaced).
func goRunPackage(words []string, dir string, ctx *Ctx, vars map[string]string) goRunOf {
	modfile, place := "", -1
	for i := 0; i < len(words) && place < 0; i++ {
		w := words[i]
		switch {
		case w == "--":
			if i+1 >= len(words) {
				return goRunOf{}
			}
			place = i + 1
			continue
		case !strings.HasPrefix(w, "-") || w == "-":
			place = i
			continue
		}
		f, v, eq := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(w, "-"), "-"), "=")
		switch {
		case goValueFlags[f] && !eq:
			if i++; i >= len(words) {
				return goRunOf{}
			}
			v = words[i]
		case !goValueFlags[f] && !goBoolFlags[f]:
			return goRunUnplaced(words, dir, ctx, vars)
		}
		switch f {
		case "C":
			dir = pathOf(v, dir, ctx, vars)
		case "modfile":
			modfile = v
		}
	}
	if place < 0 {
		return goRunOf{}
	}
	w := words[place]
	if unreadWord(w) || strings.Contains(w, "...") {
		return goRunUnplaced(words, dir, ctx, vars)
	}
	pkg, last := w, place
	if strings.HasSuffix(w, ".go") {
		for last+1 < len(words) && strings.HasSuffix(words[last+1], ".go") {
			last++
		}
		if pkg = filepath.Dir(w); !strings.HasPrefix(pkg, "/") && !strings.HasPrefix(pkg, ".") {
			pkg = "./" + pkg
		}
	}
	if jhonCommand(pkg, dir, modfile, ctx, vars) {
		return goRunOf{own: true, args: words[last+1:], dir: dir}
	}
	return goRunOf{}
}

// goRunUnplaced is a `go run` whose package the guard cannot place: closed
// when one of its words could be Jhon's command, T293's word (ending in
// cmd/jhon) or a `...` pattern that could match it (goPatternMayBeJhon),
// with args the words from the first `start` after it.
func goRunUnplaced(words []string, dir string, ctx *Ctx, vars map[string]string) goRunOf {
	for i, w := range words {
		pkg, _, _ := strings.Cut(w, "@")
		if !strings.HasSuffix(strings.TrimSuffix(pkg, "/"), "cmd/jhon") && !(strings.Contains(w, "...") && goPatternMayBeJhon(w, dir, ctx, vars)) {
			continue
		}
		g := goRunOf{closed: true, dir: dir}
		if s := slices.Index(words[i+1:], "start"); s >= 0 {
			g.args = words[i+1+s:]
		}
		return g
	}
	return goRunOf{}
}

// goPatternMayBeJhon is whether pat, a package pattern go matches with
// `...` as any string (`x/...` matching x too), may match Jhon's command
// from dir: its import path; for a local pattern, the path of engine/cmd/jhon
// in dir's module when that module is Jhon's (none when it is another's);
// where no go.mod can be read, any path ending in cmd/jhon.
func goPatternMayBeJhon(pat, dir string, ctx *Ctx, vars map[string]string) bool {
	pat, _, _ = strings.Cut(pat, "@")
	expr := strings.ReplaceAll(regexp.QuoteMeta(pat), `\.\.\.`, `.*`)
	if strings.HasSuffix(expr, `/.*`) {
		expr = strings.TrimSuffix(expr, `/.*`) + `(/.*)?`
	}
	re, err := regexp.Compile("^" + expr + "$")
	if err != nil {
		return true
	}
	if !localPackage(pat) {
		return re.MatchString(jhonCommandPath)
	}
	if dir != "" {
		if root, module, ok := goModuleAt(dir, "", dir, ctx, vars); ok {
			if module != jhonModule {
				return false
			}
			target := filepath.Join(root, "engine", "cmd", "jhon")
			if !strings.HasPrefix(pat, "/") {
				rel, err := filepath.Rel(dir, target)
				if err != nil {
					return true
				}
				if target = filepath.ToSlash(rel); !strings.HasPrefix(target, "..") {
					target = "./" + target
				}
			}
			return re.MatchString(target)
		}
	}
	tail := pat[strings.LastIndex(pat, "...")+3:]
	return tail == "" || strings.HasSuffix("cmd/jhon", tail) || strings.HasSuffix(tail, "cmd/jhon")
}

// localPackage is whether go reads pkg as a folder, not an import path.
func localPackage(pkg string) bool {
	return pkg == "." || pkg == ".." || strings.HasPrefix(pkg, "./") || strings.HasPrefix(pkg, "../") || strings.HasPrefix(pkg, "/") || strings.HasPrefix(pkg, "~")
}

// jhonModule is the module Jhon's go.mod names; jhonCommandPath its command.
const (
	jhonModule      = "github.com/jachavarro2004/jhon-agent"
	jhonCommandPath = jhonModule + "/engine/cmd/jhon"
)

// jhonCommand is whether pkg, the package `go run` builds from dir, is
// Jhon's command (T302): by its import path; or, for a folder, as go finds
// its module (goModuleAt): the module is Jhon's and the folder is its
// engine/cmd/jhon. Where no go.mod can be read (the folder unresolved, none
// above it, a file that is no regular file), a folder that ends in cmd/jhon
// counts, as T293 reads go run; one that names another module never does.
func jhonCommand(pkg, dir, modfile string, ctx *Ctx, vars map[string]string) bool {
	pkg, _, _ = strings.Cut(pkg, "@")
	if !localPackage(pkg) {
		return strings.TrimSuffix(pkg, "/") == jhonCommandPath
	}
	byFolder := func(p string) bool { return strings.HasSuffix(strings.TrimSuffix(p, "/"), "cmd/jhon") }
	folder := ""
	if dir != "" || strings.HasPrefix(pkg, "/") || strings.HasPrefix(pkg, "~") {
		folder = pathOf(pkg, dir, ctx, vars)
	}
	if folder == "" {
		return byFolder(pkg)
	}
	root, module, ok := goModuleAt(folder, modfile, dir, ctx, vars)
	if !ok {
		return byFolder(folder)
	}
	rel, err := filepath.Rel(root, folder)
	return err == nil && module == jhonModule && filepath.ToSlash(rel) == "engine/cmd/jhon"
}

// goModuleAt is the module folder belongs to as go finds it: root, the
// folder of the nearest go.mod at or above it (a file, not a folder), and
// module, the path that go.mod (or modfile, -modfile's, from dir) names; ok
// is false when none is found or it cannot be read (goModModule).
func goModuleAt(folder, modfile, dir string, ctx *Ctx, vars map[string]string) (root, module string, ok bool) {
	for d := folder; ; d = filepath.Dir(d) {
		if fi, err := os.Stat(filepath.Join(d, "go.mod")); err == nil && !fi.IsDir() {
			src := filepath.Join(d, "go.mod")
			if modfile != "" {
				if src = pathOf(modfile, dir, ctx, vars); src == "" {
					return "", "", false
				}
			}
			module, ok := goModModule(src)
			return d, module, ok
		}
		if filepath.Dir(d) == d {
			return "", "", false
		}
	}
}

// ownFileLimit bounds a read of a file a project or a line may plant.
const ownFileLimit = boundedfile.OwnFileLimit

// readOwnFile is a file Jhon reads that a project or a line may plant (a
// go.mod, the install record a line's HOME names): read without blocking (a
// FIFO opens without waiting and is refused), a regular file only, at most
// ownFileLimit; ok is false otherwise (T302 B4; T301 bounds the other reads).
func readOwnFile(file string) ([]byte, bool) {
	b, err := boundedfile.Read(file, ownFileLimit)
	if err != nil {
		return nil, false
	}
	return b, true
}

// goModModule is the module path the go.mod file names; ok is false when it
// cannot be read (readOwnFile) or names none.
func goModModule(file string) (string, bool) {
	b, ok := readOwnFile(file)
	if !ok {
		return "", false
	}
	for _, l := range strings.Split(string(b), "\n") {
		l, _, _ = strings.Cut(l, "//")
		if w := strings.Fields(l); len(w) == 2 && w[0] == "module" {
			return strings.Trim(w[1], "\"`"), true
		}
	}
	return "", false
}

// goRunSyncWhy ends the note of a go-run sync (T302): the tree it names is
// release.Locate's for a program go run builds, which is never a checkout.
const goRunSyncWhy = "; a program go run builds does not run from the checkout, so sync takes JHON_ROOT, then JHON_SOURCE, then the checkout it last installed from; `jhon sync` by name is the owner's: asked at the top level, refused to a sub-agent"

// jhonOwnFindings are the findings of jhon's own arguments a (jhonCLI) that
// change Jhon, for p, the program that runs them, with env every value the
// line gives it (U7's writes judge each). A `go run` (goRun) is read for the
// settings and the install where a word of it ends in cmd/jhon (T293 B7),
// and, where it builds Jhon's own command, for --approve-hooks's ask and
// sync's note (T302); every other jhon rule keeps main's reading of it.
func jhonOwnFindings(p shellparse.Program, a []string, goRun goRunOf, env map[string]string, ctx *Ctx, vars map[string]string, st *State) []Finding {
	help := func(w string) bool { return w == "-h" || w == "--help" }
	var out []Finding
	if goRun.own || goRun.closed {
		out = append(out, judgeApproveHooks("jhon", goRun.args)...)
	}
	if goRun.own && at(goRun.args, 0) == "sync" && !slices.ContainsFunc(goRun.args, help) {
		out = append(out, advise("go run …/cmd/jhon sync", "it builds and installs Jhon from "+syncTree(p, lineReach(p, ctx, vars), true, goRun.dir, ctx, vars, st)+goRunSyncWhy))
	}
	if slices.ContainsFunc(a, help) || (goRun.any() && !goRun.path) {
		return out
	}
	r := lineReach(p, ctx, vars)
	out = append(out, ownActs(a, r, ctx, vars, st)...)
	if goRun.any() {
		return out
	}
	sub := at(a, 0)
	// `jhon sync` keeps its ask, which names the tree it builds from (B3).
	if sub == "sync" {
		out = append(out, ask("settings", seedHooksWhat+", and it builds and installs Jhon from "+syncTree(p, r, false, st.Dir, ctx, vars, st)))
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
// the checkout the install record names (installSource); else ~/dev/jhon.
// Each is resolved through links against dir, the folder jhon runs in; one
// the guard cannot resolve or read is said so. For goRun (T302) the program
// is one go run built, never a checkout, so its step is skipped.
func syncTree(p shellparse.Program, r reach, goRun bool, dir string, ctx *Ctx, vars map[string]string, st *State) string {
	resolve := func(w string) (string, bool) {
		if unreadWord(w) {
			return w, false
		}
		abs := pathOf(w, dir, ctx, vars)
		if abs == "" {
			return w, false
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return abs, false
		}
		return real, true
	}
	cannot := func(what string) string { return "a tree the guard cannot read (" + what + ")" }
	runtime := ""
	if v, ok, _ := r.get("JHON_ROOT"); ok && v != "" {
		runtime = v
	} else if goRun {
		runtime = ""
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
			return cannot("JHON_ROOT=" + runtime)
		}
	}
	if v, ok, _ := r.get("JHON_SOURCE"); ok && v != "" {
		if unreadWord(v) {
			return cannot("JHON_SOURCE=" + v)
		}
		if tree, ok := resolve(v); ok {
			return tree
		}
		return v + ", which the guard cannot resolve"
	}
	source, unread := installSource(r, ctx)
	if unread != "" {
		return cannot(unread)
	}
	if source != "" && project.Exists(source) {
		if tree, ok := resolve(source); ok {
			return tree + ", the checkout it last installed from"
		}
	}
	home, unread := reachHome(r, ctx)
	if unread != "" {
		return cannot(unread)
	}
	if !project.Exists(filepath.Join(home, "dev", "jhon")) && project.Exists(filepath.Join(home, ".agents", "jhon")) {
		return filepath.Join(home, ".agents", "jhon")
	}
	return filepath.Join(home, "dev", "jhon") + " (no checkout is recorded here)"
}

// reachHome is the HOME jhon gets (lineReach: the line's for certain, else
// the hook's); unread says why the guard cannot read it.
func reachHome(r reach, ctx *Ctx) (home, unread string) {
	if r.unknown["HOME"] {
		return "", "the line may drop or replace HOME"
	}
	if v, ok := r.vals["HOME"]; ok {
		if unreadWord(v) {
			return "", "HOME=" + v
		}
		return v, ""
	}
	return ctx.Home, ""
}

// installSource is the source checkout the install record names, read where
// session.InstallPath places it for the HOME and XDG_STATE_HOME jhon gets
// (the line's first, T302 A4), by readOwnFile (never blocking, bounded: a
// FIFO or a folder is no record, T302 B4), and as session's parseInstall
// reads it (installRecordSource); unread says why the guard cannot read
// its place. No record, or a malformed one, is "".
func installSource(r reach, ctx *Ctx) (source, unread string) {
	place := ""
	if v, set, known := r.get("XDG_STATE_HOME"); !known {
		return "", "the line may drop or replace XDG_STATE_HOME"
	} else if set && unreadWord(v) {
		return "", "XDG_STATE_HOME=" + v
	} else if set && filepath.IsAbs(v) {
		place = filepath.Join(v, "jhon", "install.json")
	}
	if place == "" {
		home, unread := reachHome(r, ctx)
		if unread != "" {
			return "", unread
		}
		place = filepath.Join(home, session.InstallRecord)
	}
	if b, ok := readOwnFile(place); ok {
		source, _ = installRecordSource(b)
	}
	return source, ""
}

// installRecordSource is session's parseInstall (stale.go): a record holds
// an installed_at date and a commit, or it is malformed (ok false), and its
// source may be empty. gorun_test.go holds the two to the same answers.
func installRecordSource(data []byte) (source string, ok bool) {
	var r map[string]any
	if json.Unmarshal(data, &r) != nil {
		return "", false
	}
	at, _ := r["installed_at"].(string)
	commit, _ := r["commit"].(string)
	source, _ = r["source"].(string)
	if !isodate.IsDate(at) || commit == "" {
		return "", false
	}
	return source, true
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
