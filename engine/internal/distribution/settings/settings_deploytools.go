package settings

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

// bareName is whether n names a program as a line runs it by its bare
// name: not empty, no slash, no whitespace.
func bareName(n string) bool {
	return n != "" && !strings.ContainsFunc(n, func(r rune) bool { return r == '/' || unicode.IsSpace(r) })
}

// awsProfile is whether n can be an AWS profile's name in a
// sandbox.deploy_profiles list: letters, digits, '.', '_', '@' and '-'.
func awsProfile(n string) bool { return profileRe.MatchString(n) }

var profileRe = regexp.MustCompile(`^[A-Za-z0-9._@-]+$`)

// deployTool is whether n may be a deploy tool (odd/tasks/sandbox-deploy-tools.md
// S8): a bare name that is not one of runsAnything, with one of them any
// line would run outside the sandbox, nor one of runsOutside (T293 U4).
func deployTool(n string) bool {
	if !bareName(n) || runnerWhy(n) != "" {
		return false
	}
	lower := strings.ToLower(n)
	return !runsAnything[lower] && !runsAnything[versionSuffix.ReplaceAllString(lower, "")]
}

// runnerWhy is why n is no deploy tool though S8's list (runsAnything)
// takes it (T293 U4, odd/tasks/t293-design.md Class 1): Jhon itself, an
// agent runtime, or a program Jhon's guard reads as running another
// (runsOutside), in any case and with any version suffix; "" for any
// other name. With `jhon` listed, an agent's `jhon settings set
// sandbox.mode off` ran outside the sandbox and turned it off. Set refuses
// such a name with why; a file that lists one is read without it, and
// IgnoredDeployTools says so.
func runnerWhy(n string) string {
	lower := strings.ToLower(n)
	why, ok := runsOutside[lower]
	if !ok {
		why = runsOutside[versionSuffix.ReplaceAllString(lower, "")]
	}
	return why
}

const (
	whyJhon    = "it is Jhon itself, whose own commands change the sandbox, the settings and the grants"
	whyRuntime = "it is an agent runtime, which runs the commands its model chooses"
	whyRunner  = "Jhon's guard reads it as a program that runs another program or a command line"
)

// runsOutside are the names runnerWhy refuses, by why. The runners are the
// ones the guard's own tables name that runsAnything does not: settings
// cannot import the guard (guard -> workspace -> settings), so they are
// mirrored here, and deploy_tools_runners_test.go reads the tables
// (engine/internal/safety/shellparse: Wrappers, Shells, runnerGrammars, runs, Unwrap,
// precommand; engine/internal/safety/guard: runners, paneMultiplexers, rtk) and
// fails on a name that is taken. The agent runtimes are the two Jhon
// starts (runtimeCommand) and codex.
var runsOutside = map[string]string{"jhon": whyJhon, "claude": whyRuntime, "pi": whyRuntime, "codex": whyRuntime}

func init() {
	for _, n := range strings.Fields(`
		rtk herdr pipenv git socat nc ncat netcat pee zpty alias emulate print noglob nocorrect repeat
		cgexec xvfb-run catchsegv eatmydata fakeroot gosu su-exec setuidgid chronic ifne lckdo
	`) {
		runsOutside[n] = whyRunner
	}
}

// IgnoredTool is a name the settings file lists in sandbox.deploy_tools
// that runnerWhy refuses: the file is read as if it did not list it, so the
// owner's other settings still load (T293 U4).
type IgnoredTool struct {
	Name string `json:"name"`
	Why  string `json:"why"`
	// kept is the rest of the file's list, for the fix.
	kept []string
}

// Line is what `jhon settings`, `jhon sandbox status`, doctor and `jhon
// start` say of i.
func (i IgnoredTool) Line() string {
	fix := strings.Join(i.kept, ",")
	if fix == "" {
		fix = `""`
	}
	return "sandbox.deploy_tools names " + strconv.Quote(i.Name) + ", which is not taken as a deploy tool: " + i.Why +
		"; its lines run in the sandbox, the other deploy tools still apply (fix: jhon settings set sandbox.deploy_tools " + fix + ")"
}

