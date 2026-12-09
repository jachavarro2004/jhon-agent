# `jhon status --json`: the contract

Other programs read this output, so the fields below keep their names and
types. A change to one of them is a breaking change: update its readers in the
same commit. `test/ldd/status/status_contract_test.go` holds the fields to this list.

| Reader | File |
|---|---|
| jhon-shell rail LDD section and change detail (alt+j) | `shell/lib/ui/conversation/ldd-status.ts`, `shell/lib/ui/panels/jhon-panel-change.ts` |
| the dashboard's change state | `engine/internal/entry/dashboard/ldd.go` |

The change detail also reads `jhon risk --json` (`tier`, `reasons[{level, file, why}]`) for its risk row.

`jhon status` exits 1 when no single change is selected and still prints the
JSON (`ok: false`, `change: null`, `activeChanges`, `rankedChanges`); readers
use the JSON, not the exit code. A repository whose only active changes are
umbrellas (T37) has nothing to choose between: it exits 0 with `ok: true`,
`change: null`, `next: start-change` and the umbrellas listed.
With no change and no umbrella on the default branch, `next` is still
`start-change`, and the first note names the commands a small change starts
with: `git switch -c <name>`, then `jhon executions run` (T146g). In a
folder that is no git repository there is no branch to start on: the first
note says a change starts as its folder, `<changes>/<name>/tasks.md`, and that
git is initialised only with the owner's consent (T288).

