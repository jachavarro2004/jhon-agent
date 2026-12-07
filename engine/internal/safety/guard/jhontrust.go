package guard

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// The environment a line hands one of Jhon's own commands, for certain
// (T293 B1, odd/tasks/phase2-guards.md L124). A scratch settings file, home
// or XDG folder exempts a settings write or an install only when it reaches
// the jhon process: a value is the line's when
//
//   - it is an assignment in front of the jhon command itself;
//   - it is an assignment in front of, or an env operand of, a wrapper chain
//     that runs jhon (env, nice, nohup, timeout, stdbuf, time, command,
//     setsid, ionice, chrt, taskset, a shell's -c), and nothing on the line
//     can drop or replace that variable: no `env -u` of it (or of a name the
//     guard cannot read), no unset, export -n, declare, typeset, local,
//     readonly, read, printf -v, mapfile of it, no `${NAME=…}`, no `.`,
//     source, eval, `set -a`, `env -S` or login shell (lineHazard);
//   - it is an earlier `export NAME=value` of the line, the only assignment of
//     that name on it, with no such hazard and no subshell, group, pipe or
//     background step between it and the jhon command.
//
// A line that may clear the environment of the program (`env -i`, `env -`,
// `exec -c`, sudo, doas, su, runuser, pkexec, systemd-run, machinectl,
// setpriv, chroot, flatpak-spawn) hands jhon no value for certain, and jhon
// then falls back to the owner's own home: such a line writes the owner's
// files (reach.reset). A name the line may drop or replace otherwise is
// unknown (reach.unknown), and a scratch exemption that needs it does not
// hold. Any other value is the hook's own environment's.

// reach is what a line hands a jhon program for certain.
type reach struct {
	// vals are the line's values that reach it, by name.
	vals map[string]string
	// unknown are the names the line may drop or replace before jhon runs
	// (an unset, env -u, a read, a sourced file): neither the line's value
	// nor the hook's is the one jhon reads.
	unknown map[string]bool
	// reset is why the line may clear its environment, "" when it cannot.
	reset string
}

// get is the value jhon reads for name: the line's when it reaches it, else
// the hook's own environment's; known is false for a name the line may drop
// or replace.
func (r reach) get(name string) (v string, set, known bool) {
	if r.unknown[name] {
		return "", false, false
	}
	if v, ok := r.vals[name]; ok {
		return v, true, true
	}
	v, set = os.LookupEnv(name)
	return v, set, true
}

// reachNames are the variables a scratch exemption reads.
var reachNames = []string{"JHON_SETTINGS", "HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "JHON_ROOT", "JHON_SOURCE", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR"}

// safeRoute are the wrappers that hand the program the environment they
// were given, with what they add (env's own options are lineHazard's).
var safeRoute = set("env", "nice", "nohup", "timeout", "stdbuf", "time", "command", "setsid", "ionice", "chrt", "taskset",
	"sh -c", "bash -c", "zsh -c", "dash -c", "ksh -c")

var (
	envWord    = `(?:^|[\s;&|(` + "`" + `'"])env(?:\s+[^\s;&|]+)*?\s+`
	resetLine  = lazyregexp.New(`(?:^|[\s;&|(` + "`" + `'"])(?:sudo|doas|su|runuser|pkexec|systemd-run|machinectl|setpriv|chroot|flatpak-spawn)(?:\s|$)|` + envWord + `(?:-i|-|--ignore-environment|-[a-zA-Z]*i[a-zA-Z]*)(?:\s|$)|\bexec\s+-[a-zA-Z]*c`)
	globalLine = lazyregexp.New(`(?:^|[\s;&|(` + "`" + `'"])(?:\.|source|eval)\s|\bset\s+[-+][a-zA-Z]*a|\bset\s+[-+]o\s+allexport|\b(?:mapfile|readarray|getopts)\b|` + envWord + `(?:-S|--split-string)|\b(?:ba|z|k|da)?sh\s+(?:-[a-zA-Z]*l[a-zA-Z]*|--login)\b`)
)

