package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// out is the CLI's output for this process: coloured when stdout is a
// terminal.
func out() *release.Out { return release.NewOut(isTerminal(os.Stdout)) }

// usageError is the CLI's usage error: `jhon: <msg>`, a blank line, and
// the usage, all on stderr; exit 2.
func usageError(msg string) (int, error) {
	o := out()
	// msg echoes what was typed: in words (T317), the colours Out's own.
	fmt.Fprintf(o.E, "%sjhon:%s %s\n\n", o.R, o.Z, typed.Shown(msg))
	help(o.E, o)
	return 2, nil
}

// unknownCommand is the CLI's answer to a command it does not dispatch:
// the usage on stderr, exit 1.
func unknownCommand(name string) (int, error) {
	o := out()
	fmt.Fprintf(o.E, "%sjhon:%s unknown command: %s\n\n", o.R, o.Z, typed.Shown(name))
	help(o.E, o)
	return 1, nil
}

// help is `jhon help`: the usage, then the two roots, each with a
// leading $HOME written as ~.
// A user, who has only the release (L51), reads a user-facing first line
// and no source line (T10j); the maintainer's checkout keeps both.
func help(w io.Writer, o *release.Out) {
	r := release.Locate()
	text := usage
	if !r.HasSource() {
		text = strings.Replace(text, userTitle[0], userTitle[1], 1)
	}
	text = strings.NewReplacer("{B}", o.B, "{Z}", o.Z).Replace(text)
	if !r.HasSource() {
		fmt.Fprintf(w, "%s\n  runtime: %s\n", text, release.Tilde(r.Runtime))
		return
	}
	fmt.Fprintf(w, "%s\n  runtime: %s\n  source:  %s\n", text, release.Tilde(r.Runtime), release.Tilde(r.Source))
}

// userTitle is the usage's first line, and a user's instead.
var userTitle = [2]string{
	"{B}jhon{Z} — maintenance for the Jhon agent framework\n",
	"{B}jhon{Z} — the Jhon agent framework: set it up, start a session, keep it updated\n",
}

// commandPurpose is the one sentence a user command's own help opens with
// (T10i); its usage rows are the general usage's.
var commandPurpose = map[string]string{
	"setup":      "choose the runtimes and integrations, check what they need, and install them.",
	"start":      "start a Jhon session in Claude Code or pi.",
	"update":     "install the latest Jhon release, verified, or go back to the previous one.",
	"doctor":     "check that the installed Jhon is healthy.",
	"status":     "show where a change stands under LDD.",
	"version":    "print the version of this jhon.",
	"settings":   "read and write the owner's settings.",
	"profile":    "list, show and choose the owner's model profiles.",
	"sandbox":    "run a program in the OS sandbox, or say whether the sandbox can run here.",
	"executions": "record a change's test runs, the evidence its delivery is checked against.",
	"archive":    "move a change into the archive once its RED before GREEN is on record, or a change that alters no behaviour.",
}

// commonCase is the two lines a command's own help opens with, before its
// name, where one case covers most calls (T146h L4: an agent read
// `jhon executions --help` to learn the two runs of a small change).
var commonCase = map[string]string{
	"executions": "common case: `jhon executions run` while the new test fails (RED),\n" +
		"then `jhon executions run` again once it passes (GREEN); commit, then `jhon deliver check`.\n\n",
}

// commandHelp is `jhon <cmd> --help` for a user command: its name and
// purpose, then every usage row of the general usage that is the command's;
// whether cmd has one.
func commandHelp(w io.Writer, o *release.Out, cmd string) bool {
	purpose, ok := commandPurpose[cmd]
	if !ok {
		return false
	}
	text := strings.NewReplacer("{B}", o.B, "{Z}", o.Z).Replace(usage)
	var rows []string
	in := false
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(l, "  jhon "):
			in = strings.HasPrefix(l, "  jhon "+cmd+" ") || l == "  jhon "+cmd
		case !strings.HasPrefix(l, "   "):
			in = false
		}
		if in {
			rows = append(rows, l)
		}
	}
	fmt.Fprintf(w, "%s%sjhon %s%s — %s\n\n%susage%s\n%s\n", commonCase[cmd], o.B, cmd, o.Z, purpose, o.B, o.Z, strings.Join(rows, "\n"))
	return true
}