| Field | Type | Meaning |
|---|---|---|
| `ok` | bool | a single change was selected, or nothing is in progress because every active change is an umbrella (`change` null) |
| `change` | string, null | the change's name |
| `directory` | string, null | its directory, relative to the repository; null for a change with no folder |
| `activeChanges` | array of string | only when no change is selected: the candidates |
| `rankedChanges` | array of string | only when no change is selected: the candidates that are not umbrellas, by pending work — pending tasks first, then the latest movement of `tasks.md` or the execution record, then name |
| `umbrellas` | array of string | always (after `route` for a selected change): the active umbrella changes, never selected by default (an `exploration.md` and nothing else, or `kind: umbrella` in `openspec/changes/<change>/.openspec.yaml`); an umbrella's `next` is `start-change`: split it into changes |
| `artifacts[]` | `{artifact, state, path}` | every artifact and its state; the human view lists only those written or owed; `[]` for a change with no folder |
| `tasks` | object | `total`, `completed`, `pending`, `allComplete`, `unchecked[]`, `slices[]` (each `name`, `total`, `completed`, `delivers`, `repo` (only for a slice with a `Repo: <name>` line, the workspace member it is in; see docs/ldd.md), `tasks[]`, and `outline`: true for a slice with no checkbox task yet), `slice` (the first slice with an unchecked task; null when none is open), `slicesDone` (slices with every task checked; an outline is not done), `current` (the first slice not done, an outline included; null when every slice is done), `next` (the slice after `current`, or null) |
| `next` | string | the suggested next phase; `merge` ends a change with no folder, which has nothing to archive; a change with a folder that alters behaviour on the standard route is at `verify` until a passing light verify of the tree its last run tested is on record; a change that alters no behaviour counts as applied only once a file outside its record differs from the base or is new, so one with nothing applied yet is at `apply`, never `archive`; on every route `next` is `archive` only where `jhon archive` takes the change: with its RED before GREEN on record (`tests.red_before_green`, a workspace member's included), or for a change that alters no behaviour while a file outside the layout's folder differs from the default branch; elsewhere it stays at `apply`, with a note naming the runs that record it |
| `notes[]` | string | notes, never refusals |
| `strict_tdd` | object | `value` (bool), `source`, `evidence`, `reason`, `notes[]` |
| `tests` | object, null | the last recorded run of the change's tests; `red_before_green` (bool): it passed after an earlier run of the change failed, its RED before its GREEN, or a workspace's members' runs did, read per member (`repos.<name>`, T223, T331) as each member's merge check reads them (`jhon archive` refuses only with none on record at all, and archives the rest with a note that states what was missing then, not these words, T337): every member the change names that owes one has its own RED before GREEN, one member's never standing for another's. A member owes one when the diff of its branch of the change alters behaviour (that branch read even when another is checked out; a member with no branch of the change owes none), or when its change cannot be read (its folder gone, a shallow clone hiding its base: the safe side); a member that has not joined is read the same way, so one that can be read and has no branch of the change, or alters no behaviour, owes none. A member that owes none needs none and holds nothing, and its own RED before GREEN counts only when no member owes one; an entry naming no listed member counts for nothing, and outside a workspace every `repos.<name>` entry does; a member's run stands in, `scope` `repos.<name>`, when the primary has none of its own. `tests` is null when the primary has no run of its own and the members' runs do not count as a RED before GREEN; the status note then names each member that lacks its own and its `jhon executions run <change> --repo <name>`, or, for a member whose change could not be read, why and what clears it (the owner's `jhon workspace join` for one whose folder is there, the folder back where `workspace:` lists it, or `workspace:` naming where it is now, for one whose folder is gone, which the join does not clear; the `git fetch --unshallow` that brings its base; or making it readable first); and when the record holds `repos.<name>` entries that name no member of the workspace, the note adds that they count again once the LDD config lists them under `workspace:`; `light_verify` (object, null, last): the newest light verify note (see the execution record) |
| `route` | object, null | `level` (standard or verified), `tier`, `lines`, `reasons[]`, `facets[]`, `slice`, `reviews[]`; null when the route cannot be read. Each review is `{review, by[], done, record?, why?, pending?}`: `pending` (T350) only for a Prism review due past a full review of a commit (`reviewed:` in review-prism.md), why and the command: the fix to confirm (`jhon review start --base <commit>`), a confirmation with verdict fail, a fix over the native cap or a rewritten history (a full review is due), or, after a failed confirmation, the findings it leaves disputed, one line each ("    - <name> <SEVERITY> <location>: <claim>", at most 10; `<name>` is what `jhon accept finding` takes) and the owner's `jhon accept finding` and `jhon accept round`; absent for a record of the older shape, which reads as before. An acceptance the owner recorded with `jhon accept` that the check applies is a line of `notes[]`: "<kind> of <change> at <subject>: accepted with `jhon accept` on <date>: <reason>" (kind data-access, finding or round) |
| `mode` | string | the owner's permission mode for the project (`jhon mode`): `normal`, `yolo`, or `super-yolo`; always `normal` in a folder that is no git repository, which is no project |
| `needs` | object, null | only for a selected change, after `mode`: what its record needs, `tasks`, `spec`, `proposal`, `design` (bool), and `why` with each one's reasons (`[]` when not needed); null without a route |
| `folder` | bool | only for a selected change, the last key but `archived` and `worktree_per_change`: false for a change with no folder, the one its branch names |
| `archived` | string | only for a selected change with a folder that the default branch as fetched holds archived while this checkout still has it active (T347), after `folder`: the default branch's name (`origin/main`, or `main` with no remote); `notes[]` then says "change <change> is archived on the default branch (<branch>): this checkout still has it active, but nothing of it is open", and pi's panel shows it archived, never its next step, nor as the session's change in another folder's place |
| `worktree_per_change` | bool | only when the layout's config sets `worktree_per_change: true`, the last key but `cleanup` and `workspace`: always `true` when present |
| `cleanup[]` | `{change, worktree, branch, merged, left[], commands[]}` | only when an archived change left a linked worktree or a local branch behind, the last key but `workspace` (T80b, T347): `worktree` (string, null) its path, `branch` (string, null), `merged` (bool) whether all of it is on the default branch or is the change's own record (what a main session's start removes), `left` why it stays when not, each what removing it would lose (`1 untracked file outside the change (src/x.py)`, `1 commit not on origin/main: <subject>`, `this session works in it`, `it is locked …`), and `commands`, what removes them: `git worktree remove [--force] <path>` (`--force` when it holds uncommitted files) and `git branch -D <branch>`; a path or branch that is not plain (ASCII letters, digits, `_ . / @ + : , -`, and `%` or `=` after the first character; any other character, a non-ASCII one too) is in single quotes, a quote inside as `'"'"'` and a backslash as `'"\\"'`, so the line is read literally in fish, bash, zsh and sh, and one holding a control or an invisible format character gets no command, the note naming it in words instead (T308). Each also stands in `notes[]`: "archived change <change> still has its worktree <path> and its branch <branch>, all of it on <default>: the next session start removes them, or now `…` and `…`", or "…, left: <why>; `…` and `…` would remove them and lose that". `jhon status` never runs them |
| `workspace` | object | only for a repository in a multi-repository workspace (T57), the last key but `members`: `role` (`primary`, or `member` of the primary its pointer names), `primary` (the primary's main worktree), `members[]` `{name, path, joined}`: every member the primary's LDD config lists (`workspace:`), `path` absolute, `joined` whether its pointer names this primary. Absent outside one. A listed member with no pointer, a path that is no git repository's top, a name that is not `[a-z0-9-]+`, and a pointer whose primary does not list this repository are notes, never refusals; see docs/ldd.md |
| `members[]` | `{name, ready, reasons[]}` | only for a selected change of a workspace's primary that has members (T57 slice 7), the last key: each workspace member a slice of its tasks.md names (`Repo: <name>`) or its record holds a run of (`repos.<name>`), in the config's order, and whether its delivery is ready as `jhon deliver check <change>` in that member judges it, with its reasons; `jhon deliver check --json` in the primary carries the same `members`. Absent for a change with none; see docs/ldd.md |

A change with no folder (T31) is selected on a branch that is not the
default one, in a project with `openspec/` at its repository's top level,
when the branch changes a file outside `openspec/` and no
`openspec/changes/<name>/` exists: `<name>` is the branch's name, a slash
naming a dash (`feat/small-fix` is `feat-small-fix`). Its record is its RED
and GREEN runs and the PR or commit text saying what was asked. With no
name given, it is selected when no change with a folder is active, and
also beside active changes with a folder, one or more, that the branch does
not name, none of which has uncommitted files or was touched by the branch's
own commits (T288): bare `jhon status` then selects it rather than the lone
other change or `select-change`. A change named on the command line, the
branch's own folder change, the one edited change and the one the branch's
commits touched are still selected over it.

An archived change's leftovers (`cleanup`) are read from the default
branch as fetched (the first of origin/HEAD, origin/main, origin/master,
main and master that exists): a change it holds in the layout's archive
directory (`<date>-<change>`) and not as active, never one archived on a
local branch alone; then the repository's local branches and its linked
worktrees, only in a project that is its repository's top level. A branch is the change's when it is the change's name, a slash
naming a dash, or ends with it after a slash or a dash
(`feat/shipping-cost`), and names no longer active change; never the
default branch. A linked worktree is the change's when its branch is, or,
when its branch names no change or its HEAD is detached, when its
directory is `<change>`, `<change>-<sha>` or lies in `<change>-worktrees/`.
What removes them, and when, is in docs/ldd.md ("An archived change's
leftovers").

## The execution record

`jhon executions run <change>` writes `execution-record.json` in the
change's folder, or, for a change with no folder, under
`$(git rev-parse --git-common-dir)/jhon/changes/<change>/`, so the tree is
never dirtied. A ready `jhon deliver check` writes every change's
`delivery.json` there, folder or not, so a check leaves the tree clean and
no commit only records it; one an earlier jhon wrote in the change's
folder is left as it is and still read. Besides the last
run's executions, the record keeps `history`: each earlier complete run as
`{timestamp, passed}`, the newest 20 (absent in a record written before it
existed, which reads as no RED known). A run that ran no execution is
neither a RED nor a GREEN (T278): it does not enter the history, and when
it is the last run, the newest run before it is read in its place, so a
RED before GREEN it follows still stands and none is made from it. The `--json` summary of a run ends
with `red_before_green`, as `tests` does here.

`jhon executions run <change> --affected` with no base is a unit's run
(T133): it selects what changed since the change's last complete,
undisturbed passing run, else since the commit the slice in progress
started from (the last commit on the branch that closed a slice of the
change in its tasks.md; the change's base before the first, T253), and says
which. Its record holds `unit: true` and `since` (that run's
`working_tree`, the slice's commit, or the base ref), and every record keeps `last_pass`, `{timestamp, working_tree}`,
the last passing run before it. All three are absent from a record written
before them, which reads as a wide run. A slice's close and `jhon deliver
check` refuse a record whose run was a unit's: they take `--affected
<base>` or a full run. A run given a base records `affected_from`, the
commit it measured from (the merge base of the base and HEAD, T278). A
record that holds no execution is the tested tree, with a note that no
test ran here and the PR's CI tests it, when that run was given a base,
was not a unit's and measured from the change's own base (`affected_from`
is the merge base with a default branch, origin/HEAD, origin/main,
origin/master, main or master, that is not HEAD itself): the change
selects no project's tests (a change of documents only), or leaves every
selected project's tests to the PR's CI. Any other record with no
execution (a unit's run, a full run with nothing to run, a run from
another base, a run where the change's base is HEAD itself because no
such default branch differs from it, a run of a change that edits the LDD
config, `<layout>/config.yaml`, since its base, committed or not, a
record with no `affected_from`) is refused, and the
refusal names the full run, `jhon executions run <change>`, which clears
it, but for a full run whose record says why it ran nothing (T316). A full
run with nothing to run records `unknown_projects`, the projects
discovery marks `unknown` that left it nothing (the refusal names
`test_command_override`), or, when discovery found no project with tests
(no test command, no code check, none unknown), `no_testable_project`:
`{base, at_base, exempt}`, the change's base (the merge base with a
default branch that is not HEAD itself), that base's projects with
something to run or unknown, read from the base's tree as git holds it with
its own LDD config and no program started on it (absent: none), and the
run's own `structurally_exempt` projects (absent: no project at all), or
`{base_unread, base_link, exempt}`, with why the base was not read (a link
under a name discovery reads, counts or walks, a link where the base
declares workspace members, its copy gone while it was read, a tree over
256 MiB, what git could not give) and, when a link did it, that link's
path.
Such a record is the tested tree, with a note that no project with tests
was found here nor at the base and how to declare a test command, when
`at_base` is absent and `base` is the change's base now; otherwise the
refusal names the projects the base has, or the base that moved or could
not be read. Neither field is in status's JSON; an `--affected` or unit's
run writes neither. A base that does not resolve, a diff git cannot read and a selection
that fails write no record at all. A unit's run that selects nothing leaves the record
as the last run wrote it; `tests.unit` appears here only for a unit's run.
The record also keeps `after_working_tree`, the working tree taken again
when the run ends: when it differs from `working_tree` the run is dirty,
and `jhon deliver check` never takes it as the tested tree (T146d). A
record with no `after_working_tree` (one an earlier jhon wrote) is not
taken either: the refusal says to run the tests again (T146e). Nor does a
later run reuse its passes, a unit's run measure from it (or from the
`last_pass` it kept), or a slice's close take its tree as tested: each needs
`after_working_tree` equal to `working_tree` (T146f).

In a multi-repository workspace the primary's record of a change also
keeps `repos`, each member's last run by name (`jhon executions run
<change> --repo <name>`, T57): `{working_tree, after_working_tree,
executions[], passed, complete}`. The primary's own run keeps it; `tests`
here is the primary's own run only. A record whose first run is a
member's holds `executions: null` and reads as no run. `jhon deliver check`
in the member reads its entry (docs/ldd.md). Absent with no member's run.

A uv-run pytest project is narrowed by pytest-testmon, whose record lives
in `~/.cache/jhon/testmon/`, one file per repository and project (T255):
keyed by the repository's git common dir and the project's path, so every
worktree of the repository, a new one per change, narrows from the same
record. When it is missing and the worktree has its own record from
before (keyed by its top level), a run copies that one in once; a dry run
reads it and writes nothing (T256). A run never
writes the record in place: it runs pytest-testmon on a private copy beside
it (`<record>.<pid>-<n>.run`), which replaces the record in one rename only when
pytest ran to its end (exit 0 or 1); a run cut, interrupted or failing
inside pytest leaves the record as it was, and of two runs at once the last
to finish wins (a record of other code only makes pytest-testmon select
more, never less). The record is 0644 whichever file it came from. A run
holds a lock on `<file>.lock` beside each file of its own while it runs;
the next run sweeps a copy or first-run file whose lock nobody holds (a
killed jhon's, the kernel having let it go), never one whose lock is held,
whatever its age or the pid in its name (a sandboxed jhon, in its own pid
namespace, sees the lock as a host run does), and a file with no lock (a
jhon's from before) only once it is over a day old. With no record (or one holding no fingerprints) an
affected run runs the project's whole test command once with
`--testmon-noselect`, into `<record>.<pid>-<n>.building`, renamed to the record
when pytest ran to its end; the dry run and the run name each such
project with how many test functions its test modules define, and in
`--json` its `projects[]` entry carries `first_run: {record, tests,
modules, deadline_minutes}` (`deadline_minutes` absent when `--timeout`
names the run's deadline).

A first run that is cut keeps every test it finished (T299): by its
deadline, a stop (SIGINT or SIGTERM to jhon) or a SIGKILL of jhon (a job's
stop: the run's watchdog, a process of jhon's own per run in a session of
its own, then gives every running command's whole process group SIGTERM,
then SIGKILL past the grace, whatever the shell, as a deadline does; the
shell's parent-death signal alone does not reach a command dash forks, nor
a command's own children). A command does nothing until the watchdog
acknowledged its group: the group's leader is jhon itself (`jhon executions
gate`, not a command of yours), which becomes the command in place only on
jhon's go, given once the watchdog keeps the group, so a jhon killed before
that leaves nothing running and no lock held. A group the watchdog refuses
is not run, and neither is any command of a run whose watchdog already
died: each fails with "the run's watchdog did not keep its process group".
A watchdog that hangs holds each command up to the command's deadline, then
the command fails, not run, with "the run's watchdog did not answer within
its deadline". Each command under a watchdog takes about 20-26 ms more
(starting jhon as the gate; measured at a load of about 5). pytest-testmon records every test
it collects at once, with no duration and a fingerprint that matches no
code, so a later run selects it until it has run, and writes the finished
tests in batches of 250 and on an interrupt raised in a test. Jhon's pytest
plugin (below) turns the cut's first TERM into that interrupt: at once in a
test's setup or call (that test is left out, and runs again), and in a
test's teardown or between two tests at the next test's start, where an
interrupt would have lost the batch since pytest-testmon's last write
(measured on 30 random cuts of 600 tests: each of the 23 by jhon kept exactly
the tests that finished). The cut's TERM is followed by a KILL after 30 s,
not 5, once the plugin is loaded; a second Ctrl-C kills at once (measured: a
first Ctrl-C ends the run in about 1 s, a second 0.1 to 0.2 s after it), and
the batch since the last write is then lost. A SIGKILL of pytest itself
keeps nothing of that run. The plugin replaces a conftest's own SIGTERM and
SIGINT handlers for the run. The file becomes the record when it is a sound
pytest-testmon record of regular files (a link, or one beside it, is never
kept, swept or published, and the run says it left it), with tests that
ran, more of them than the record holds, and its failures are not the
environment's; the run says `kept the record of 512 of 4,806 tests; jhon
executions prime --timeout <minutes> goes on from there`. A test that did not
run never counts as run. A file a killed jhon left is kept the same way by
the next run that sweeps (its lock is held by jhon's command too, so it is
never taken while that pytest lives), and the run says `its pytest-testmon
record is now what a run that was killed left beside it`; one with no lock,
or that is no sound record, is never kept. With such a partial record `jhon
executions prime` goes on from the cut: pytest-testmon on a private copy,
which runs the tests never run (and any a change since reaches) and, cut
again, keeps what it ran. The next `jhon executions run --affected`, with or
without `--timeout`, is never a wide one: pytest-testmon runs every test the
record holds as not run, those it marks failed and those the change reaches,
under the run's deadline, said before it starts (`its pytest-testmon record
is partial …`), and the estimate counts them; running more is the safe side.
A run that ends over a partial record keeps, as not run, every test the
record held so that pytest-testmon forgot in that run (a module it did not
collect), while the test still exists. A first run cut before
pytest-testmon wrote any test keeps none and leaves `<record>.cut`: later
runs run only the test modules the change touched and name `jhon
executions prime --timeout <minutes>`, which builds every missing record
and writes no execution record. A cut run on a whole record leaves it as it
was.

While a project's command runs, the run (and prime) writes a progress line
to stderr, never into `--json`'s document: the first after 30 s, then one
every 60 s (T299). For a pytest command, `... lib: running 12 min 30 s;
1,234 of 4,806 tests finished (25%), now in tests/test_x.py; about 35 min
left by the last recorded durations`: durations an earlier run recorded,
read once when pytest has collected, never those this run is writing; for
tests with none, by this run's pace after 10 tests (`about 8 min left at
this run's pace`), `no estimate yet` before, so a first run never says
"recorded". In a new test environment (a new `uv.lock`) a test with no
duration there is estimated by the one the nearest earlier environment
recorded, and the line says so (`by the durations recorded with the
previous packages`), with the number of tests no environment has a
duration of. Once every collected test finished it says `30 of 30 tests
finished (100%); pytest is ending its session`. The plugin sends a line
when pytest has collected and at each test's setup and teardown (no
thread, so a test that forks warns of nothing new), so a test that runs for
an hour is reported as the one running. The numbers come from a plugin of
Jhon's written into `~/.cache/jhon/pytest/` as `_jhon_progress_plugin`, which
pytest loads by its plugin entry points when Jhon puts that folder first on
the command's PYTHONPATH: nothing in the project, no dependency of it, not
listed in pytest's header, out of the packages pytest-testmon keys its
record by, its pipe moved off fd 3 to a descriptor closed on exec, and
JHON_PYTEST_* and its folder gone from what the tests see. With pytest's
plugin autoload off (PYTEST_DISABLE_PLUGIN_AUTOLOAD) Jhon adds nothing to
the command. A pytest that does not load it (that, or a command that sets
its own PYTHONPATH) and any other command say `... app: running 2 min 0 s;
last output: <its last line>`, control, format and bidi characters
stripped. With one project planned, its output streams as it comes; several
run at once hold theirs until each ends, as before, and their progress
lines are never held.

A run whose failures are the test environment's keeps no record, the
shared one or a first one, and says the test services may be down: its
output says a test service refused the connection in its failures (a
traceback's `E` line, a `FAILED` line, the FAILURES section), or anywhere
when tests failed and none passed (a passing test may log a refusal it
retries), pytest could not collect a test module, or every one of at least 5 tests
failed and none passed (a unit's RED, a few failing tests, is kept). A
record that marks most of its tests failed (at least 5), which
pytest-testmon runs again whatever changed, is named in the dry run and the
run (`failed_marks: {failed, total}` in `--json`) with `jhon executions
forget <project>`, which drops the whole record, and every worktree's own
from before (`git worktree list`), which that worktree would copy in again: a test that failed because a service was down recorded only
the code it ran before failing, so trusting it as passing would select
less. A first run, and a pytest-testmon run whose selected tests are all
(or mostly) ones the record marks failed, have a deadline of 180 min
unless the run names one with `--timeout` (`timeout_minutes` on its
`plan[]` entry; `jhon executions prime` too): a run cut on a whole record
leaves it as it was, so a run cut every time never narrows the next. A run
cut by its deadline says how far pytest got (`pytest got through about 138
of its 577 selected tests (24%)`), and a cut pytest-testmon run on a whole
record says the next run selects the same tests again.

With a usable record, a change that reaches half the project's test time or
more, or that changes a file pytest-testmon does not track, also runs only
the test modules it touched. When it touched none, a wide run (`--affected
<base>`, a slice's close) runs the project under `--testmon`: what the
record holds stale, which may be nothing, recorded as an execution. A
unit's run, and a project with no usable record, run none there.

A completed run's last line (stdout; stderr with `--json`) is its status,
`jhon executions: <pass|fail>, exit <code> (<n> of <m> passed; record
<path>)`, so `| tail` still shows it. When `JHON_EXECUTIONS_REPORT` names a
file, the run appends the absolute path of each record it writes; a
workspace member's run (`--repo <name>`) appends the primary's record's
path, a tab and `repos.<name>`, the entry it wrote, and a run that writes
no record (a dry run, a unit's run that selects nothing) appends nothing
(T278). The shell's background jobs set it for a command that runs `jhon
executions run` and report the job failed when its record (a member's run:
its entry) holds a failure, whatever the pipeline's exit code (T108).

`jhon executions verify <change> --verdict pass|fail [--note <text>]
[--json]` records a light verify (T31.5) at the end of the same record,
in `light_verify`: `[{"timestamp","verdict","commit","tree","note"}]`
(`note` only when given; HEAD's commit and tree when it was recorded; the
newest 20; a later run keeps them). `--json` prints the note written; a
change with no run on record exits 2. `tests.light_verify` is the newest
note, or null. On the standard route `jhon status` notes "light verify due
for <change>: …" while the GREEN run is newer than the last light verify,
and route-guard notes, never refuses, a PR of a change that alters behaviour
whose newest light verify did not pass on the tree the last run tested (its
working tree, else HEAD's).