// IgnoredDeployTools are the names the settings file at path lists in
// sandbox.deploy_tools that are read as absent (runnerWhy), each once, in
// the file's order; none for a file that cannot be read.
func IgnoredDeployTools(path string) []IgnoredTool {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if _, err := toml.Decode(string(b), &doc); err != nil {
		return nil
	}
	box, _ := doc["sandbox"].(map[string]any)
	items, _ := box["deploy_tools"].([]any)
	var out []IgnoredTool
	var kept []string
	seen := map[string]bool{}
	for _, item := range items {
		n, ok := item.(string)
		if !ok {
			continue
		}
		if why := runnerWhy(n); why == "" {
			kept = append(kept, n)
		} else if !seen[n] {
			seen[n] = true
			out = append(out, IgnoredTool{Name: n, Why: why})
		}
	}
	for i := range out {
		out[i].kept = kept
	}
	return out
}

// withoutRunners is a file's sandbox.deploy_tools value without the names
// runnerWhy refuses (IgnoredDeployTools says them).
func withoutRunners(v any) any {
	items, ok := v.([]any)
	if !ok {
		return v
	}
	out := []any{}
	for _, item := range items {
		if n, ok := item.(string); ok && runnerWhy(n) != "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// versionSuffix is a trailing version on a program's name (python3.14,
// node22, luajit-2.1, php83, python3.14t): the same program as its bare
// name.
var versionSuffix = regexp.MustCompile(`[-.]?[0-9][0-9.]*[a-z]?$`)

// runsAnything are the programs, in lower case, that run whatever their
// arguments name: the shells and their code-running builtins, the wrappers
// that start another program, the terminals and editors that open a shell,
// the interpreters and REPLs, the remote shells and the script and project
// runners. A name not here is taken: the list is the owner's.
var runsAnything = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`
		sh bash zsh fish dash ksh mksh csh tcsh ash yash elvish nu xonsh busybox toybox
		env sudo doas su pkexec runuser setsid nohup nice ionice timeout time stdbuf chroot unshare nsenter
		flock watch script expect xargs parallel exec eval command builtin source strace ltrace gdb
		python python2 python3 pypy pypy3 node nodejs deno bun perl ruby php lua luajit tclsh wish
		Rscript julia osascript pwsh powershell awk gawk mawk nawk sed
		ssh scp sftp rsh telnet mosh autossh sshpass ssh-agent pdsh rsync
		make gmake just task npm npx pnpm pnpx yarn corepack uv uvx pipx bunx
		. trap fc enable sched zmodload
		rbash oksh loksh pdksh posh rc es osh ysh oil
		sg newgrp run0 sudo-rs please systemd-run machinectl systemd-nspawn lxc-attach flatpak-spawn
		distrobox distrobox-enter toolbox toolbx firejail bwrap dbus-launch dbus-run-session at batch crontab
		find fd entr watchexec nodemon ansible ansible-playbook
		tmux screen byobu zellij kitty wezterm alacritty foot xterm konsole gnome-terminal
		vi vim nvim ex ed emacs nano
		ipython bpython irb pry jshell jrunscript java r guile racket sbcl clisp ghci runghc scala groovy
		kotlin dotnet mono swift tcc ts-node tsx
		cargo go gradle mvn rake bundle poetry hatch tox nox pdm rye pixi conda mamba micromamba
		nix nix-shell guix brew pip cmake ninja meson scons bazel
		yarnpkg jupyter zx mise asdf pyenv rbenv nodenv volta fnm direnv
		taskset chrt prlimit setpriv numactl setarch faketime proxychains torsocks
		unbuffer rlwrap valgrind perf hyperfine systemd-inhibit
	`) {
		runsAnything[strings.ToLower(n)] = true
	}
}