// usage is the CLI's usage text; {B} and {Z} open and close bold.
const usage = `{B}jhon{Z} — maintenance for the Jhon agent framework

{B}usage{Z}
  jhon <command> --help    the command's own help for setup, start, update,
                           doctor, status, version, settings, profile,
                           sandbox, executions (which opens with its
                           common case) and archive, this usage for the
                           others; -h or --help
                           after any command runs nothing (after jhon sandbox
                           run --, it is the program's)
  jhon setup               the setup wizard, on a terminal: pick the runtimes and
                           the opt-in integrations (jhon-studio among them,
                           off by default), check git, claude, node,
                           engram and codegraph (and jhon-studio when it is
                           chosen) with the fix for each (a jhon-studio
                           that needs a newer jhon, its requires_jhon, is
                           found with one note and is off; Install stays
                           open), then
                           write the settings and install the runtimes from the
                           active release; with pi on, a released version's
                           install step, once the runtimes are installed,
                           fetches the jhon-shell of its version when the
                           release has no shell/package.json (a core
                           installed alone by an older updater, release
                           install or the installer; a shell/ without it
                           is replaced), its sha256 and
                           its cosign keyless signature (the release
                           workflow) checked; when it cannot (no
                           network, no such asset, a check or the version
                           failing) the other runtimes are still installed,
                           then the step fails naming the artifact, why, and
                           to run jhon setup again, nothing of it left; a
                           development build fetches nothing; with
                           jhon-studio chosen, setup
                           installs jhon-studio from its newest signed
                           release that supports this jhon (its Install
                           step: sha256 and cosign checked, unpacked into
                           ~/.local/share/jhon-studio/<version>, linked
                           from ~/.local/bin/jhon-studio; a missing one
                           locks nothing); a development clone at
                           ~/.local/share/jhon-studio is left alone; exit 2
                           without a terminal
  jhon start [--approve-hooks] [<claude args>]
                           start a Jhon session: claude --agent jhon-orchestrator
                           with the release's plugin, which carries the
                           /jhon-ldd command; every other argument goes to
                           claude; the claude.ai account connectors stay out
                           (ENABLE_CLAUDEAI_MCP_SERVERS=false) unless
                           claude_code.connectors is on or the variable is
                           set; Jhon's MCP servers (jhon, engram, codegraph)
                           stay; with integrations.studio on, a second
                           --plugin-dir loads the plugin jhon-studio
                           integration --json names (its
                           /jhon-studio:video), and
                           when it does not answer the session starts
                           without it, with one note; when the running
                           jhon is not in its requires_jhon range (older
                           than its minimum) or its contract is not
                           jhon.integration/v1, it is off for the session,
                           with one note naming its version, what it
                           requires and the fix (update jhon, or install a
                           jhon-studio version that supports this one); a
                           development build of jhon satisfies any minimum
                           with -p/--print, where --agent already makes the
                           orchestrator the system prompt, it sets
                           JHON_AGENT_LOADED=jhon-orchestrator and the
                           session's start hands it no second copy;
                           before it launches, the hooks, extensions and MCP
                           servers here are compared with what you last
                           approved, and a change is shown and asked about
                           (no terminal: nothing starts, exit 1);
                           --approve-hooks approves it without asking; a
                           folder never approved where something runs asks
                           once at its first start, unless the seed of
                           jhon sync, run before, recorded it
  jhon start pi [--approve-hooks] [<pi args>]
                           start pi on Jhon's agent directory, ~/.pi/jhon (the
                           orchestrator, the agents, and the guards); every
                           other argument goes to pi; a jhon-studio that is on
                           but off for the session (as for jhon start) is said
                           in the same one note and named in
                           JHON_INTEGRATIONS_OFF, so pi has no /jhon:video;
                           before a render wrote ~/.pi/jhon/settings.json it
                           runs nothing, exit 1, and names the fix (on a
                           release install, jhon setup with pi among its
                           runtimes; from a source checkout, jhon sync);
                           nor while the release has no shell/package.json
                           (a core installed alone): exit 1, and the fix
                           jhon doctor names (jhon setup, which fetches it;
                           from a source checkout, jhon sync);
                           the same check of what runs here, and the same
                           --approve-hooks, as jhon start
                           both, when their program (claude, pi, or the one
                           JHON_CLAUDE or JHON_PI names) is not on PATH,
                           say how to install it, exit 127
                           both set CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS=60000
                           (Claude Code retries an API that sends nothing after
                           60 s, not minutes) unless it is already set
                           both set JHON_SANDBOX_PROJECT to the project the
                           session starts in (the folder that holds .git, as
                           jhon sandbox status names it), replacing any value
                           and leaving it unset in no repository: the project
                           every sandboxed command of the session is pinned
                           to. With sandbox.mode on, Claude Code's guard hook
                           (jhon hook pre-tool) answers a Bash or Monitor call
                           the guards did not refuse with their decision
                           (allow or ask) and updatedInput: the same input
                           with its command as <jhon> sandbox run --project
                           '<folder>' --profile work -- <shell> -c
                           '<command>'; without the variable, or where an
                           explicit on cannot run (a probe that only timed
                           out still wraps), the call is refused with the
                           fix; pi wraps its own commands. In Claude Code's
                           plan mode an allowed command carries no decision,
                           so plan mode's rules decide. A foreground Bash
                           call's line also moves Claude Code's shell to
                           the directory the command ended in, with the
                           command's exit code, so a cd carries to the next
                           call; a background Bash call and a Monitor
                           command are not followed
  jhon update [--check] [--json]
                           on a terminal, the update screens; otherwise check
                           the latest release of jachavarro2004/jhon-agent
                           and install it when newer, after its sha256 and its
                           cosign keyless signature (the release workflow)
                           verify; with pi on and a core artifact that
                           holds no shell/, jhon-shell-<v>.tar.gz, its
                           .sha256 and .sigstore.json, found by name in the
                           same release, are downloaded beside it, verified
                           the same way, and the pair is installed before
                           current is switched (a core that holds shell/, a
                           release from before the two artifacts, installs
                           as it did; with pi off no shell is downloaded);
                           any failure (a missing asset, the checksum, the
                           signature, the shell's version) changes nothing,
                           exit 1, and what was active stays active; --check
                           only
                           reports; exit 0 up to date, updated, or no stable
                           release yet (--json status no-release), 1 failed;
                           a development build (0.0.0-dev, from jhon sync)
                           installs nothing and says to run jhon sync,
                           and, with jhon-studio on, that jhon setup
                           installs it there: exit 2,
                           0 with --check or --json ("dev": true); after
                           jhon, it then updates jhon-studio, when it is
                           on, to its newest signed release that supports
                           the jhon that runs (a pre-release only for a
                           pre-release or development jhon), verified the
                           same way, the previous version kept; --check
                           only says whether one is out, --json lists it
                           under tools; a development clone, and a
                           ~/.local/bin/jhon-studio or a
                           ~/.local/share/jhon-studio jhon did not make, are
                           noted once and left alone (exit 0); a version
                           folder is linked only while it is the one jhon
                           verified (its files and their modes), and a
                           missing one is installed again, while one that
                           changed is refused, by --check too, with the fix
                           (move it away); a ~/.local/share swapped for a
                           link during the install is refused;
                           a jhon-studio that fails exits 1, nothing of it
                           changed; one signed by its release workflow at
                           another tag or ref is refused naming the
                           identity expected (the release's tag) and the
                           one found; a 403 or 429 from GitHub's API under
                           its rate limit (X-RateLimit-Remaining: 0, or its
                           documented message) is said as such, with the
                           reset time GitHub gives: jhon sends no GitHub
                           token, so retry after the reset
  jhon update --rollback   re-activate the previous release kept on disk; after
                           an update or a rollback, a running dashboard proven
                           Jhon's from another release is restarted on its port
                           if components.dashboard is on. On rollback, it also
                           links jhon-studio's previous version again when it
                           is on (with no older jhon kept, jhon-studio alone).
                           If the settings file sets components.dashboard to
                           true or false, a release that does not recognize
                           that setting is refused before any activation change.
                           Retry setting components.dashboard if a rollback
                           for this installation has it busy.
                           Without that key, rollback is also refused if the
                           release cannot be confirmed to respect a Pi or Claude
                           Code opt-out and existing files are at risk.
  jhon doctor [--remote]   every health check in one command; no network call
                           unless --remote, which compares origin and mirror
                           with HEAD through ls-remote and asks context7's
                           hosted endpoint whether it answers (a warning
                           when it does not; without --remote the row says
                           how it is mounted, or that it is off); warns when
                           claude, engram or codegraph differs from
                           the version Jhon pins, and where the OS sandbox
                           cannot run with sandbox.mode off (the model's
                           commands run unsandboxed: macOS and Windows by
                           default, and Linux by default where no empty
                           sandbox starts, with the fix that turns the
                           sandbox on), or on Linux the owner set it off
                           (the shell's writes outside the project then run
                           unguarded); fails where it cannot run with the
                           mode set on (every command is refused), with the
                           fix; warns, never fails, when the probe does not
                           end in time (commands are wrapped as usual);
                           fails when the record of the
                           rendered agents or the main agent's definition
                           is missing from ~/.claude/agents, or the
                           definition cannot be read or is empty; warns of
                           the state records that wait in the Engram queue,
                           why Engram did not take them, the entries it
                           refused, and a queue it cannot read; warns of
                           each live orchestrator session that started
                           before the last install (resume it with
                           jhon start --resume <id>); warns when the
                           repository under LDD it runs in has no merge
                           gate in git (jhon hook merge-gate --install);
                           with integrations.studio on, a jhon-studio
                           section: which jhon-studio release is installed
                           (or that it is a development clone), and with
                           --remote also looks for a newer jhon-studio
                           release that supports this jhon; how
                           jhon-studio integration --json's
                           requires_jhon fits this jhon (ok; a note when it
                           declares none, or on a development build, where
                           it is not checked; a warning with the fix when it
                           needs a newer jhon or another contract, and then
                           nothing else of it), then jhon-studio doctor
                           --json's checks, each failing one a warning with
                           its fix; its version, whole with its pre-release
                           (0.1.0-rc.1), is shown as "tested with" the
                           manifest's, never as a pin, and warns that it is
                           off for this run when it does not fit this jhon;
                           a components section (contracts/components.md):
                           the profile installed (the runtimes and the
                           optional tools on), each component's declared
                           version, jhon-shell's contract against this
                           jhon's (a warning with the fix when they differ,
                           never a failure), and a component not loaded as
                           a note with its fix; with pi on and no readable
                           shell/package.json in the release, a warning whose
                           fix, when the file is missing, is jhon setup,
                           which fetches the shell (from a source checkout,
                           or for a file there that cannot be read, jhon sync)
  jhon hook merge-gate --install
                           write the merge gate into the local git
                           configuration of the repository under LDD it
                           runs in (hook.jhon-merge-gate, a
                           reference-transaction hook; other hooks and
                           core.hooksPath untouched): git then refuses to
                           move the default branch to a commit no ready
                           jhon deliver check <change> --action merge
                           covers (a commit it already holds and its own
                           upstream's tip aside) and prints what to do,
                           when the agent's git makes the move (JHON_AGENT=1,
                           which jhon sandbox run, pi's shell and Claude
                           Code's pre-tool give the agent's commands); the
                           owner's git is never refused; route-guard writes
                           it on the first guarded command and refuses a
                           command that turns it off or drops the marker
  jhon doctor --runtime <name>
                           one runtime's guarantee level per behavioural rule
                           and the verification state of each primitive, with
                           its contract bundle against its instruction budget;
                           no global score; exit 1 when the bundle does not fit
                           or the matrix fails for that runtime; for pi, the
                           provider the active profile runs on (claude needed
                           only for claude-bridge); a runtime turned off in
                           settings.runtimes is said off, nothing checked
  jhon status [change] [--json | --brief]
                           informational LDD state of a change: artifacts,
                           tasks, the last test run, notes, and an advisory
                           next step; never a gate (read-only); a change owes
                           only what it needs (tasks.md, a spec delta) and
                           always its RED and GREEN runs; with no folder, the
                           change is the one its branch names; an umbrella
                           (only an exploration.md, or kind: umbrella in its
                           .openspec.yaml) is selected only when named, listed
                           apart, its next step to split it; several
                           left undecided are ranked by pending work, none
                           selected; it names the worktrees and branches an
                           archived change left behind and why one stays,
                           and says a change still active here is archived
                           on the default branch; a main session's start
                           removes those all on the default branch
                           (docs/ldd.md), status never; --brief is the short
                           view, its risk line the change's tier and whether
                           it is small (none: no change selected)
  jhon version [--json]    the version stamped into this binary, its commit and
                           date (0.0.0-dev when unstamped); also jhon --version
  jhon settings [list] [--json]
                           the owner's settings (~/.config/jhon/settings.toml,
                           or $XDG_CONFIG_HOME/jhon/settings.toml, schema 1;
                           JHON_SETTINGS names another file, an absolute path
                           outside /proc: while the file lies in a folder a
                           sandboxed command may write, or the path is
                           relative or under /proc, jhon sandbox run runs
                           nothing): every
                           key with its value and source (default, file, env;
                           --json adds its kind, accepted values and default),
                           except, while pi is off (runtimes.pi false), the
                           shell.* keys, said once on stderr (--json, get and
                           set still have them), then the project's
                           openspec/config.yaml rules
                           (project, read-only); the first read migrates the
                           active profile from profiles.json, with a backup; a key
                           a release removed is warned on stderr with why
  jhon settings get <key> [--json]
  jhon settings set <key> <value>
                           write one key, keeping the file's comments; a value
                           the schema refuses exits 2 with what it accepts;
                           the owner's own act: an agent's set or migrate of
                           the owner's file is refused in every mode (T293),
                           while one whose JHON_SETTINGS names a scratch file
                           (in the project, $TMPDIR, /tmp, /var/tmp) works;
                           integrations.engram and codegraph stay true (required);
                           telemetry is opt-in (off by default);
                           components.dashboard is on by default; false
                           prevents starts and automatic restarts;
                           integrations.context7 (on by default) mounts
                           context7's hosted documentation server
                           (https://mcp.context7.com/mcp, no key, nothing
                           installed) for the jhon-scout and jhon-builder agents:
                           a call sends the library's name or id and the
                           question asked; false takes the server, its
                           tools and its sentence out of the render (the
                           next sync applies it);
                           claude_code.connectors (off by default) lets
                           jhon start load the claude.ai connectors;
                           integrations.studio (off by default) turns on
                           jhon-studio, presentation videos for any
                           project: /jhon-studio:video in Claude Code,
                           /jhon:video in pi, and
                           jhon doctor's jhon-studio section; on, the main
                           session's text says a request for a video means
                           its skill and points to its page,
                           ~/.local/share/jhon/current/docs/jhon-studio.md
                           (the next sync applies the sentence);
                           agents.act_on_announce (on by default) sends
                           a main session's turn back once when its
                           reply announces an action it did not take
                           ("sigo con…", "I'll now…"), to do it or say
                           why not; false lets such a turn end;
                           ldd.clean_archived (on by default) lets a main
                           session's start remove what an archived change
                           left behind that is all on the default branch
                           (docs/ldd.md); false leaves it, jhon status
                           still naming it and the commands;
                           theme.palette is rose-ink (default) or
                           desktop, the palette file JHON_DESKTOP_COLORS
                           names (ryoku, its older name, still works);
                           sandbox.mode is on or off: whether the
                           runtimes run each command of the model in the
                           OS sandbox, on by default where the sandbox can
                           run (Linux, where one empty sandbox starts;
                           elsewhere off: the commands run unsandboxed, and
                           jhon doctor warns with the fix);
                           sandbox.allow_write is
                           the folders such a command may write besides the
                           project's, separated by commas, each absolute or
                           under ~/, never /, the home folder or one above
                           it (an empty list is written in the file: []); a
                           folder that does not exist yet is created by the
                           next sandboxed command, before the sandbox
                           starts, when it lies under the home, through no
                           link, and neither in nor around a path the
                           sandbox hides or keeps read-only, nor on PATH,
                           and so does each folder made on the way; jhon
                           sandbox status names any other with why; a
                           folder that is or passes through a link is not
                           used (name its real path); one that is or holds
                           Jhon's release, the jhon program, the source
                           checkout, Jhon's protected files or a PATH
                           folder stops every sandboxed command (name a
                           concrete subfolder such as ~/Projects/<repository>);
                           one the sandbox's fence does not open (a hidden
                           part in its path, a file, an XDG home: jhon
                           sandbox --help) is not bound and is named with
                           why, and jhon settings set refuses a new one;
                           sandbox.deploy_tools is the owner's deploy tools
                           (empty by default; for example aws,cdk,sam),
                           program names separated by commas, each bare (no
                           / and no whitespace), "" for none: a line of
                           them runs outside the sandbox as docker's does
                           (jhon sandbox profile). The shells, wrappers,
                           terminals, editors, interpreters, remote shells
                           and script runners Jhon knows (bash, env, sudo,
                           xargs, python, node, ssh, make, npx and the
                           like, in any case and with any version suffix)
                           are refused: with one, any line would run
                           outside. So are jhon itself, the agent runtimes
                           (claude, pi, codex) and the other programs Jhon's
                           guard reads as running one (rtk, git, pipenv and
                           the like): a file that already lists
                           one is read without it, and jhon settings,
                           jhon sandbox status and jhon doctor name it.
                           A name Jhon does not know is taken:
                           list only deploy tools. A pattern (* ? […]) or
                           a brace in one's arguments, as in aws ... --query
                           [A,B], keeps the line outside, the pattern passed
                           as written, unless it names a file where the
                           line runs. A work line that holds
                           one, failed or not, ends with a note that names
                           the word that kept it inside, why, and the fix
                           (jhon sandbox run). sandbox.deploy_profiles
                           (empty by default) is the owner's AWS profiles
                           the bridge may hand a script's aws, cdk or sam
                           credentials for (jhon sandbox --help), names of
                           letters, digits, '.', '_', '@' and '-', ""
                           for none; it is read outside the sandbox, where
                           a sandboxed line cannot change it. sandbox.docker (false by
                           default) shows docker's and podman's sockets
                           inside the sandbox again: through one a
                           container can write anywhere you can and outlive
                           the command, so jhon sandbox status and jhon
                           doctor name it as an escape you accepted.
                           All four are the owner's: the file is read-only
                           inside the sandbox.
                           shell.keys.* are the shell's shortcuts, each a
                           key or off: panel (alt+j, the LDD status), agents
                           (alt+s), jobs (alt+o), usage (alt+u) and todos
                           (alt+t, folds the todo list).
                           jhon setup sets the runtimes
                           and integrations, /jhon:customize the shell.* keys
  jhon settings migrate [--json]
                           the one-time move from profiles.json, then drops
                           the keys v0.1, v0.2 and v0.4 removed
                           (card_style, quiet_tools, key_hints, [shell.extra],
                           keys.tasks, keys.rail, keys.commands,
                           keys.changes, ...),
                           placing renamed values (keys.tasks as
                           keys.agents), after a
                           backup to settings-backup-<UTC>/settings.toml; rewrites the old agent names in
                           profiles.json (explore, worker, verify, review-*)
                           and the project's review_required values (4r,
                           verify) to their new names, read until v0.5
  jhon profile [list] | show [<name>] | use <name>
                           the owner's model profiles (~/.config/jhon/profiles.json):
                           list them with the provider pi runs on, show each
                           agent's model per runtime, or activate one and
                           re-render every runtime. A profile names pi's
                           provider in its pi models (provider/model[@thinking],
                           e.g. tiers.pi.strong = anthropic/claude-opus-4-5);
                           pi-claude-bridge is installed when one is on
                           claude-bridge, the default, or when Claude Code is
                           one of this install's runtimes
  jhon profile mode <profile> <inline|writer>
                           the profile's delegation mode: inline (the
                           default; the orchestrator may write small work) or
                           writer (it reads and plans, builders write);
                           default is always inline
  jhon release install <artifact.tar.gz>
                           verify it against the .sha256 beside it, unpack it
                           into ~/.local/share/jhon/releases/<commit>, then
                           preflight, switch current and install as sync does;
                           jhon-shell-<v>.tar.gz of the same version beside
                           it is the release's shell/, opened once, its
                           checksum and unpack of that one open file and
                           its owner judged on it (on its entry when it
                           cannot be opened), and refused when it is a
                           link, is not a regular file (put the file itself
                           beside the core), belongs to another user than
                           the artifact's owner, does not match its .sha256
                           or is not stamped <v>; a .sha256, the core's or
                           the shell's, is refused when it is a link, a
                           FIFO, a directory, over 4 KiB or cannot be
                           opened; with none, the core alone, and
                           then, with pi on, the release's binary (a
                           released version) fetches jhon-shell-<v>.tar.gz,
                           its .sha256 and .sigstore.json from release <v>
                           in its install step, its sha256 and its cosign
                           keyless signature (the release workflow) checked;
                           no checkout or toolchain needed; a failed check
                           before current is switched changes nothing, and
                           earlier releases stay; a failed fetch of the
                           shell comes after: the other runtimes installed,
                           exit 1, the new release active with no
                           jhon-shell, run jhon setup once the cause is fixed
  jhon init [dir] [--json] read-only project discovery for /jhon-ldd init
  jhon context [<change>] --phase <phase|none> [--json] [--root <project>]
                           the launch context of one delegation as one JSON
                           object (read-only, optional); exit 0 whenever it
                           resolves, even below vcs ready, 2 on a usage error;
                           --handoff adds the decisions on record; --judge the
                           tests turned green by editing only their test, which
                           verify and the Prism facets judge; --save-state
                           --after <commit> (started by route-guard) writes the
                           change's state record to Engram once HEAD moves.
                           Inside Jhon's sandbox, where Engram's folder stays
                           read-only, a state record is queued in <git common
                           dir>/jhon/engram-queue/ instead, and every jhon
                           command run outside it, the hooks included (the
                           payload's cwd), first saves each well-formed queued
                           record (ldd state: <change>, topic
                           ldd-state/<change>) to Engram from the main
                           worktree and moves any other entry to
                           engram-queue/refused/ (the newest 100 kept), never
                           saved, its name quoted on stderr (records first,
                           at most 32 refused per flush); no link on the
                           way is followed (the common dir is opened with
                           openat2 RESOLVE_NO_SYMLINKS; without it, before
                           Linux 5.6, or where a seccomp filter refuses it,
                           the queue is not read)
  jhon executions run [<change>] [--affected [<base-ref>]] [--timeout <minutes>] [--jobs <n>] [--force] [--dry-run] [--json]
                           --red-case <workspace-relative-node-id> (repeatable)
                           with --affected <slice-base>: run exact cases for
                           RED only; no testmon or closing record. Omit it
                           for the ordinary closing run.
                           with no change named, the one jhon status selects
                           on the branch (its first line says which); run each
                           selected testable project's resolved
                           command in its directory, each under a deadline
                           (default 20 min; a timed-out project is recorded and
                           the run continues), and write the change's record
                           after every project (in its folder, or under the
                           git common dir, jhon/changes/<change>/, for a
                           change with no folder, which its branch's name,
                           feat/x, also names; earlier runs are kept, so a
                           RED before GREEN shows); --affected selects the projects
                           changed since the base (a default branch's name,
                           origin/HEAD, origin/main, origin/master, main or
                           master, is read by its full ref name, as Jhon reads
                           the change's base), those whose tests name a
                           changed file's whole path or import path, unless
                           the name resolves in their own project (a test
                           module is the deepest project's that holds it and
                           has a test command of its own), or a changed
                           document, and their dependents (every
                           project, with the reason, when that cannot be
                           told; a changed project that brings two or more
                           projects in only as its dependents is said, with
                           the slice's base when the run measured from
                           further back); with no base it is
                           a unit's run, the default for every intermediate
                           pass: what changed since the change's last passing
                           run, else since its base; that base is the commit
                           the slice in progress started from (the last that
                           closed a slice of the change, the change's base
                           before the first); its
                           record closes no slice and delivers nothing, so the
                           slice base (--affected <base-ref>, or a full run) is
                           for the RED record and the slice's closing run only;
                           a uv-run pytest project is narrowed by
                           pytest-testmon (format 15: 2.4.1; format 17: 2.4.2; an
                           unknown format stays untouched), whose record every worktree of the
                           repository shares (one per project, each
                           environment, by its packages and Python, keeping its
                           own tests in it: a checkout whose packages are new to
                           it runs every test once, under the first-run
                           deadline, and says so; each run writes
                           a private copy, kept when pytest ran to its end and
                           its failures are not the test environment's: every
                           test failing, a service refusing the connection in
                           the failures or with no test passing; a copy or
                           first-run file whose lock no live run holds is
                           swept, or kept when a killed run left it worth
                           more),
                           and one with no record runs whole once to build it,
                           named with its tests' count; a first run cut by
                           its deadline, a stop or a kill of jhon keeps every
                           test it finished, the rest held as not run yet,
                           and says what it kept and what is left (jhon
                           executions prime goes on from there; one cut
                           before it finished a test is left to prime; a
                           SIGKILL of pytest itself keeps nothing of it); a
                           first run, and one that runs again the tests the
                           record marks failed, get 180 min unless --timeout
                           is given; a cut run says how far pytest got; a
                           record that marks most tests failed is named with
                           jhon executions forget; a wide one runs only the
                           test modules the change touched, those its record
                           holds narrowed by it; so does, unless --timeout is
                           given, one whose record holds no test of test
                           modules pytest collects (by the project's testpaths,
                           norecursedirs and addopts --ignore) that define at
                           least 5 test functions and at least half the
                           project's, which pytest-testmon would run whole:
                           only the touched modules run here and the PR's CI
                           runs the rest (said before it starts, with the
                           commands that complete the record); one whose
                           record a cut run kept is never a wide one:
                           pytest-testmon runs every test it holds as not run,
                           those it marks failed and those the change
                           reaches, under the run's deadline;
                           one from a base whose record holds few of its
                           modules and whose change touched no test module runs
                           them under pytest-testmon, under the first-run
                           deadline (a unit's run runs none and says so);
                           a first interrupt (Ctrl-C) gives pytest up to 30 s
                           to end its session and write what it ran (Jhon's
                           plugin replaces a conftest's own SIGTERM and SIGINT
                           handlers for the run), a second ends the run at
                           once;
                           a narrowed run's estimate counts the tests whose
                           fingerprints reference a file pytest-testmon will
                           judge, not only the files a git diff names: the
                           record's version of it is NULL or differs from the
                           tree's (the git index sha of a file git tracks and
                           sees unmodified, else the blob sha of its
                           CRLF-normalized bytes, the .venv's files too), in
                           the environment the run uses or the one a new one
                           copies from (the changed files, said, when the
                           record cannot be read); one estimated past 10 min
                           says so before it starts, with the files that
                           select its tests, the largest reach first (at most
                           three), and never blocks the run;
                           while a command runs, a progress line goes to
                           stderr after 30 s, then every 60 s: elapsed, and
                           for pytest the tests finished of those collected,
                           the module and an estimate (by the durations an
                           earlier run recorded, else this run's pace; once
                           every test finished, that pytest is ending its
                           session), else the last output line;
                           suites run at lower CPU priority (nice -n 10);
                           xdist auto uses at most half the available CPUs
                           (minimum one);
                           projects run in parallel, --jobs at a time
                           (executions_jobs in openspec/config.yaml, else the
                           CPUs, at most 4); the projects of one
                           executions_exclusive group never run together; a
                           command that passed in the last run on the same
                           working tree is reused unless --force
  jhon executions run <change> --repo <name> [--timeout <minutes>] [--json]
                           in a multi-repository workspace, from the primary
                           or any member: run member name's projects whole
                           in it and record the run in the primary's record
                           of change under repos.<name> (working_tree,
                           after_working_tree, executions, passed, complete);
                           no --affected, --dry-run or --jobs
  jhon executions prime [--timeout <minutes>]
                           build the pytest-testmon record of each uv-run
                           pytest project that has none: its whole test
                           command once, under the deadline (180 min unless
                           --timeout is given), kept when pytest ran to its
                           end and its failures are not the test
                           environment's; and go on from a record a cut run
                           kept: pytest-testmon runs the tests it never ran;
                           a run cut again keeps what it ran and says so;
                           progress lines and interrupts as for run; writes no
                           execution
                           record; exit 0 when none is missing or partial
                           any more, 1 otherwise
  jhon executions forget <project> [--root <project>]
                           drop a uv-run pytest project's pytest-testmon
                           record (one a run while the test services were down
                           left, marking its tests failed), so the next
                           affected run builds it again, every test once; the
                           whole record, since a test that failed early
                           recorded too little of the code it covers, and
                           every worktree's own record of it from before the
                           shared one; exit 2 for a name that is no such
                           project
  jhon executions verify <change> --verdict pass|fail [--note <text>] [--json]
                           record a light verify (jhon-checker's, when a
                           slice of a code change closes) in the change's
                           record, beside its runs, with HEAD's tree; on the
                           standard route a PR with none passing on the tree
                           its last run tested runs with a note; a pass is
                           refused (exit 2) for any change whose runs show no
                           RED before GREEN, whatever its route
  jhon deliver check <change> [--action <merge|deploy|release>] [--artifact <name@sha256:digest|commit>]
                           advisory: ready when the tree is clean and HEAD's
                           tree is the last passing test run's; deploy and
                           release need an immutable artifact digest (only
                           deploy, for infrastructure, may name the full
                           HEAD commit); a ready check is recorded in
                           $(git rev-parse --git-common-dir)/jhon/changes/
                           <change>/delivery.json, outside the work tree, so
                           it leaves the tree clean; exit 0 ready,
                           1 not, 2 usage; in a workspace member, a change of
                           the primary's is checked against the member's run
                           in the primary's record (repos.<name>); in the
                           primary, a change's members (Repo: slices,
                           repos.<name>) are judged there too and each must
                           be ready (members[] in --json)
  jhon compose <main-spec> <delta-spec>
                           apply a delta spec to a main spec, atomically
  jhon archive <change-name> <YYYY-MM-DD>
                           move a change into openspec/changes/archive, with
                           git mv or a rename, and verify it (project root);
                           it refuses only a change with no RED before GREEN
                           anywhere on its record, its own or any workspace
                           member's (--repo <name>), and moves nothing: run
                           the new test failing through jhon executions run
                           <change> (RED), then again once it passes (GREEN);
                           where tests.red_before_green in jhon status
                           <change> --json is not true for a member's sake
                           (read per member), it archives with a delivery
                           note that states what was missing; only
                           a change that alters no behaviour archives without
                           it, while a file outside the layout's folder
                           differs from the default branch (before its merge)
  jhon grant <class>… [--for <n>{s|m|h|d}] [--root <path>]
                           authorize one or more outward-facing classes (push,
                           gh-write, publish, remote, deploy, outside-write),
                           or destroy (a deletion that loses work:
                           a forced branch delete, reset --hard, docker rm -f),
                           for this project and its worktrees; push is a push
                           to the default branch, of every branch, or of tags
                           (another branch's passes), gh-write a merge, a
                           release, or a repository write (a pull request's
                           create, comment, ready, and edit pass)
                           for a while (default 30m), one expiry for all; run
                           it yourself (with ` + "`!`" + ` in Claude Code, in your own
                           terminal in pi): the safety guard refuses it from
                           an agent
  jhon grant --list | --revoke <class>… [--root <path>]
                           list the grants, or revoke some
  jhon grant [--revoke] <class>… --always [--root <path>]
                           "always": the class in this project (its
                           worktrees, and the workspace a member joined)
                           until you revoke it; never destroy, publish or
                           deploy, which are asked each time or granted for
                           a while; --list lists them
  jhon grant [--revoke] outside-write --always --folder <path>…
                           "always" for writes outside the project, per
                           folder: below each folder named, from this
                           project; never a folder the hard line covers
                           (/, the home or above, another user's home, a
                           system folder, jhon's state, a credentials or
                           configuration folder)
  jhon grant [--revoke] outside-write --session <id> [--root <folder>]
                           in a folder that is no git repository (no project:
                           no mode and no grant for a while), let one
                           session's Edit and Write calls under it pass until
                           the session ends (12h at most); never HOME or /, and nothing
                           but outside-write. pi offers it when it asks
                           about a write there and revokes it at the end;
                           in Claude Code a yes covers that one call
  jhon accept data-access <slice commit> --reason "<why>" [--change <name>] [--root <path>]
                           your decision on a slice commit the merge check
                           holds because no test declared as real-database
                           reached its data-access files: that commit merges
                           as it is, the merge check and jhon status note it
                           with the date and the reason; only a commit the
                           merge check holds on that line is taken; kept with
                           the grants; run it yourself: the safety guard
                           refuses it from an agent
  jhon accept finding <name> --reason "<why>" [--change <name>] [--root <path>]
  jhon accept round --reason "<why>" [--change <name>] [--root <path>]
                           your decision on what a failed Prism confirmation
                           leaves disputed (jhon status lists each name):
                           finding decides one, which the review then reads
                           as resolved; round allows one more confirmation,
                           used up by the next failing one. Only what is
                           disputed now is taken; the merge check and jhon
                           status note each acceptance; run it yourself
  jhon mode [normal|yolo|super-yolo] [--root <path>] [--json]
                           the owner's permission mode for this project and its
                           worktrees, until you set another: yolo passes every
                           class above but destroy and an unreadable command
                           without asking, super-yolo those too, normal asks;
                           Claude Code settings and a git config that changes
                           what git runs ask and a refusal stays one in every
                           mode. With no mode, prints it; setting one is
                           yours alone: run it with ` + "`!`" + ` in Claude Code, or in
                           your own terminal in pi
                           A folder that is no git repository takes no mode:
                           it is refused there, and calls there are judged
                           as in normal mode. A workspace member the primary
                           lists, joined, with no mode of its own takes the
                           primary's (jhon mode there says from where); one
                           you set there is its own
  jhon workspace join <primary> | leave | list [--json]
                           a multi-repository workspace: the primary's LDD
                           config lists its sibling repositories (workspace:,
                           name: path relative to its top); join, run in a
                           sibling, records its pointer to the primary under
                           Jhon's state, leave removes it, list shows every
                           pointer, and warns on one the primary does not
                           list, with the entry that lists it (jhon doctor
                           too). A sibling is a member only while the
                           primary lists it; jhon status reports the workspace.
                           Inside the working set (the project, its
                           worktrees, the members and sandbox.allow_write)
                           no write or removal is outside the project
                           Joining and leaving are yours alone, as a mode is
  jhon sandbox run [--profile work] [--project <folder> | --no-project] [--also-write <folder>]... -- <program> [args...]
                           run the program under bubblewrap (Linux), in its
                           place: stdin, stdout, stderr, the exit code and
                           signals are the program's. --also-write opens
                           one more folder for this run only (T273b; the
                           hook adds it for a write the owner's mode or a
                           grant covers): an absolute folder that exists
                           and that the fence lets open (below), holding no
                           path the sandbox hides or keeps read-only and no
                           PATH folder, one you can write yourself; inside
                           an opened folder a repository at its top or
                           directly in it keeps .claude, .pi and .mcp.json
                           read-only (where the opened folder is the top
                           itself a missing .claude or .pi is an empty
                           read-only folder: left in place for
                           sandbox.allow_write, removed after the run for
                           --also-write); for
                           --also-write its git folder stays
                           read-only too (a one-line opening is the agent's
                           request; sandbox.allow_write, the owner's
                           standing act, opens a repository with its .git);
                           any other refuses the run (exit 126), and so does
                           --also-write inside the sandbox. The fence, one
                           rule for sandbox.allow_write, --also-write and a
                           $TMPDIR outside /tmp and /var/tmp: never /, the
                           home or above, a file, a folder with a hidden
                           part in its path (below the home when it is in
                           it; as written or where it leads: ~/.config,
                           ~/.local, ~/.bashrc, any ~/.<tool>), one in or
                           holding $XDG_CONFIG_HOME, $XDG_DATA_HOME or
                           $XDG_STATE_HOME, or one in what the sandbox hides
                           or keeps read-only: what a program started later
                           outside the sandbox reads as code or
                           configuration. An allow_write folder it refuses
                           is not bound; status, doctor, jhon start and the
                           note on a write there name it, with why. --no-project pins no
                           project, whatever repository it starts in (pi's
                           session in no git repository, T273): nothing
                           below is writable for a project, only the scratch
                           roots, the caches and sandbox.allow_write; it
                           takes no --project and runs only the work
                           profile. It may write the
                           project (the folder that holds .git, its listed
                           worktrees, <root>-worktrees, and from a linked
                           worktree the git common dir and the main
                           worktree), /tmp and $TMPDIR, the cache (~/.cache,
                           $XDG_CACHE_HOME), the toolchains' caches and
                           stores (go's ~/go/pkg, cargo's registry and git
                           checkouts, ~/.npm, pnpm's store, bun's install
                           cache, ~/.gradle, ~/.m2/repository,
                           ~/.nuget/packages, mise's cache, pip's and uv's
                           caches), sandbox.allow_write (a folder there
                           that does not exist yet is created first, outside
                           the sandbox, only under the home, with no link
                           followed and never in or around a hidden or
                           read-only path or a PATH folder; its parents
                           stay read-only) and Jhon's telemetry
                           folder; everything else is read-only,
                           Jhon's settings, grants, modes and releases
                           included, wherever they are, Jhon's source
                           checkout unless it is the project (a linked
                           worktree of it writes only its own files and
                           the git common dir), and every PATH
                           folder outside the project, also inside a
                           writable folder: the folders with the
                           toolchains' programs (go's and cargo's bin,
                           rustup, mise's installs and shims) and mise's
                           state, with the configs it trusts, are the
                           owner's to open with sandbox.allow_write. While
                           the settings file (JHON_SETTINGS, else
                           $XDG_CONFIG_HOME/jhon/settings.toml or
                           ~/.config/jhon/settings.toml) or the state folder
                           with the grants and the modes ($XDG_STATE_HOME/jhon
                           or ~/.local/state/jhon) lies in a writable folder,
                           or is reached through one, a command could
                           replace it and turn the sandbox off or grant
                           itself: run runs nothing and exits 126 with the
                           fix. Jhon's folder (not a link) bound read-only
                           directly inside a writable folder (the project,
                           $TMPDIR, a cache or a sandbox.allow_write folder)
                           is kept, a JHON_SETTINGS file in it too: the
                           kernel refuses to move a mount point. The same while
                           JHON_SETTINGS is not an absolute path outside
                           /proc. $TMPDIR
                           is bound only under /tmp, /var/tmp, the home or a
                           sandbox.allow_write folder, and not inside a
                           hidden folder or one of Jhon's; any other value,
                           and one that is or passes through a link,
                           becomes /tmp for the program. No writable area
                           (the project's folders, <root>-worktrees
                           included, a sandbox.allow_write folder, $TMPDIR,
                           /tmp, a cache or store, Jhon's telemetry folder)
                           is bound when it is or passes through a link
                           (read with lstat from / down; only the home's
                           own way as $HOME is written, as /home ->
                           /var/home, is the owner's; a link elsewhere
                           that leads to the home is a link): name its
                           real path (/mnt/data, not ~/data); status,
                           doctor and the note on a refused write there say
                           so. Each area bound, writable or read-only, is
                           opened last, from / with no link followed
                           (openat2), checked on its descriptor (still a
                           folder, or a file; a writable one not /, the home
                           or above it) and handed to bubblewrap as one
                           (--bind-fd, --ro-bind-fd), which closes it before
                           the program starts: a folder swapped for a link
                           after the checks (by a run in another project
                           that can write a folder on its way) is not
                           followed, the mount is the folder checked, and
                           one swapped or gone before the open refuses the
                           run (exit 126, the folder, what changed and the
                           fix). A writable area is opened only through the
                           path its checks judged, and the project's top only
                           once it is the folder the run works in or one
                           above it (with --project, the folder the value
                           names, no link on it: pass the real path), both
                           compared on the disk, not by name; and every
                           descriptor jhon inherited above 2 is closed for
                           the program. bubblewrap still resolves each
                           mount's paths again, so the program starts through
                           jhon sandbox enter, an internal step bubblewrap
                           runs from jhon's own program: inside the sandbox
                           it checks that / is read-only, each mount is
                           the folder checked (device and inode, a mount
                           root, read-only where it should be) and each
                           hidden path the empty tmpfs or null device that
                           hides it, else runs
                           nothing and exits 126 (<folder> is not the folder
                           Jhon checked (it changed while bubblewrap mounted
                           it), so nothing was run; fix: run the command
                           again), then becomes the program with its argv
                           and environment unchanged. When bubblewrap itself
                           refuses (bwrap: Race condition binding dirfd,
                           exit 1) a supervised run keeps its line and adds
                           that a folder changed while it mounted, so nothing
                           was run: only when jhon sandbox enter never
                           signalled (on a pipe the program never holds)
                           that the program starts, never from the
                           program's own output. A --project value, the hook's included,
                           and the project status names are taken only as
                           the folder they name with no link on it,
                           compared on the disk by device and inode. Without openat2 (Linux before 5.6), or
                           where a seccomp filter refuses it, run runs
                           nothing and exits 126 with the fix, never binding
                           by path. A cache or store of the default list under
                           the home (~/.cache, ~/.gradle, ~/go/pkg and the
                           others above, and one a variable names under the
                           home) that holds a PATH folder outside the
                           project, at any depth, is not bound writable
                           either: a command could rename a folder around
                           the PATH folder and put its own program there;
                           status and doctor name it with the fix (move the
                           tool's bin out of the cache, or take it off
                           PATH). /tmp and $TMPDIR are not judged so. A
                           writable area inside another one (the
                           project, /tmp, another writable area) takes no
                           mount of its own: it is writable there already;
                           one inside a folder the sandbox keeps read-only
                           there (a PATH folder in a cache) keeps it. While
                           a sandbox.allow_write folder holds Jhon's
                           release (~/.local/share/jhon and where current
                           leads), a jhon program and where it leads, the
                           source checkout or Jhon's protected files where
                           a command could rename a folder around them, or
                           is or holds a PATH folder outside the project or
                           the folder a link in one leads to (as
                           ~/.local/bin/claude leads into
                           ~/.local/share/claude), run runs nothing and
                           exits 126 with the fix:
                           name a concrete subfolder such as
                           ~/Projects/<repository>. The project is
                           read from the disk and no git runs:
                           core.worktree, config includes and GIT_*
                           variables are not followed, and a .git file or a
                           listed worktree counts only when the other side
                           points back at it. --project <folder> pins the
                           project instead of walking up from the working
                           directory, which need not be inside it: an
                           absolute folder that exists and is not /, the
                           home or one above it, whose other folders still
                           come from its own .git; a command that removed
                           the project's .git then opens no enclosing
                           repository at the next start. The credentials are not
                           there: ~/.ssh, ~/.gnupg, ~/.aws, ~/.config/gh,
                           ~/.config/gcloud, ~/.netrc, ~/.git-credentials,
                           ~/.docker/config.json, ~/.kube, ~/.npmrc, cargo's
                           token, the runtimes' auth files, ~/.Xauthority,
                           the SSH agent socket, and the snapshot folders
                           (/.snapshots, /home/.snapshots, ~/.snapshots,
                           /timeshift, /run/timeshift). $XDG_RUNTIME_DIR and
                           /run/user/<uid>, whether or not the variable
                           names it, are private empty folders (mode 0700),
                           so the session bus, the keyring, the desktop's
                           sockets and docker's and podman's (unless
                           sandbox.docker is true) are not there, nor is any
                           other docker or podman socket: /run/docker.sock,
                           /var/run/docker.sock, /run/podman,
                           /run/containerd, ~/.docker/desktop and
                           ~/.docker/run, and every unix socket DOCKER_HOST,
                           CONTAINER_HOST or a docker context names (the
                           scheme in any case, a query string ignored);
                           nor are
                           tmux's, X11's, ICE's and the pi harness's
                           (gentle-pi) socket folders under /tmp, the
                           sockets of a pane manager under ~/.config whose
                           API runs commands in its panes, the system bus
                           (/run/dbus) and sshd's local socket
                           (/run/ssh-unix-local).
                           GH_TOKEN,
                           GITHUB_TOKEN, GH_ENTERPRISE_TOKEN,
                           GITHUB_ENTERPRISE_TOKEN, SSH_AUTH_SOCK,
                           GIT_ASKPASS, SSH_ASKPASS and the clouds' keys,
                           tokens and passwords (AWS_ACCESS_KEY_ID,
                           AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN,
                           AWS_SECURITY_TOKEN,
                           AWS_CONTAINER_AUTHORIZATION_TOKEN,
                           AWS_BEARER_TOKEN_BEDROCK,
                           GOOGLE_OAUTH_ACCESS_TOKEN,
                           CLOUDSDK_AUTH_ACCESS_TOKEN, AZURE_CLIENT_SECRET,
                           AZURE_CLIENT_CERTIFICATE_PASSWORD,
                           AZURE_PASSWORD, AZURE_STORAGE_KEY,
                           AZURE_STORAGE_CONNECTION_STRING,
                           AZURE_STORAGE_SAS_TOKEN, ARM_CLIENT_SECRET,
                           ARM_ACCESS_KEY, ARM_SAS_TOKEN,
                           ARM_CLIENT_CERTIFICATE_PASSWORD,
                           GOOGLE_CREDENTIALS,
                           AWS_CONTAINER_CREDENTIALS_FULL_URI,
                           AWS_CONTAINER_CREDENTIALS_RELATIVE_URI) are
                           unset; AWS_PROFILE and AWS_REGION stay. The file
                           AWS_SHARED_CREDENTIALS_FILE, AWS_CONFIG_FILE,
                           AWS_WEB_IDENTITY_TOKEN_FILE,
                           GOOGLE_APPLICATION_CREDENTIALS,
                           CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE,
                           CLOUDSDK_AUTH_ACCESS_TOKEN_FILE,
                           AZURE_FEDERATED_TOKEN_FILE,
                           AZURE_CLIENT_CERTIFICATE_PATH or
                           ARM_CLIENT_CERTIFICATE_PATH names (absolute, ~/,
                           or relative to the folder the program starts in)
                           is hidden, as ~/.aws is: an empty read-only file
                           stands in its place, so a write to it fails and
                           the note names the variable. No
                           network isolation: abstract unix sockets stay
                           reachable (closing them takes a network
                           namespace). The program runs in a PID namespace
                           of its own, with its own /proc: when it ends,
                           every process it started inside the sandbox ends
                           with it, one it detached (setsid, nohup, a
                           double fork, a daemon) too, and the runtime's
                           stop and --die-with-parent end them all; jhon
                           sandbox run itself ends when the process that
                           started it ends, killed or not (a pi child, a
                           shell), and the line with it; a
                           container started through the docker socket
                           (sandbox.docker true) is the docker daemon's,
                           outside the sandbox, and outlives it. While a
                           sandboxed command that can write a project runs,
                           a line of that project that would run outside
                           the sandbox (git, gh, docker,
                           sandbox.deploy_tools) waits up to 3 s, then
                           runs nothing and exits 126 with a note; while
                           such a line runs, a sandboxed command that can
                           write what it reads waits the same, then is
                           refused the same way. A line that puts anything
                           in the background (&, a coprocess) never runs
                           outside the sandbox: it would outlive its record.
                           Each run is recorded under Jhon's state folder
                           (sandbox-runs, hidden in the sandbox) until it
                           ends; a record that cannot be read or written,
                           or a lock on it held past 3 s, refuses the run.
                           When its output is not a terminal (a runtime's
                           call), jhon stays the program's parent: a
                           failure whose output says a path is read-only
                           (Read-only file system) ends with one line on
                           stderr, the sandbox refused a write to <path>
                           (the file a shell's redirect named, after the
                           shell's own name; a relative one as written,
                           said to be relative to the folder the command
                           wrote from), which exists (or does not exist),
                           then why: no
                           folder the sandbox opens for writing holds it
                           (sandbox.allow_write opens it, or a folder that
                           holds it, from the next command), a
                           sandbox.allow_write folder that does not exist
                           and Jhon did not create (and why), a PATH folder
                           (sandbox.allow_write does not open it), Jhon's
                           or the runtimes' own files (no setting opens
                           them), a path the sandbox hides (no setting
                           opens it; whether it exists is not said), or a
                           folder the sandbox opens for writing (the file
                           system itself refused it); a file directly in
                           the home (~/.bashrc), the home itself and a path
                           outside it get no setting: no setting should
                           open them, and the owner decides; control
                           characters in the path are written as \xHH or
                           \uHHHH; and that is a stop:
                           tell the owner the path and why, never write it
                           elsewhere; a failure of a line that holds git
                           with a network subcommand or gh ends with one
                           line, git over SSH and gh run outside the
                           sandbox only on a line of their own, with no
                           pipes, $(…) or other commands: run it alone, as
                           in git -C <dir> fetch origin main, or, when the
                           line was kept inside for another reason, git
                           over SSH and gh ran in the sandbox, not outside
                           it: <why>; fix: <fix> (its git works in a folder
                           neither in the project nor in a git repository
                           inside a sandbox.allow_write folder, a link on
                           the way, a check below refused it; a line
                           already alone is told what it holds; a line
                           whose leading cd names its folder with a ..
                           part is given the line with the folder's
                           absolute path, which runs outside); any exit but
                           a signal's (129 to 192), a success too, and a
                           program's own above 192 (aws's 253 on "Unable
                           to locate credentials"), of a line that holds
                           one of sandbox.deploy_tools ends after those
                           with one line: <tool> ran in the sandbox, not
                           outside it: <the word that kept it inside and
                           why>; fix: <the line rewritten, or quote it>,
                           as in aws ran in the sandbox, not outside it:
                           the line also runs tail, and aws runs outside
                           the sandbox only on a line of its own; fix: run
                           it alone, as in aws s3 ls; where Jhon cannot
                           name the word, <tool> runs outside the sandbox
                           (sandbox.deploy_tools) only on a line of its
                           own, called by its name, with no pipes, ;, $(…),
                           ~, $VAR or VAR=value in front, or other
                           commands: run it alone, as in <tool>
                           <arguments>, and pass settings as options
                           (--region, --profile), not variables (<tools>
                           run ... of their own for two or more); with
                           sandbox.docker off, any exit but a signal's
                           whose output says docker cannot reach its
                           daemon ends last with one line saying the
                           sandbox hides the socket, so this says nothing
                           of whether Docker runs, that a docker line of
                           its own in the project runs outside, and that
                           jhon settings set sandbox.docker true shows it;
                           and with telemetry on each run
                           records a jhon.sandbox event (its profile, work
                           or unsandboxed, and the exit code). A run with
                           sandbox.deploy_tools set and not on a terminal
                           carries them through Jhon's bridge (T286):
                           inside the sandbox each listed tool a line of
                           its own would run outside is a shim, so a
                           script's call of it (by its name, its path, from
                           Python or node) runs the real tool in a sandbox
                           of its own with the same view (its bubblewrap
                           started with a fixed environment of the run's,
                           the call's variables given only inside), judged
                           first as its line of its own would be, with the
                           mode and grants of the run's project wherever
                           the call was made, where nobody can be asked (an ask is refused, naming the grant;
                           an argument that reaches a credentials file, or
                           the file a cloud tool's *_FILE variable names,
                           is refused in every mode). A call the agent's
                           line itself writes, word for word, is judged
                           once: what pre-tool decided for that line (the
                           owner's yes to its ask, a mode, a grant) holds
                           for it in that run, and is not asked or
                           refused again; the hard line still refuses it.
                           Each call is recorded in bridge.jsonl in Jhon's
                           state folder: its subcommand and its options'
                           names, never a value, its output or its
                           environment (jhon audit lists a session's).
                           A call of aws, cdk or sam gets the owner's AWS
                           credentials (T286 S3a, S3b) when the owner's AWS
                           CLI is installed where a line of its own runs it,
                           the owner has an AWS config or shared
                           credentials file, and its profile is listed in
                           sandbox.deploy_profiles (with none listed the
                           calls run without credentials and the note says
                           how to list one; a profile not listed is refused
                           with the jhon settings set command the owner
                           runs): its sandbox gets a generated AWS config,
                           per listed profile only its region and
                           credential_process = jhon sandbox credentials
                           --socket <the call's socket> <profile>, and an
                           empty credentials file; the profile is the
                           call's --profile, else (cdk) the one its
                           cdk.json or ~/.cdk.json names, else the
                           script's AWS_PROFILE, else default; when the
                           tool first asks, the run
                           gets that profile's credentials outside with aws
                           configure export-credentials, in the owner's
                           environment, keeps them in memory for the run
                           (fetched again 5 minutes before they expire),
                           and hands them only to a process of that call's
                           sandbox asking for that profile; a permanent key
                           is exchanged outside for a one-hour session (aws
                           sts get-session-token), and when the exchange
                           fails the tool gets none, with the fix (direct
                           IAM calls fail without MFA with that session).
                           The script's own process never gets them in its
                           environment, its home or its sandbox; the tool
                           the bridge starts gets them, and so does any
                           program that tool runs. For aws those come from
                           a trusted PATH, with a private empty HOME and
                           PYTHONNOUSERSITE=1: its environment is an
                           allowlist (the locale, TERM, TZ, COLUMNS, LINES,
                           NO_COLOR, the AWS_* profile, region, output and
                           retry settings), every other variable dropped
                           and named in the note. For cdk and sam they
                           include the project's own code (cdk.json's app,
                           the build sam sync runs), which can write a
                           value into the project or send it over the
                           network, which the
                           sandbox leaves open: they keep the script's
                           environment less the loader, interpreter, pager,
                           proxy and CA variables. What the tool prints of
                           the credentials on stdout and stderr, in exact
                           forms (as they are, base64- or URL-encoded), is
                           replaced by [jhon: a credential the bridge
                           handed was removed]; nothing else is. Such a
                           call is refused with --endpoint-url, --ca-bundle
                           or --no-verify-ssl or any prefix of them (the
                           CLI takes abbreviated options), with --profile
                           abbreviated or given twice, with any other
                           abbreviated global option of aws's (fix: write
                           it in full, as --output), with an option before
                           the operation that is none of aws's global
                           options, and for a call that prints or mints
                           credentials, tokens, key material or signed URLs
                           (a deny list built from the installed CLI's data
                           by name and by output shape on the day it was
                           read, aws-cli 2.37.9: aws sts assume-role, aws
                           s3api create-session, aws ecr
                           get-login-password, aws s3 presign, aws ec2
                           create-key-pair, …; cdk bootstrap --trust,
                           --trust-for-lookup or --template; sam pipeline
                           bootstrap and pipeline init --bootstrap; it can
                           miss a call, and a call AWS adds later is not on
                           it). A brokered
                           aws runs with a private home and no user site:
                           install the AWS CLI system-wide or with its
                           bundled installer; one whose script sets AWS
                           credentials of its own gets none of the owner's.
                           cdk's and sam's own options (T286 S4; cdk's
                           those of aws-cdk 2.1149.0, read from its
                           source; sam's as Jhon knows them, not checked
                           against an installed sam): a brokered cdk call
                           is refused with an --app, --build or --plugin
                           other than the one the call folder's cdk.json
                           names, with --proxy or --ca-bundle-path, with
                           cdk docs --browser and with cdk refactor
                           --role-arn (a role the CLI assumes itself), in
                           any form cdk's yargs reads (-a, --app=,
                           camelCase, grouped letters; a count or boolean
                           takes a following true or false); an option
                           before the subcommand that is none of its global
                           options, a -- there, and a first word that is
                           none of cdk's commands refuse a cdk or sam call
                           (fix: write the command right after the tool).
                           A cdk.json or ~/.cdk.json, a samconfig.toml,
                           .yaml or .yml (in the call's folder or the
                           template's), or the file sam's --config-file
                           names, that changed while the run ran, or that
                           is no regular file of at most 1 MiB (a FIFO, a
                           device), refuses the call: the bridge reads the
                           file's change time, which a script cannot set
                           back, and opens it without blocking; it cannot
                           tell a file an earlier line wrote, nor the code
                           the app runs. A HOME that is not the run's (a
                           relative one taken from the call's folder, as
                           node does) and holds a .cdk.json refuses a cdk
                           call. From SAM CLI v1.174.1's source, the sam
                           subcommands that need no credentials (build,
                           every sam local one, pipeline init) and sam
                           init run without the owner's credentials, and
                           so does sam sync with --use-container (or
                           use_container in its samconfig); the note says
                           so (that sam local's containers get the
                           credentials as variables, and what sam build's
                           containers get, come from files of sam's not
                           read: UNVERIFIED). --role-arn elsewhere (it is
                           CloudFormation's), --context, --output,
                           --require-approval, --region, --config-env,
                           --s3-bucket, --resolve-s3, --parameter-overrides
                           and --signing-profiles pass. A line that runs
                           the project's own cdk (npx cdk, npm exec, npm
                           run <script> whose script runs cdk, pnpm,
                           yarn, bunx, a script that runs
                           node_modules/.bin/cdk, node <its bin>, …) runs
                           the trusted cdk (the one on PATH, outside the
                           project) in the copy's place, through the
                           bridge and with every rule above, as cdk by its
                           name, when node starts the copy (the first node
                           on PATH: a program installed outside the
                           project, not a dispatcher shim such as mise's,
                           volta's or asdf's, which disables this and the
                           note says so) and the bridge hands the call the
                           owner's credentials (a profile
                           sandbox.deploy_profiles lists, no AWS
                           credentials of the script's own); the note says
                           so once, with both versions when they differ,
                           and a trusted cdk too old for the project's
                           assembly gets one line after its own error.
                           Otherwise the copy runs as it did before, with
                           none of the owner's credentials (a script's own
                           keys remain its own), and the line's note says
                           which call ran it, why, and the fix. With sandbox.docker on, a brokered cdk
                           deploy, watch or publish-assets, or sam deploy,
                           package or sync, adds to the note that docker
                           may now be logged in to ECR for 12 hours and
                           that docker logout <account>.dkr.ecr.<region>
                           .amazonaws.com ends it (the bridge cannot see
                           whether the stack has image assets).
                           Such a run ends with one
                           note, the deploy note's words: <tool> ran in the
                           sandbox, not outside it (through Jhon's bridge:
                           N calls, each in a sandbox of its own): <why>;
                           fix: <fix>; then what the line's judgement
                           covered, the bridge handed credentials for
                           profile <p> to <tool> <subcommand> (N times),
                           what the calls ran without, and what the bridge
                           refused, each with its fix;
                           a refused call says so on its stderr too: jhon
                           sandbox: the bridge refused <tool> <subcommand>:
                           <why>; fix: <fix>. The
                           runtimes' --profile unsandboxed runs <shell> -c
                           <line> with no sandbox when jhon sandbox profile
                           names the line unsandboxed and the shell, git,
                           gh, ssh, docker, docker-compose and each of
                           sandbox.deploy_tools are not files a sandboxed
                           command may write (the owner's environment kept:
                           DOCKER_HOST, the docker context, AWS_PROFILE),
                           but PATH: the line gets PATH without the
                           project's folders and every folder a sandboxed
                           command may change, so a program planted there
                           is never what git, gh, docker or a deploy tool
                           runs by its name; anything else runs with the
                           work profile. Its git runs with the repository's
                           hooks, ssh command, fsmonitor and credential
                           helpers overridden (GIT_CONFIG_COUNT entries
                           after the owner's own: core.hooksPath=/dev/null,
                           core.sshCommand=ssh, core.fsmonitor=false,
                           credential.helper reset then the owner's global
                           and system helpers, the ext, fd and file
                           transports off, no submodule recursion, no gc or
                           maintenance in the background (gc.autoDetach and
                           maintenance.autoDetach false), and
                           hook.<event>.enabled=false for every hook event,
                           which also stops hooks named in the
                           configuration, hook.<name>.command), and
                           GIT_CONFIG_PARAMETERS unset. It runs outside only
                           while every key the repository's own
                           configuration sets (its config and config.worktree
                           and what they include) is on an allowlist: the
                           format keys of core and extensions, core.hooksPath
                           (overridden), a remote's url and pushurl (no
                           <transport>:: helper), fetch, push, tagopt and
                           prune, a branch's merge and rebase, its remote
                           and pushremote judged as a url, user.name,
                           user.email and
                           user.signingKey, commit.gpgSign, tag.gpgSign,
                           gpg.format, gpg.ssh.allowedSignersFile,
                           init.defaultBranch, pull.rebase and pull.ff (not
                           interactive), push.default,
                           push.autoSetupRemote, fetch.prune, and Jhon's
                           merge gate with its own values; a repository that
                           sets any other key (http.cookieFile, http.proxy,
                           url.*.insteadOf, include.path, a filter, core.
                           worktree, a key git adds later), or whose
                           configuration git cannot list, runs the line with
                           the work profile; so does a line whose git
                           folders (the git dir and the common dir) lie
                           outside the project (or the sandbox.allow_write
                           repository the line works in, which must also
                           be, with no link followed, the folder Jhon
                           judged), or hold a link, a file git
                           writes that is hard-linked (objects aside) or
                           anything but a folder or a regular file (a FIFO
                           git would wait on), as git would write through
                           it outside the sandbox, and one whose git
                           folder names, as git prints them, are not
                           exactly two absolute paths with no white space
                           around them, and one with a folder (its working
                           folder, the repository, a cd or -C folder, the
                           one a clone writes in) that, opened as git reaches
                           it with no link followed, is not the folder Jhon
                           judged inside its root (moved or made a link
                           after Jhon read it). Such a line says why on
                           stderr first.
                           A caller whose
                           stdout and stderr are one file (2>&1) gets the
                           program's output as one stream, in its order. In the
                           work profile uv's tools go to
                           $XDG_CACHE_HOME/jhon/sandbox/uv-tools (UV_TOOL_DIR
                           and UV_TOOL_BIN_DIR, unless already set);
                           ~/.local/share/uv stays read-only, and
                           JHON_IN_SANDBOX=1 marks what runs inside (jhon
                           sandbox status). bubblewrap is
                           taken only from a PATH folder outside the
                           project and every folder the sandbox opens for
                           writing. It always sandboxes, whatever
                           sandbox.mode says: where no such bubblewrap or
                           no user namespaces are there, or on macOS and
                           Windows, it runs nothing, says why and the fix
                           on one line, and exits 126; 2 on a usage error
  jhon sandbox profile [--project <folder>] -- <command>
                           how the runtimes run a command line with
                           sandbox.mode on: unsandboxed when every program
                           on it is git with a network subcommand (fetch,
                           pull, push, ls-remote, clone, remote update) and
                           only listed options, working inside the project,
                           or inside one git repository in a
                           sandbox.allow_write folder the sandbox opens for
                           writing, named with no link on the way, which
                           then counts as the project for git and gh, run
                           in it or named there (not for docker or
                           sandbox.deploy_tools), with no .. in its folders
                           (a project folder's .. may not follow a link)
                           (the working directory, a leading cd <folder> &&
                           whose folder has no .. part, its -C folders and
                           a clone's new folder), or gh with a listed
                           subcommand (not auth, extension, alias, config
                           or a name gh does not know) that runs no git,
                           reads no local file and downloads nothing, or
                           docker or docker-compose (the owner's deployment
                           tool, volume mounts not judged) but docker
                           login, logout and context create, use, rm,
                           update, import and export, or a program
                           sandbox.deploy_tools lists (the owner's deploy
                           tools, such as aws or cdk, by its bare name, any
                           arguments: on a line bash or sh runs, an
                           unquoted pattern (* ? […]) or brace in them
                           too, which run outside passed as written,
                           unless a pattern names a file where the line
                           runs), and the line redirects to no file;
                           work for any other line, for one that puts
                           anything in the background (&, also in a
                           subshell, or a coprocess),
                           and for one it cannot read or whose words the
                           shell would still rewrite (a $, a backtick, an
                           unquoted glob or brace but a lone {word} such as
                           gh's {owner} outside zsh, an unquoted ~ that
                           names a home folder; a single-quoted word,
                           or a double-quoted one with no $ or backtick, is
                           literal: --format '{{.Names}}'). git over SSH,
                           gh, the owner's docker and deploy tools cannot
                           run inside the sandbox (~/.aws, ~/.kube and
                           ~/.config/gcloud are not there), and a work line
                           that holds them ends with a note saying so (jhon
                           sandbox run); the guards judge these lines as
                           any other.
                           --project as for run. exit 0, 2 on a usage
                           error
  jhon sandbox status [--json] [--project <folder>]
                           sandbox.mode (on or off: whether the runtimes
                           sandbox the model's commands; on by default on
                           Linux where one empty sandbox starts, off
                           elsewhere), whether the sandbox
                           can run here (one empty sandbox is started with
                           the bubblewrap and the options run uses, so one
                           older than 0.5.0 or without --bind-fd and
                           --ro-bind-fd cannot, as for jhon doctor, nor
                           can a kernel without openat2), and
                           the reason and the fix when it cannot; a probe
                           that does not end within 5 s is no verdict: the
                           mode stays on and commands are wrapped as usual,
                           failing with bubblewrap's message if it cannot
                           start; and the
                           project a run from here gets (the folder that
                           holds .git, or none in no repository; with
                           --project, that folder); --json: mode,
                           mode_source (default or settings), mode_reason
                           (why the default is off on Linux: the reason
                           and the fix, else ""), can_run, reason, fix,
                           timed_out (the probe did not end in time;
                           can_run stays false), inside, project ("" for
                           none), and missing_allow_write when a
                           sandbox.allow_write folder does not exist and
                           no writable folder holds it: each folder,
                           create (the next sandboxed command creates it)
                           and why Jhon will not, which the line also says,
                           as when run itself would run nothing here (its
                           reason and fix) (jhon doctor warns of each it
                           will not create); unused_write_areas: each
                           writable area not used as it is or passes
                           through a link (name, path, link, real, the path
                           to name instead) or, a home cache or store,
                           holds a PATH folder (path_folder), which the
                           line also says;
                           run_refused: why run runs nothing here for
                           Jhon's own files, with the fix, which the line
                           also says (jhon doctor: a problem with the mode
                           on, else a warning);
                           --project as for run; exit 0, 2 on a
                           usage error. Run inside Jhon's sandbox
                           (JHON_IN_SANDBOX=1), where another cannot
                           start, it probes nothing: it says so and that
                           jhon sandbox status outside it gives the real
                           state, and --json has inside and can_run true
                           and the owner's mode, else on. With
                           sandbox.mode on it also counts the Bash deny and
                           ask rules in Claude Code's settings (the user's
                           ~/.claude/settings.json or CLAUDE_CONFIG_DIR's,
                           and the project's .claude/settings.json and
                           .claude/settings.local.json): Claude Code matches
                           them against the wrapped command, so they do not
                           apply to sandboxed commands; the line ends with a
                           warning when there are any or a file could not
                           be read, never with a rule's text, jhon doctor
                           warns the same, and --json has claude_bash_rules:
                           deny, ask, unreadable
  jhon review freeze [--base <ref>] [--change <name>] [--json]
                           a review's frozen candidate: the merge base of HEAD
                           and the base (the change's base by default), the
                           working tree as a git tree, and the subject hash of
                           their diff, every active change's folder left out, as
                           start and record freeze; the same bytes give the
                           same subject, so each facet freezes for itself
                           An empty diff is refused (exit 2) with the
                           repository's worktrees that hold changes: freeze
                           from the change's worktree
  jhon review start [--base <ref>] [--change <name>] [--json]
                           the native Prism review: one freeze (every active change's folder
                           left out of the subject) and, per facet the diff
                           calls for, a tool-less prompt with the facet's
                           instructions, the diff and every changed file
                           inline, its routing key prism-<facet>, the active
                           profile's pi model and thinking (model_source:
                           profile-agent, profile-tier or agents.yaml), its bytes and
                           estimated tokens; over ~100K tokens it prints the
                           subject, the base, facets_due and why (fallback),
                           exit 0: the prism-<facet> agents review it. On a
                           tree that is not committed it notes on stderr that
                           the review could not be confirmed later. With
                           --base the commit the change's full review names
                           (reviewed:), it is a confirmation: only the diff
                           since that commit, what a merged default branch
                           brought left out, the full review's correction
                           set carried (corrections); over ~100K tokens it
                           exits 1: a full review is due
  jhon review refute --subject <hash> < facet-results.json
  jhon review validate --subject <hash> < refuted.json
                           the challenger's prompt for the facet findings, and the
                           arbiter's for those the challenger did not refute,
                           with its routing key (prism-challenger,
                           prism-arbiter) and model, effort and
                           model_source as start gives each facet; over ~100K
                           tokens, fallback names the role's agent
  jhon review record --subject <hash> < results.json
  jhon review record --subject <hash> --facet <answer>... [--challenger <answer>] [--arbiter <answer>]
                           checks the facet, challenger and arbiter answers,
                           reduces them and writes the change's review-prism.md
                           with facets:, verdict:, subject: and base:, and
                           reviewed: <commit> when the tree is committed and
                           no facet was unavailable; it holds while a fresh
                           freeze gives that subject, and past a fix through
                           a confirmation (--base <reviewed commit>), written
                           into the same record as its ## Confirmation:
                           confirmed: pass when the fix brings no confirmed
                           severe finding and the arbiter's resolutions
                           resolve every finding of the full review's
                           correction set; a --base that is neither the
                           change's base nor its reviewed commit is refused
                           (exit 1), as is a rewritten history. Each
                           <answer> is an agent's answer as it returned it, a
                           file or the JSON: the facet agents' review
                           Each refuses (exit 1) a subject the candidate no
                           longer freezes to, and an answer it cannot read,
                           writing nothing
  jhon review run [--base <ref>] [--change <name>] [--timeout <seconds>]
                           the native Prism review in one call, for Claude Code: start,
                           each facet prompt through claude -p (no tools, one
                           turn, no session, no settings, the profile's Claude
                           Code model and effort for its routing key) all at
                           once, then the challenger and arbiter the same way,
                           then record; a failed
                           call (no claude, a non-zero exit, output that is
                           not its JSON, a timeout), SIGINT or SIGTERM stops
                           every call, records nothing, exits 1 and
                           names the prism-* facet agents as the fallback,
                           with the base, the subject and the record command;
                           so does a prompt over ~100K tokens
  jhon review close <id>... --fixed | --accepted --reason "<why>" [--in full|confirmation] [--change <name>]
                           closes a warning or a suggestion of the change's
                           review-prism.md once, under ## Closed, by a key of
                           its path and the code its location names: --fixed
                           only once that code changed, --accepted with why;
                           a later round reporting it on the same code drops
                           it (already_closed), a changed line brings it back,
                           and the reviewers' prompts carry the closed list.
                           Refused (exit 1, nothing written): a BLOCKER or
                           CRITICAL finding, an unknown id, an id both the
                           full review and its confirmation hold without
                           --in, a record with no reviewed: commit.
                           After a failed confirmation, start and record
                           refuse any further review (exit 1) and list what
                           it leaves disputed, unless the history was
                           rewritten or the fix is over the cap
  jhon audit --all [--since <n>d | <YYYY-MM-DD>] [--json] [--draft [<dir>] [--min <n>] [--refresh]]
                           every Claude Code session and Jhon pi session changed
                           since then (default 30d), audited in parallel and
                           aggregated: findings by check and severity, Jhon's
                           sessions apart, each sub-agent type's turns against
                           its mark (its cap, or 100 turns) and its token share
                           past it, each agent role's use of memory, CodeGraph
                           and the todo list summed, Jhon's sessions apart,
                           and the owner's dialogue summed, Jhon's sessions
                           apart; what the guards did to every session's
                           calls since then (friction, T275), counted as the
                           phase gate counts it (each tool call once; Jhon's
                           own folders, scratch folders and the SDK's copies
                           of pi sessions left out), per 100 tool results,
                           with the merges refused for no RED before GREEN;
                           the calls a mode let through, by class, from the
                           modes' log; the archives that ran with a delivery
                           note, by change, from their output
                           (archive_notes); and how that count differs from the
                           phase gate's (baseline: the stops as its own
                           classify counts them, its sessions as files, the
                           known differences); --draft: the findings repeated at
                           least --min times (default 2), grouped by check,
                           anchor, runtime, agent type and cause, one
                           <check>-<key>.md each under <dir> (default
                           $XDG_STATE_HOME/jhon/audit-drafts); an existing
                           draft is kept, --refresh rewrites only its counts
                           and its Evidence
  jhon audit <session-id|path> [--json | --html] [--context]
                           audit one Claude Code session's transcripts against
                           the behavioural rules (read-only); exit 0 clean or
                           suspect-only, 1 on a violation, 2 on an audit-error;
                           beside the timing it states the owner's dialogue
                           with the main thread, as statistics and never a
                           finding: the owner's answers, the responses, tool
                           calls and time each took until the session next
                           waited for the owner (median and maximum), the
                           ask-tool calls by their questions (1, 2, 3, 4 or
                           more), the turns that end in a question in
                           plain text with no ask-tool call (a lower bound),
                           and the owner's corrections: of the messages the
                           owner wrote, those that correct the agent, counted
                           by kind, keep-going ("sigue", "no pares", "por qué
                           paraste", "keep going", "don't stop"), never in a
                           message that answers a question (the last reply
                           ended in a question mark or called the ask tool),
                           repeat ("te dije", "otra vez", "te repito", "I told
                           you"), unrequested ("no te pedí", "eso no",
                           "sobreingeniería", "no hagas eso", "I didn't ask")
                           and decision ("no decidas", "pregúntame", "esa
                           decisión es mía", "ask me"), accents optional;
                           and, as statistics too, how each agent role (the
                           main thread as the orchestrator, each sub-agent by
                           its type) used the integrations: its launches, those
                           with a memory read and with a memory write, its
                           CodeGraph calls against its plain reads (read, grep,
                           find, ls, and a shell command whose first program,
                           after an optional "cd <dir> &&", is cat, sed -n,
                           head, tail, grep, rg, ls or find) with CodeGraph's
                           share, and its todo calls; the calls the
                           sandbox's bridge took while one of the session's
                           commands ran in its project (bridge.jsonl in
                           Jhon's state folder, T286): the tool, its
                           subcommand words and its exit or what refused
                           it, never an option, a value or an argument
                           (--json: bridged, only when there is one);
                           the archives that ran with a delivery note, by
                           change (--json: archive_notes, only when there
                           is one);
                           and what the guards did to its calls (friction,
                           T275): its tool results, each guard stop by the
                           phase gate's guard and class, each sandbox stop,
                           each hook timeout by the guard it names, each
                           ask and each call the owner's mode or grant let
                           through by class, each guard's note by guard
                           and class, never a stop, and the merges refused
                           for no RED before GREEN (a merge check not ready
                           for it, merges_refused_no_red); a stop is never
                           counted as what worked; --context prints the
                           context-use measurement; --html
                           prints the session as one self-contained page of the
                           dashboard component; --json and --view are cached in
                           the user cache dir (jhon/audit), keyed by the session
                           and every input the audit reads: a stale input means
                           a new audit
  jhon telemetry [--days <n>] [--json]
                           what Jhon recorded of its own decisions and runs in
                           the last n days (default 7, at most 30): each hook's
                           decisions and durations, the commands, test runs and
                           delivery checks, the sub-agents and how they ended,
                           the compactions, the latest refusals (read-only);
                           recorded only with integrations.telemetry on
                           (JHON_TELEMETRY=on|off overrides it)
  jhon mcp                 a read-only MCP server over stdio: audit and status;
                           the plugin jhon start loads runs it
  jhon dashboard [--port <n>]
                           a read-only dashboard on http://127.0.0.1:7480: the
                           release's dashboard component over the recent
                           sessions of every project, each one's audit built
                           when opened, and a Changes page; keys: j/k, Enter,
                           Esc, g h/s/c/u/m/t, ctrl+k to find, ? for all; Ctrl-C
                           stops it. On a port held by a dashboard proven
                           Jhon's, one from another release is replaced, one
                           from this release left to answer; anything else
                           is left running and said, exit 1
                           With components.dashboard=false, exit 1 with the
                           reason; a running dashboard can still be stopped
  jhon mutate <file> --find <text> --replace <text> -- <test command…>
                           the mutation witness: replace the one occurrence,
                           run the test, restore the file byte for byte, run it
                           again; exit 0 when the mutant fails and the restored
                           code passes, 1 otherwise, 2 on a usage error
  jhon mutate --restore    write back a mutation a killed run left in place
  jhon risk [--base <ref>] [--json]
                           the risk tier (passive, medium, high) of the change
                           against the default branch, with a reason per file;
                           openspec/config.yaml risk_rules overrides (read-only)
  jhon contract [--json]   the shell contract jhon-shell (shell/) must speak

{B}maintainer (needs the source checkout){Z}
  jhon validate            contracts are internally consistent
  jhon check               + rendered artifacts match the repo
  jhon sync                build a release from the committed HEAD, preflight it
                           (Go tests: nice -n 10, same xdist auto limit as
                           executions run)
                           (validation, settings.json without disableAllHooks),
                           switch ~/.local/share/jhon/current to it, install the
                           runtime projections from it; it pushes nothing and
                           takes no argument but --no-guard-compare. It
                           records the checkout it ran from in
                           ~/.local/state/jhon/install.json (in
                           $XDG_STATE_HOME/jhon when set), which a sandboxed
                           command cannot write: the installed
                           jhon works on that source outside a checkout unless
                           JHON_SOURCE names another. Only the runtimes on in
                           settings.runtimes (claude_code, pi) are installed and
                           checked; one off is skipped and its directory left
                           as is. A running dashboard proven Jhon's from
                           another release is restarted from the new one on
                           its port if components.dashboard is on
                           Before it builds, on your terminal, it
                           offers once to record what runs outside the
                           sandbox in each folder jhon start never saw (each
                           repository under sandbox.allow_write, with its
                           worktrees, and each project with Jhon state), so
                           their first start does not ask; it shows each
                           folder and how many files run there, asks [y/N],
                           and never asks again for a folder already
                           recorded; with no terminal it skips that in one
                           line, and inside the sandbox it never records.
                           Before the switch it judges your calls of the
                           last 7 days (at most 300, within 20 s) by the
                           installed release's guards and the new one's, and
                           lists each verdict that changed, stricter first,
                           with what allows it: a notice, the install goes on
  jhon sync [--no-guard-compare]
                           --no-guard-compare skips that comparison
  jhon publish             push the current branch to origin and mirror; refused
                           unless the tree is clean and HEAD is the active
                           release; it takes no argument
  jhon release pack [--version <v>] [--out <dir>]
                           the artifacts of the committed HEAD, Go tests
                           passed, stamped <v> (by default 0.0.0-dev+<commit>):
                           jhon-<v>-linux-<arch>.tar.gz (the archived HEAD but
                           shell/, and build/jhon) and jhon-shell-<v>.tar.gz
                           (shell/), each with its .sha256 and its SBOM
                           (.spdx.json), in --out (default
                           ~/.cache/jhon/artifacts); a commit with no shell/
                           is refused before the build
  jhon test [filter]       unit tests, then the rule coverage matrix

{B}notes{Z}
  init writes nothing. It reports the workspace root, the discovered
  projects with their test commands, whether openspec/config.yaml exists,
  and the root's VCS state; /jhon-ldd init is the only writer of that file. The framework's
  skills and agents are global and are never installed into a project.
`