// nameHazard is whether line may drop or replace the variable name.
func nameHazard(line, name string) bool {
	n := regexp.QuoteMeta(name)
	return regexp.MustCompile(`\b(?:unset|export\s+-n|declare|typeset|local|readonly|read|printf\s+-v)\b[^;&|\n]*(?:\b` + n + `\b|\$)|\$\{` + n + `:?=|` + envWord + `(?:-u|--unset)(?:=|\s*)(?:` + n + `\b|\$)`).MatchString(line)
}

// lineReach is what the line hands p, a jhon program (or an interpreter
// that runs one), for certain; names are the variables asked for.
func lineReach(p shellparse.Program, ctx *Ctx, vars map[string]string) reach {
	line := ctx.line
	r := reach{vals: map[string]string{}, unknown: map[string]bool{}}
	if m := resetLine.FindString(line); m != "" {
		r.reset = strings.TrimSpace(strings.Trim(m, ";&|(`'\""))
		return r
	}
	routeSafe := !slices.ContainsFunc(p.Via, func(v string) bool { return !strings.Contains(v, "/") && !safeRoute[v] })
	global := globalLine.MatchString(line)
	at := -1
	if p.Raw != nil {
		at = strings.LastIndex(line, *p.Raw)
	}
	for _, name := range reachNames {
		v, own := p.Envv[name]
		if own && len(p.Via) == 0 {
			r.vals[name] = v // the jhon command's own assignment
			continue
		}
		if global || nameHazard(line, name) {
			r.unknown[name] = true
			continue
		}
		if own {
			if routeSafe {
				r.vals[name] = v
			} else {
				r.unknown[name] = true
			}
			continue
		}
		v, ok := vars[name]
		if !ok || !routeSafe || at < 0 {
			continue
		}
		assigned := regexp.MustCompile(`(?:^|[\s;&|(])`+regexp.QuoteMeta(name)+`=`).FindAllStringIndex(line, -1)
		exported := regexp.MustCompile(`(?:^|[\s;&|(])export\s+(?:[A-Za-z_]\w*=[^\s;&|()]*\s+)*` + regexp.QuoteMeta(name) + `=[^\s;&|()]*`).FindStringIndex(line)
		if len(assigned) != 1 || exported == nil || exported[1] > at {
			continue
		}
		between := strings.NewReplacer("&&", "", "||", "").Replace(line[exported[1]:at])
		if strings.ContainsAny(between, "(){}|&") {
			continue
		}
		r.vals[name] = v
	}
	return r
}

// scratchPath is the path w names, resolved in st's directory through the
// line's own links, and whether it is scratch: outside Jhon's own folders and
// the runtimes' (ownFolders), inside the session's project or worktrees, a
// temporary root ($TMPDIR, /tmp, /var/tmp) or ~/.cache, and neither written
// nor linked by the line itself. A path the guard cannot resolve is not.
func scratchPath(w string, ctx *Ctx, vars map[string]string, st *State) (string, bool) {
	abs := pathOf(w, st.Dir, ctx, vars)
	if abs == "" {
		return w, false
	}
	if linked := followLinks(abs, st); linked != abs || st.written[abs] {
		return linked, false
	}
	real := project.Realish(abs)
	for _, f := range ownFolders(ctx.Home) {
		if project.Within(abs, f) || project.Within(real, f) || project.Within(real, project.Realish(f)) || project.Within(f, real) {
			return abs, false
		}
	}
	in := func(r string) bool {
		return r != "" && (project.Within(abs, r) || project.Within(real, project.Realish(r)))
	}
	// The worktrees last: they are listed only when no other area holds the path (T276).
	if slices.ContainsFunc(slices.Concat(ctx.Roots, ctx.Tmp, []string{"/tmp", "/var/tmp", filepath.Join(ctx.Home, ".cache")}), in) || slices.ContainsFunc(ctx.Worktrees(), in) {
		return abs, true
	}
	return abs, false
}
