# LDD in a project: always on

Jhon always works under LDD (T72): whoever wants to work without it uses
a clean agent. LDD is set up in a project when it has an LDD config;
until then, read-only work sets nothing up, and the first code change
sets it up.

## Layouts

A project keeps its LDD record in one layout:

- **OpenSpec**, `openspec/`: `openspec/config.yaml`,
  `openspec/changes/<change>/`, `openspec/changes/archive/<date>-<change>/`,
  `openspec/specs/`. It comes first when a project has both.
- **Native**, `ldd/`, the same shape: `ldd/config.yaml`,
  `ldd/changes/<change>/`, `ldd/changes/archive/<date>-<change>/`,
  `ldd/specs/`. It is detected by `ldd/config.yaml` or `ldd/changes/`, never
  by a folder named `ldd` alone. `/jhon-ldd init` creates it only when the
  project has no layout; with `openspec/` it uses that.

Every command and guard reads either the same way, and names the
project's own paths in its messages (`ldd/changes/<change>/` in a native
project).

## Where "set up" is read

In a git repository, the layout is the repository's: `openspec/` may be
found in a folder above it (as it always was), a native `ldd/` only inside
it. In a folder that is not a git repository, jhon reads the layout at the
current directory (or, for `openspec/`, above it), as before: a folder with
`ldd/config.yaml` or `openspec/config.yaml` has LDD set up there, and pi's
reminder follows the engine's answer.
`jhon status` shows it: `ldd  on  (default; active|inactive)`, active once
the config is there, and `"ldd": {"state", "source", "active"}` in
`--json`, `state` always `on` and `source` always `default` (the shape the
retired switch had).

## Set up at the first change

- A session in a project with no layout, in Claude Code and pi alike, gets
  one line in place of the project's rules: "LDD is not set up in this
  project yet". Read-only work sets nothing up. At its first code change
  the session sets LDD up by following
  `prose/skills/ldd/references/init.md`, named by its absolute path under
  the install the hook runs from (`JHON_ROOT`, else the root its binary is
  invoked from: `~/.local/share/jhon/current` as installed, the checkout in
  development), so no agent has to expand `~`; where that install has no
  such file it is named under `~/.local/share/jhon/current`. The
  steps keep `openspec/` when it exists and create `ldd/` otherwise.
- Before writing the config the session asks the owner one batched
  question, through its ask tool only, never in prose, each option naming the recommended one: how to deliver (each
  slice to the default branch, recommended, or the whole change in one
  merge after its last slice, `delivery: change`) and how to test
  (`strict_tdd_policy: require`, recommended, `forbid`, or unset, and the
  test command of each project `jhon init` cannot tell). Where no one can
  answer (no ask tool, a headless run, no answer) it uses the recommended
  values. Either way it says in one line what it set up and goes on with
  the task under LDD in the same turn, on the change's own branch.
- **Delivery waits for the set-up.** In a git repository with no layout,
  route-guard refuses `git commit` and `gh pr create` in every mode and for
  every caller, naming the init steps; a code edit runs, with a note that
  names them:

  ```text
  note (not a refusal; the call ran): LDD is not set up in this project yet: set it up by following `<install>/prose/skills/ldd/references/init.md` (ask how to deliver and test with your ask tool, or use the recommended values), and before you finish, start this edit's change (tasks.md) and record a run (`jhon executions run`)
  ```

  A code edit is any file the call writes inside the repository outside
  `.git/` and the layouts' directories (`openspec/`, `ldd/`), with no
  exemption (a README or docs count too): an Edit, Write or NotebookEdit
  in Claude Code, pi's edit and write, and a Bash command the safety guard
  reads as writing a file (`>`, `tee`, `sed -i`, `cp`, ...). What sets LDD
  up gets no note (`jhon init`, `mkdir -p ldd/specs ldd/changes/archive`,
  writing `ldd/config.yaml` by a tool or Bash), nor do reads, searches, or a
  command that writes no file in the repository. Once the layout's config
  exists, edits pass with none and delivery follows LDD's rules; an
  OpenSpec project is unchanged. A folder in no git repository gets none.

## Test runs: the inner loop

For a focused RED without building or updating testmon history, name the exact
case in a changed test module, relative to the workspace root:

```
jhon executions run c1 --affected <slice-base> --red-case 'lib/tests/test_price.py::test_tax[standard]'
```

Repeat `--red-case` for more cases. Jhon checks project ownership, then asks
pytest to collect just those IDs before running any test. A missing ID, a
class or an unspecified parameter that expands to multiple cases is not an
exact target. A runner without direct case selection reports no target.
A named case must report a failed assertion (including an expected exception
that was not raised). An uncaught exception alone is not proof: it could be
an unavailable service. Unrelated failures, usage and collection errors do
not count. A focused pass is not GREEN.
The focused run never replaces the last execution record or supplies database
reach. Close with `jhon executions run c1 --affected <slice-base>` **without**
`--red-case`: that run keeps the focused RED in history when it passes the
relevant project's tests. All usual closing and delivery controls still apply.

Every intermediate pass is a unit's run, `jhon executions run <change>
--affected` with no base: it runs what changed since the change's last
passing run, else since the commit the slice in progress started from
(T253). The slice base, `--affected <base-ref>`, the commit the slice
started from and never the default branch, is only for the RED record and
the slice's closing run, which a slice commit and delivery require (a
unit's run closes no slice). A unit's run whose last pass is older than
the slice's start says so, with the slice's base as the narrower run. A
changed project that brings two or more projects into the selection only
as its dependents is named in a note, with the slice's base when the run
measured from further back, never a wider one. In a wide selection a project with
a usable pytest-testmon record runs the test modules the change touched
narrowed by it, and a test of another project selects it only by naming a
changed file's whole path or import path that does not resolve in the
test's own project: a service's `from tests.integration._helper import x`
names its own helper, never another service's file of that name; a
same-named package of the test's own project makes an import its own only
when the test module is inside that package. A test module is the deepest
project's that holds it and has a test command of its own, so the root
project does not read its services' tests, but keeps those of a member with
no test command (a workspace whose root testpaths name a member's tests).
A usable record that holds no test of test modules pytest collects (by the
project's `testpaths`, `norecursedirs` and `addopts` `--ignore` and
`--ignore-glob`, in pytest.ini, pyproject.toml, setup.cfg or tox.ini) that
define at least 5 test functions and at least half the project's, which
pytest-testmon would run whole whatever changed, makes its run a wide one
too unless `--timeout` is given: only the test modules the change touched
run here, and the PR's CI runs the rest. The run says so before it starts,
with the commands that complete the record; a configuration Jhon cannot
read counts no module, and the run is narrowed by pytest-testmon as before
(`jhon executions --help`). A record a cut run kept (its deadline, a stop,
a SIGKILL of jhon) holds every test it finished and the rest as not run
yet. The next affected run, with or without `--timeout`, is never a wide
one: pytest-testmon runs every test the record holds as not run, those it
marks failed and those the change reaches, under the run's deadline, and the
run says so before it starts; a cut of that run keeps what it ran too, and
`jhon executions prime` goes on from the cut the same way (T299,
docs/status-json.md). While a project's command runs,
the run writes a progress line to stderr, the first after 30 s, then one
every 60 s. Its estimate for a pytest run is by the durations an earlier run
of the checkout's environment recorded; in an environment new to the record
(a new `uv.lock`), which holds none, by those the nearest earlier
environment recorded for the same tests, and it says so (`about 1 h 25 min
left by the durations recorded with the previous packages`); only the tests
no environment has a duration of are estimated by this run's pace, and the
line counts them (`… and this run's pace (12 tests have none)`, or `about 8
min left at this run's pace (no recorded duration for 40 tests)`). The
nearest earlier environment is the one whose rows were written last that has
the test; Jhon's plugin reads them once, read-only, when pytest has
collected, and only when the checkout's environment lacks a duration.

The estimate of a narrowed run (`lib: pytest-testmon would run about 3588 of
its 3590 tests, 14 min of 14 min by the last recorded durations`) counts the
tests whose fingerprints reference a file pytest-testmon will judge, never
only the files `git diff` names: one whose recorded version is NULL or
differs from the tree's, in the environment the run uses or the one a new
environment copies from. pytest-testmon versions a file by what is on disk:
git's index blob sha for a file git tracks and sees unmodified, else the git
blob sha of its CRLF-normalized bytes (all files, the `.venv`'s included, so
a shared module every test imports or a virtual environment that grew
counts, however little the change's own diff names); a record python3
cannot read leaves the estimate on the changed files the change names, and
the run says so. A run estimated past 10 minutes says so before it starts,
with the files that select its tests, the largest reach first, at most three
(`lib: pytest-testmon's run is estimated at 14 min:
backend/apps/svc/src/infrastructure/api/deps.py reaches 3578 tests`); it
never blocks a run and changes no exit code.

When no test module changed in a project whose record holds few of its
modules, the run is never an empty one that passes: pytest-testmon runs
what the record holds stale and every test of the modules it holds none of,
once, under the first-run deadline, to complete the record (T336). A unit's
run there runs none of them, and its note says why and what completes the
record (`--timeout`, or `jhon executions forget` and `jhon executions prime`).

The pytest-testmon record of a project is one file per repository, shared
by every worktree (T255), and each environment keeps its own tests in it
(T336). pytest-testmon looks an environment up by its name alone and, when
the packages or the Python it finds under that name differ, deletes it with
every test of it: two worktrees one package apart used to make each other
run every test again. Every pytest-testmon run Jhon builds now names its
environment, `-o 'environment_expression=…'` after `--rootdir`: the first 12
hex digits of the SHA-256 of pytest-testmon's own list of the installed
packages (patch versions dropped, as it stores them) and the Python version.
A worktree whose packages equal another's narrows from that one's tests at
once. One whose environment is new to the record narrows from the
most recently used compatible environment of the same stamp (below). The
Python version must match, and both package lists must show the same version
for every shared package. An empty list means no packages; a missing or
malformed list cannot establish compatibility. Names are compared as PEP 503 normalises them
(`Pillow` is `pillow`, `zope.interface` is `zope-interface`). Before
pytest-testmon reads the run's copy of the record, Jhon's
pytest plugin computes in the run's own Python the name and packages
pytest-testmon will use, with pytest-testmon's own functions, and copies
that environment's tests and fingerprints under them, but for the tests
that environment's runs skipped (for a package missing there, a skip marker
or any other reason; the plugin keeps them in pytest-testmon's metadata
table, an empty list when none), which run here once. If the skip list is
missing or invalid, Jhon does not copy from that environment. The dry run
names the last-used candidate and explains these conditions; it does not
promise adoption. The run reports what it did ("narrowed from pytest-testmon environment X (same uv.lock,
.python-version and test command): 1 package present only here, 0 only
there, no version differs"). A checkout with no matching stamp may still
select from an exact installed environment; the stamp alone never authorizes
a copy. If the environment is new and no compatible sibling is confirmed,
pytest-testmon runs all collected tests. Jhon knows a checkout's
environment without starting a process in it: after each run it remembers,
beside the record (`<record>.env-<stamp>-<checkout>`, whose time is the last
use), the environment the run used, which Jhon's pytest plugin reports, by
the checkout and a stamp of the project's test command and its nearest
`uv.lock` and `.python-version`; a checkout reads the environment it used
last while the record holds it, else the one a checkout of its stamp used
last that the record holds;
the estimate, the modules a record holds, a cut run's counts and the
plugin's durations read that environment's tests only (the progress line's
estimate, for a test it has none of, the nearest earlier environment's
duration, said as such), and a record no run
named an environment in is read whole, as before. A run that ends, or is cut
and kept, never leaves the record holding less than it held for the modules
it did not collect: their tests (a run narrowed to some modules forgets
them) and every other environment's tests, one another run added meanwhile
included, are kept as they were, while of a module it collected its own
tests are the record (a parametrization it no longer found is not put
back); a cut run of an environment new to the record keeps what
it ran, and one copied from another's keeps that copy. A record keeps at
most 4 environments, those a checkout used last (one no checkout remembers,
such as an earlier state of a growing `.venv`, goes first);
one no checkout used for 14 days goes, never the run's own and never while
another run holds a copy of the record; the next run of a checkout whose
environment went says its record was dropped and why (`<record>.pruned`
keeps the names for 14 days). A record from before T336 (its
environment `default`) is kept as the environment of the packages it
recorded: the first run after the upgrade narrows from it when the
checkout's packages are those, and says so.

Jhon checks the SQLite history format before choosing the pytest-testmon
version: existing format 15 uses 2.4.1, format 17 uses 2.4.2, and a new
record starts with 2.4.1. Each version is pinned exactly. Jhon refuses an
unrecognized history rather than giving it to a runner that may reset it.
If Jhon cannot create or validate the private copy for a testmon run, it
reports the checkout error and does not start pytest for that project. For a
permission error, check the cache directory. If the format changed since
planning, replan against the current record. Neither case requires deleting
or rebuilding the shared history.
Limits: a new upstream release of a dependency of the pinned overlay (for
example, coverage) can still be a new
environment, so one whole run per project; a project whose pytest
configuration sets `testmon_ignore_dependencies` gets a new environment when
an ignored package changes, and its `default` record is not adopted; one
whose addopts name `--testmon-env` keeps that one name, as before.
With no change named, `jhon executions run` runs the change `jhon status`
selects on the branch, a change with no folder included, and its first line
names it; `jhon status` prints the exact next command (`command`), the
change's name and base filled in.

`jhon archive <change> <date>` moves a change with a folder into the
archive only once a RED before GREEN is on record: its own, or any
workspace member's (`jhon executions run <change> --repo <name>`, kept under
`repos.<name>`), as before T331. `jhon status <change> --json` reports
`tests.red_before_green` read per member, as each member's merge check
reads it: the primary's own RED before GREEN, or, without it, one of each
member the change names (its slices' `Repo:` lines, its record) that owes
one, each its own (a member's clears no other). A member owes one when the
diff of its branch of the change (the branch whose name names the change,
a slash a dash, as its merge check maps it) alters behaviour by the
member's own route, or when its change cannot be read (its folder gone, no
repository, a shallow clone hiding its base, a diff or config Jhon cannot
read: the safe side). A member that has not joined is read the same way:
one that can be read and has no branch of the change, or whose diff alters
no behaviour, owes none. That branch is read where it is: checked
out, with its uncommitted work, as the route reads it; else its committed
tree against its own base, with read-only git (rev-parse, merge-base, a
diff of two commits, cat-file), nothing checked out or written in the
member. A member with no branch of the change (merged and deleted, or never
made) owes none for it. A member whose diff alters no behaviour (documents only, or
nothing yet, such as a member back on its default branch after its merge)
needs no RED and holds nothing; its own RED before GREEN counts only when no
member owes one. An entry of the record that names no member the workspace
lists holds and proves nothing for status, inside a workspace or outside one.

With no RED before GREEN on record at all, `jhon archive` moves nothing,
exits 1, and says how to record it. With one that status's reading does
not count, it archives (exit 0) and prints a delivery note after
`readback: empty`, before the closing `One session per change…` notice
(T337: only the merge refuses for a member's missing RED):

```text
delivery note (not a refusal; the call ran): c is archived, though `tests.red_before_green` in `jhon status c --json` was not true: member lib altered behaviour and had no RED before GREEN of its own. Nothing more can be recorded for an archived change: this note is what `jhon audit` counts.
```

The note states what was missing then and names no run, since an archived
change records none: which member altered behaviour with no RED before
GREEN of its own; which had not joined, or was listed at a path where
nothing was; whose change could not be read, and why (for a shallow clone,
that its base could not be named); or, when no member lacked one, that the
change had no RED before GREEN of its own; and, beside any of these, which
`repos.<name>` entries no workspace here listed. The refusal and the status note say the next step: the
failing test run through `jhon executions run`, then the passing one; for a
member that lacks its own, `jhon executions run <change> --repo <name>`,
naming the member; for a member that has not joined and whose folder is
there, the owner's `jhon workspace join`, as `jhon executions run --repo`
says there, then its run; for a member whose folder is gone, that the
workspace lists it at a path where nothing is, and that its folder goes
back to that path or its path under `workspace:` in the LDD config names
where it is now (the join does not clear it); for a shallow clone, the
`git fetch --unshallow` that brings its base; else that its change must be
readable first, then its own run. When the record also holds
`repos.<name>` entries that name no member of the workspace, they add one
sentence naming them: they count again once the LDD config lists them
under `workspace:`. `jhon audit` counts the archive's notes by change (below). The one exception is a change that alters no behaviour,
whose route records no tests by design: every file outside the layout's
folder that differs from the default branch is a test or a document (what
`jhon risk` reads as passive), and at least one does. It archives with
`no RED before GREEN needed: <change> alters no behaviour (…)` as its first
line. An empty diff earns no exemption: after the change is merged, or
before anything is applied, it needs its RED before GREEN like any other.
`jhon status` suggests `archive` only where `jhon archive` takes the change
and its own reading counts the RED before GREEN; elsewhere it stays at
`apply`, and its note and `command` name the runs. `jhon archive --help`
prints its own help.

### Tests in parallel (pytest-xdist)

Jhon runs a project's test command as written, `-n` included: a full run
through `sh -c`, an affected run with pytest-testmon's options added after
it (`--testmon`, `--rootdir`, its environment), which keeps `-n` and
`--dist`. A project has one test command (`test_command_override`), its unit
and its integration tests alike, so the tests that share one database decide
how that command can run in parallel. With workers, the progress line counts
every test once and divides the seconds left by the workers, saying them
where a serial run names the module it is in (`12 of 30 tests finished
(40%); about 4 min left by the last recorded durations, with 4 workers`);
pytest-testmon selects as it does serially, under the serial command's
environment (the same packages); and a cut run says how far it got from
pytest's summary (`pytest got through 25 of its 45 selected tests (55%)`).

The recipe for tests that share a database: one command, the tests that
share it in one `xdist_group`, which `--dist loadgroup` runs on one worker,
one at a time, while the rest spread over the others:

```yaml
test_command_override:
  api: uv run pytest -n 4 --dist loadgroup
```

```python
# tests/conftest.py: every test under tests/integration/ in the group "db"
import pytest


@pytest.hookimpl(tryfirst=True)
def pytest_collection_modifyitems(config, items):
    for item in items:
        if "/tests/integration/" in str(item.path):
            item.add_marker(pytest.mark.xdist_group("db"))
```

Limits, measured with pytest 9.2.0 and 8.4.2, pytest-xdist 3.8.0 and
pytest-testmon 2.4.1:

- `--dist loadgroup` did not group on pytest 9.2 with pytest-xdist 3.8.0,
  and said nothing: the grouped tests spread over every worker (pytest-xdist
  names a group by a node id pytest 9 no longer reads). Pin pytest below 9
  (`pytest<9`), or check with `-v`, which names the worker (`[gw0]`) that
  ran each test.
- A session fixture runs once per worker: a database it creates is created
  by each worker.
- A run with workers that is cut (a stop, its deadline) records nothing of
  its tests: pytest-testmon writes a worker's tests only every 250 of them or
  at the session's end. A first run cut so keeps none, and the run says so:
  let one run end (`jhon executions prime --timeout <minutes>`), or make the
  first run serial.
- With groups, the estimate of the time left is only approximate: a group
  runs on one worker while the others may be done.
- Under `--dist loadgroup` pytest names a grouped test with its group
  (`test_x@db`): a test that moves into or out of a group, or a command that
  adds or drops `--dist loadgroup`, is a new name to pytest-testmon's record
  and to the turned-green check (`turned_green`). Until its module runs whole
  again, the record counts its tests under both names, and a test that failed
  under one name and still fails under the other is said to have turned green
  by editing its test. Keep one command.
- `-n auto` is not always faster: worker start-up and a session fixture per
  worker can cost more than the parallel run saves. Measure each project.

`jhon executions run` (including `--repo`) starts its suites at lower CPU
scheduling priority (`nice -n 10`). Their descendants inherit that priority,
regardless of the test runner. The Go test preflight of `jhon sync` does the
same. This is not a CPU quota: a suite can use otherwise idle CPUs.

For xdist's automatic workers, Jhon sets `PYTEST_XDIST_AUTO_NUM_WORKERS`
to half the logical CPUs available to the process, rounded down, with a
minimum of one. A smaller positive value already in the environment wins.
The project command and explicit worker counts are not rewritten. The first
suite launch prints `suite priority lowered; xdist auto <= N` on stderr once
per invocation; it does not add a field or a line to JSON stdout.

## A small change

A change with no folder whose record needs no tasks.md (one component,
under the advisory lines of code, not high risk) is small, and `jhon status`
says so: it writes no tasks.md, saves no memory or session summary, and
keeps no todo list. Its RED and GREEN runs are its record.
`jhon status --brief` carries the tier in one line after the change's
(T277): `risk        <tier>, small change`, `risk        <tier>, not
small`, or, with no change selected, `risk        none: no change
selected`; a change whose route status cannot read (its LDD root is not
the git top level) gets no such line. A session starts a change with it,
and reads the full `jhon status` and `jhon risk` only on a change that is
not small. When the run that
recorded GREEN started on uncommitted work and the commit holds exactly the
tree it tested, `jhon deliver check` takes that run as the delivery
evidence: no re-run on the clean tree. For a change with a folder, the files
under it (tasks.md, the proposal, the design, the spec deltas) are its
record, not project input: marking a task after the GREEN run and committing
it needs no re-run either. An edit anywhere else, another change's folder
included, does. The run a check's reason names to record that evidence is
the one `jhon status` names: for a change with a folder on a branch with
commits of its own, `jhon executions run <change> --affected <base>`, the
tests the change reaches, never the whole suite; a small change's bare
`jhon executions run`; a member's `jhon executions run <change> --repo
<name>`, whole, which writes its entry (T278, T314). An `--affected <base>`
run from the change's base that ran no test here (a change of documents
only, or each selected project's tests left to the PR's CI) is the tested
tree: the check, the commit that closes a slice and the merge take it with
a note, never a demand for the full run. The change's base is the merge
base with a default branch (origin/HEAD, origin/main, origin/master, main,
master) that is not HEAD itself; where there is none (another default
branch name with no origin/HEAD, a change committed on the default branch,
a branch with no commit of its own yet) no run of nothing is taken, nor
where the change edits the LDD config (`openspec/config.yaml` or
`ldd/config.yaml`, where `executions_inert` and `test_command_override`
are read, which the selection never reads as test input) since that base,
committed or not. A repository where discovery finds no project with
tests (no project with a test command, a code check, or a test or source
file of its stack: no project at all, or each `structurally_exempt`) has
nothing for the full run to run either (T316, the owner's rule "Entregar
con una nota"): a complete full run, `jhon executions run <change>`,
records `no_testable_project` with the change's base it read the same way:
the base's files as git holds them (`git ls-tree`, `git cat-file`, in the
repository), written to a private temporary folder and discovered there
with the base's own LDD config, with no program started in it (not even
git: a tree holding HEAD, refs/ and a config would be a repository to git).
The base reads as a checkout of it would, without submodule contents, or
it is unread and the run is refused: every folder is made, a submodule is
an empty folder of its name, and a link is never written nor followed; a
link whose name or a folder above it is one discovery reads, counts or
walks (a manifest, a test file or folder, a stack's source file), one at
the layout's own paths (`openspec`, `openspec/config.yaml`,
`openspec/changes`, or ldd/'s), any link where the base declares
workspace members, and a folder gone before discovery ends leave the base
unread; a link under a folder discovery never enters (node_modules,
vendor, build and the rest of its skip list) does not. A base unread
because of a link is refused the same way at every run, so the refusal
names the link and the two ways out: declare the tests (the lines the note
gives) or replace the link in the default branch. The folder goes when the
read ends, and on SIGINT, SIGTERM and SIGHUP once the writing stopped (the
handler waits up to 5 s for the entry being written, then removes the
copy until it is gone, up to 5 s more; one the run ignored from its start
stays ignored), and a killed run's is removed by the next read when it is
the same user's.
In a sparse checkout (`core.sparseCheckout`), what the checkout shows is
no evidence that the commit has no tests: the full run reads HEAD's
committed tree the same way, and records `no_testable_project` only when
that tree has no project to run either. When it has one the checkout
hides, or cannot be read, the run says so, records no such field, and
delivery does not take it as the tested tree: run the full run in a
checkout that holds every file.
When the base had no such project either, and is still the change's base,
that run is the tested tree: the check, the commit that closes a slice and
the merge take it with a note that says so and what to add for Jhon to run
tests here, the one that works for this repository: with no project at all
(test_command_override applies only to a project Jhon finds), a root
package.json holding `{"private": true, "scripts": {"test": "<the command
that runs them>"}}`, which the full run runs as `npm test`; for a
`structurally_exempt` project with a package.json (where
test_command_override is ignored), its `"scripts": {"test": …}`; for one
with a pyproject.toml only, its tests under `tests/` and its line under
test_command_override. A change
that takes tests away (a manifest's test command, a test folder, a
project, an override of the LDD config) leaves the base with a project to
run, and is refused naming it: restore them, or the owner decides. A
project discovery marks `unknown` (tests may exist, no command is certain)
is never "no tests": the full run records it under `unknown_projects`, and
the refusal names `test_command_override`. Where the change's base is HEAD
itself, or the base moved since the run, the refusal says so and what
clears it. An `--affected` run and a unit's never record either field.
Any other last run that ran no project (a unit's, one from another base)
is still cleared by the full run. A run that ran nothing neither makes nor
hides a RED before GREEN: a change that alters behaviour still owes one.
A ready `jhon deliver check` records itself in
`$(git rev-parse --git-common-dir)/jhon/changes/<change>/delivery.json`,
outside the work tree, where the merge gate and `jhon audit` read it: the
tree stays clean, so a merge needs no commit that only records the check. A
`delivery.json` an earlier jhon wrote in the change's folder is left as it
is and still read.

A data migration is high risk, so never small: `jhon risk` reads as
`migration or schema` a code file whose base name starts with `migrate` or
`migration` (`migrate.py`, `migrations.ts`, `migrate_users.go`), any file
under a `migrations`, `migration`, `migrate` or `db/migrate` folder at any
depth, and SQL (`NNNN_*.up.sql`, Flyway's `V1__*.sql`), and the change takes
the verified route. The exception is a migration that is clearly additive:
when its text holds only additive operations, it reads as
`migration (additive)` at medium, and the other rules still apply. Additive
means SQL `CREATE TABLE`, `CREATE INDEX`, or `ADD COLUMN` that is nullable or
has a `DEFAULT`; Rails `create_table`, `add_column`, `add_index`,
`add_reference`; Django `CreateModel`, `AddField` with `null=True` or
`default=`, `AddIndex`; Alembic `op.create_table`, `op.add_column` with
`nullable=True` or `server_default`, `op.create_index`. Comments, transaction
wrappers and framework boilerplate are allowed around them. Only the up part
of a file with a down part is read. Anything else stays high: a drop, rename,
type change, `SET NOT NULL`, a backfill, a data-rewriting script, an unknown
language, or a file that cannot be read. A document or a test that only names
a migration (`docs/migration-guide.md`, `MIGRATING.md`, `test_migrate.py`),
and vendored code under `vendor/` or `node_modules/`, keep their own reading.

## Delivery: notes at the commit and the PR, the gate at the merge

Delivery discipline is said, never refused, until the merge to the default
branch (T272). A commit or a PR that runs with a step of LDD missing exits
0 with a note for the agent that names the step, its command, and that the
merge stops without it:

```text
delivery note (not a refusal; the call ran): this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): run `jhon executions run <change> --affected <base>` while its new test fails (RED), ... Keep the work as it is: never undo, restore or stash code to redo a step; if the new test passes at once, tell the owner. Route: ... The merge to main stops without it.
```

The steps noted are a PR's record, its RED before GREEN, `docs_with_code`,
the verify of the verified route, a review `review_required` or the risk asks
for (an entry jhon cannot read included), a slice not done under `delivery:
change`, a workspace member not ready or not named in the PR's body, a
member's PR whose primary change lacks its RED before GREEN or its verify,
and a slice-closing commit whose tree its last run did not test. Each note is
said once per session, repository, change and rule; every call that ran with
a step missing adds a line to `$XDG_STATE_HOME/jhon/modes/noted.jsonl` (the
rule, the change, commit or pr, the session and the agent), and `jhon audit
--all` counts them by rule (`delivery notes: 2 (red-green), 1 (record)`,
`delivery_notes` with `--json`). A sub-agent gets the same notes. What stays
a refusal: a commit or a PR in a repository with no layout (above), the
merge, and the launch of a `jhon-builder` for a slice that has no tasks yet
(below). `jhon archive`'s note (above) is not in that log, which a sandboxed
command cannot write: `jhon audit` reads it from the archive's output in the
session's transcripts and counts it by change (`archive notes (an archive
that ran though jhon status read no RED before GREEN): 1 (c)`,
`archive_notes` with `--json`; for one session, only when there is one;
`jhon audit --all`, from the cutoff on). An archive the owner runs in a
terminal of their own is in no transcript and is not counted. Each
`jhon archive <change>` of a call counts the note its output holds for that
change, a heredoc's body left out; the count reads what the call printed,
so a call that also prints an older note (a refused archive, then `cat` of
an old log) is counted.

A slice that is only an outline has no tasks to apply. When that is why
`jhon status` suggests `tasks`, it notes `Slice <n> has no tasks: write them
before apply`, and route-guard refuses a `jhon-builder` launched for that
slice, naming the slice it waits on: `write Slice <n>'s tasks in tasks.md
first (jhon status: next tasks)`. The refusal stops the launch, never the
write, and a builder whose brief names a slice that has tasks (a done
slice's remediation) passes. One whose brief names the outline slice is a
launch for it, even when it names a slice that has tasks with it; `Slice-1`
and `Slice 01` name Slice 1.

The merge holds every step the notes name. `jhon deliver check <change>
--action merge` is not ready without them, and every way of moving the
default branch needs a ready check of the commit it moves to: git's own
merge gate and route-guard's reading of a git line, as before; `gh pr merge`
and `gh api -X PUT repos/<owner>/<repo>/pulls/<n>/merge`, which merge on the
host, by the commit they name (`--match-head-commit <sha>`, the API's `sha`
field); the API's other moves of the default branch, by the commit they name
as well: `gh api -X POST repos/<owner>/<repo>/merges` whose `base` is the
default branch (its `head`, a commit or a branch), and a PATCH or POST of the
default branch's ref (`git/refs/heads/<default>`, or `git/refs` with
`ref=refs/heads/<default>`; its `sha`); an endpoint written as a full URL
(`https://api.github.com/repos/…`, a GitHub Enterprise host's
`…/api/v3/repos/…`) is the same endpoint; and a push to a remote's default
branch, a forced refspec (`+src:main`) or `--force` included. `gh api
graphql` with a mutation that merges a pull request, enables its auto-merge
or merges into, updates or creates a ref (`mergePullRequest`,
`enablePullRequestAutoMerge`, `mergeBranch`, `updateRef`, `updateRefs`,
`createRef`) names no commit the guard can check, and a query read from a
file (`-F query=@file`), `--input` or the shell cannot be read: both are
refused, ready check or not, with the form that names the commit, `gh pr
merge <n> --match-head-commit <sha>`; any other GraphQL query runs as before.
A merge with no commit named is refused with the commands, in order, that
name one: the check, then `gh pr merge <n> --match-head-commit <sha>`
(`--rebase` under `delivery: change`), or the same API line with its `sha`
or `head`, the sha filled in from the worktree's HEAD, or, from the default
branch, `gh pr view <n> --json headRefName,headRefOid` first; the refusal of
a push names the change of the branch it pushes. A commit the default branch
already holds merges as before. In a repository with no
layout, in no repository, and for a gh given a repository outside the
session's working set, nothing changes.

The change's base is read from the default branch's remote-tracking refs,
so a line that moves one of them is judged as a move of the default branch
is (T318): it moves the base of risk, of RED before GREEN and of the
affected run, and the gate lets the default branch move to its own
upstream's tip. The refs are `refs/remotes/<remote>/<default>` and
`refs/remotes/<remote>/HEAD` of origin and of each default branch's own
remote (`branch.<default>.remote`), read by their full names (a tag or a
branch named `origin/HEAD` or `main` no longer stands in for them). A line
that writes one (`git update-ref`, its `--stdin` `update`, `create` and
`symref-update`, `git symbolic-ref`, `git remote set-head <remote>
<branch>`, a fetch or a push to this repository whose refspec writes it),
deletes one (`update-ref -d`, `symbolic-ref -d`, `remote set-head -d`,
`branch -r -d`, `remote remove` or `rename` of the remote), or changes
where the remote fetches from (its URL set to a path on this machine by
`remote set-url`, `remote add`, `git config remote.<remote>.url` or `-c`,
an `insteadOf` to a local path, `--upload-pack` or the remote's
`uploadpack` or `vcs`, a fetch mapping by `git config
remote.<remote>.fetch`, `-c`, `--refmap` or `remote add --mirror` that
writes the ref from another branch or another remote) is refused unless it
leaves the ref where it is or moves it to a commit a ready merge check
covers; a commit the default branch already holds does not clear it, since
moving the ref back moves the base back. The refusal says to update it from
the remote (`git fetch <remote>`, `git remote set-head <remote> --auto`)
and that any other change of it is the owner's to run. What is ordinary
stays free: a fetch, a pull or `git remote update` from the remote by its
name, with its URL as the repository holds it and a mapping that writes
`refs/remotes/<remote>/<name>` only from that remote's
`refs/heads/<name>` named in full (its default
`+refs/heads/*:refs/remotes/<remote>/*`, `git fetch origin
refs/heads/main:refs/remotes/origin/main`; a short source such as
`main:refs/remotes/origin/main` is refused, since the remote resolves it to
a tag of that name first, while `git fetch origin main` with no destination
stays free), `--prune`, `git remote set-head <remote> --auto`, a network
URL for the remote, whose default branch moves only by a push the gate
judges, a push URL, and another remote's refs. A network URL is http,
https, ssh, git or scp-like whose host is not this machine: localhost and
its subdomains and every spelling of a loopback or unspecified address
(`127.1`, `0`, `2130706433`, `0x7f.1`, `[::ffff:127.0.0.1]`, `[::]`, a
trailing dot) are this machine; private and link-local ranges are other
machines; a host that is neither an address nor a DNS name is refused, and
a DNS name is not looked up. A fetch whose configured mapping writes the
ref from another branch is refused however the mapping got there. What the
guard cannot read (a substituted refspec, revision, URL or branch, inline
code that names such a write) is refused, as for the default branch. The
merge gate git runs judges `refs/heads/<default>` only: a fetch's own
update of a remote-tracking ref looks the same there as one written from
elsewhere, so this is route-guard's reading of the line; the owner's own
git is never judged.

Four more ways the base moved are judged the same way (T318's second
pass). A fetch or a pull that makes the repository shallow (`--depth`,
`--shallow-since`, `--shallow-exclude`, `--update-shallow`) from anything
but a judged remote by its name is the owner's to run: its boundary can
hide the commit the change shares with the default branch; a shallow fetch
of origin (CI's `git fetch --depth=<n> origin`), `--deepen` and
`--unshallow` are free. In a shallow repository where no default ref that
exists gives a merge base with HEAD, the base is not HEAD and the change
is not empty: `jhon risk` says the base cannot be named (high, with the
reason), `jhon deliver check` refuses with what clears it (`git fetch
--unshallow <remote>`), `jhon status` puts that first, names it as the
command and suggests verify (never apply or archive), `jhon executions run
--affected` says the same and selects nothing, a PR's delivery note says
only that, the run that selected nothing is not the tested tree, and the
readers that diffed from HEAD (the folderless change, the main specs
changed, the branch's changes, the slices, the lane, the data reach) read
no base; once fetched, every reader names the base again. If a single-branch shallow clone never fetched the remote default ref,
unshallowing alone may not bring it in. Jhon names the fetch refspec when
`origin/HEAD` identifies the default branch locally; otherwise it gives a
template. Replace `<default branch>` on both sides with the actual name,
then use `git remote set-head origin <default branch>` to point the local
symbolic default at the fetched branch. Neither step guesses `main`.

Only the **risk diff** of a branch proven unrelated to the default history
in a complete repository uses the empty tree: its committed files count as
changes. This applies to checked-out and named branches. Commit-valued
bases for delivery, affected projects, and slices do not become trees.
A missing ref or Git read error is not evidence of an orphan history.
Known limit: if the only remote is not named `origin` and none of the
recognized default refs is present, the fallback to HEAD can still report
“no change” for already committed files. A line
that changes the default branch's upstream, which the
gate trusts (`git branch --set-upstream-to|-u|--unset-upstream`, `git
config branch.<default>.remote|merge`, `-c branch.<default>.…`, `--track`
or a remote-tracking start on `checkout -B`, `switch -C` or `branch -f`,
`push -u`), is the owner's unless it sets what is set; the gate trusts the
upstream only as `<remote>/<default>` itself (an upstream that merges
another branch opens nothing); `pushRemote` is free. The ssh program,
which can serve any repository as origin (`GIT_SSH_COMMAND` or `GIT_SSH`
on a line that fetches the judged remote, `-c core.sshCommand`, `git
config core.sshCommand`), is refused, and the refusal names the way out
that works: the owner sets it once, in their own terminal or as a Host
entry in their ssh config, after which a plain `git fetch origin` is free;
unset, it is free. A proxy only carries a fetch to the remote's own URL,
where it is often the only way out: `-c http[.<url>].proxy`,
`remote.<remote>.proxy`, `core.gitProxy`, `GIT_PROXY_COMMAND`,
`https_proxy`, `ALL_PROXY` and `git config` of those keys are free, as is
`GIT_ASKPASS`. With no remote-tracking ref of the default branch, the
local one is the base: renaming or deleting it (`git branch -m|-M|-d|-D`,
`update-ref -d`) is the owner's, unless it is renamed to another default
name that does not exist yet (`git branch -m main master`), which leaves
the base at the same commit (git's merge gate lets that name be created
where another default branch already is); with origin's refs present the
base is read from them and the local name may go. A short base given to `jhon executions run
--affected` or `jhon risk --base` that is one of the base's labels
(`origin/main`, `main`, …) is read by its full name, as the base is, so
the run a message names measures from the base Jhon read. Both measure
from where the change left that base (their merge base with HEAD), never
from its tip now: a default branch that moved on since brings none of its
later files into the change (T346).

Every value these refusals and the base's reason name (a remote, a URL, a
branch, a ref, a refspec, a configuration key or value, the ssh command)
shows in words with its control and format characters escaped, as T317's
values do; a line to type (`git fetch <remote>`, `git remote set-head
<remote> --auto`, `git fetch --unshallow <remote>`, a refspec) quotes it as
a word, and where it cannot be typed safely gives no line and names it in
words (status's command is then empty). The remotes' configuration is read
NUL-separated, so a value that holds a line end is read whole.

Not closed, recorded: code the guard cannot read (a script file, words
built at run time inside another language) writes `refs/remotes` with no
git-side gate behind it, and the sandbox keeps `.git` writable; an origin
that is itself a local path the agent can write (it moves the branch
there, then fetches); the Write tool writing `~/.gitconfig` (an
`insteadOf`), which safety-guard allows, then a fetch; a DNS name that
resolves to this machine; the commit that closes a slice says nothing of a shallow repository's
unreadable base.

Under `delivery: change` each slice-closing commit of the branch needs a
passing run on record of its own tree, made at any time: the change's record
as a later commit holds it counts, and so does the record a worktree of that
commit keeps. A slice committed untested is repaired with no history
rewritten, by the commands the check prints:

```text
git worktree add --detach <repo>-worktrees/<change>-<sha7> <sha>
cd <repo>-worktrees/<change>-<sha7> && jhon executions run <change> --affected <slice base>
```

kept until the check is ready, then removed with `git worktree remove`; only
when those tests fail on that tree is the slice the owner's to decide. A
slice whose commit holds, but for the change's folder, the default branch's
tree at the change's base (a slice another PR delivered, its box checked
here) owes no run and gets no note. A slice whose commit changes, since the
slice before and but for the change's folder, only documentation (`.md`,
`.mdx`, `.rst`, `.adoc`) that nothing else in the repository reads owes no
run either: a run would test nothing for it, so neither its commit nor the
merge check asks for one. A document counts as read, in any language, when
another tracked file that is not documentation names it by its file name or
names one of its folders (a test that opens it, code that embeds it such as
Rust's `include_str!` or reads its folder such as Go's `//go:embed docs`, a
configuration that lists it) or holds a glob over documentation (pytest's
`--doctest-glob=*.md`, an embed pattern); a symbolic link pointing at it or
at its folder reads it too. A folder a tool reads by an implicit default
(mkdocs' `docs/` with no `nav`) is not seen. On doubt it counts as read and
the run is owed: git or a file cannot be read, a tracked file is over 8 MiB,
or the repository holds more than 20,000 files or 64 MiB of them. The same rule holds where the check compares HEAD's tree with the tree
the last test run tested: when every path that differs, but for the change's
folder, is such documentation (a last slice of it, committed after a passing
run), HEAD's tree counts as tested and the merge asks for no other run; any other differing path is refused as before, naming every
path that differs. A deploy or release still needs HEAD's tree to be the tested
one exactly: it ships HEAD itself, and application code may read its documents.
A slice that changes a declared
data-access path is judged by the real-database reach its run recorded
(`data_reach` in the execution record, written by `jhon executions run`); a
run with no pytest-testmon record is not refused for it, as before. What a
slice changed is read from where the change left the default branch: what
the default branch gained since, merged into the change's branch or not,
is never a slice's, so it asks no real-database run (and no slice's size)
unless the change itself modified that file too (T346). A record
with no `data_reach` (an earlier jhon wrote it) is repaired by the same
worktree run: for such a slice, a later run of the same tree that recorded
its reach counts. When no real-database test can reach such a file, the
slice is the owner's: `jhon accept data-access <commit> --reason "<why>"
[--change <name>]` (T350), run by the owner (the safety guard refuses it
from every agent, as `jhon grant`), takes only a slice commit the merge
check holds on that line and records the decision beside the grants, under
`$XDG_STATE_HOME/jhon/accepted/<root key>/<change>/`, with a history; the
merge check then lets that commit through with a note "accepted with `jhon
accept` on <date>: <reason>", and `jhon status` notes it while the merge
check applies it (not for a commit a rebase left behind). The delivery
record a ready merge check writes names each acceptance it relied on
(`accepted`: kind, change, slice commit; absent when none), and the merge
hook holds that record only while each is in the owner's state as the
hook reads it: an acceptance an agent's own check read from a state its
line named (`XDG_STATE_HOME=…`, `HOME=…`) lifts the line in that check,
and the merge is still refused.

A Prism review closes once (T350). A full review of a committed tree
records the commit it reviewed (`reviewed:` in review-prism.md); after it a
code edit asks for a confirmation of the fix, `jhon review start --base
<that commit>` (`jhon_review` with that base, `jhon review run --base`): a
review of only the diff since that commit, what a merged default branch
brought left out unless the change had changed that file by the reviewed
commit, written into the same record under `## Confirmation`. It
passes when the fix brings no new confirmed severe finding and the arbiter
resolves each finding of the full review's correction set; a confirmation
with no full review never passes. A full review is due again only when the
fix is over the ~100K-token cap of one native review (its largest facet
prompt, one measure for `jhon status`, `start` and `record`) or the reviewed commit
left the branch's history; `jhon status` and the merge check say which,
with the command. A record without `reviewed:` reads as before.

A warning is closed once (T350 delivery 2). `jhon review close <id>...
--fixed | --accepted --reason "<why>" [--in full|confirmation]` writes a
WARNING or SUGGESTION of the record under `## Closed` (kept by a
confirmation, carried by a new full review), keyed by its path and the code
its location names at the tree it was found on (whitespace collapsed; a line
under 12 characters with the lines around it; of identical such lines in
the file, which one it is, so a line added above brings the finding back;
no line: the whole file; a missing file or line: a key that matches nothing
later). `--fixed` is taken only once no line of the file in the working
tree gives that key; a BLOCKER or CRITICAL finding is never closed
(its severity is the record's). At `jhon review record` a finding that is
not severe, reported on code whose key is closed, is dropped and counted
(`already_closed: N` in the record and in the JSON); a changed line is a new
finding. The facet, challenger and arbiter prompts carry the closed list
(at most 20 lines) as information, counted against the cap.

After a failed confirmation, its disputed findings (the correction set it
left unresolved, its own confirmed severe findings; none when only a facet
was unavailable) go to the owner: `jhon status`, the merge check and a
refused `jhon review start|record` list them (at most 10: name, severity,
location, claim) with the owner's two commands, and no further
confirmation nor new full review starts, unless the reviewed commit left
the branch's history or the fix is over the cap. A finding's name is short
and names that finding, not only its code: for one of the full review's
correction set, the reviewed commit, its id and its key (it stays the same
through every confirmation of that full review; a new full review gives
new names); for a confirmation's own, its key, severity and claim. Another
finding on the same code is a new dispute. `jhon accept finding <name>`
decides one (the review then passes once none is left); `jhon accept round`
allows one more confirmation after the failing one, so a new failing block
uses it up. A confirmation recorded because acceptances lifted the hold
names each in its block (`allowed-by: round <key>`, `allowed-by: finding
<name>`), and later confirmations carry those lines until a new full
review; the review holds only while each is on record. Both kinds are kept
as `jhon accept data-access` is, noted by status and the merge check, named
in the delivery record and checked by the merge hook in its own state, so an
acceptance read from a state folder an agent's line names never lets the
merge through.

Known gaps: the PR body's naming of each member's PR is a note only (the
gate holds the members' readiness, not the PR's text); the light verify, a
slice over the advisory size and a design the route now asks for stay
advisories; a repair run's record lives in its worktree until the check is
ready; the owner's own merge (on the host's page, or the owner's git) is
never judged.

## A worktree per change

By default a change works on its own branch in the main checkout.
`worktree_per_change: true` in the layout's config (default false; the
set-up never sets it unless the owner asks) gives each change its own git
worktree outside the repository (`<repo>-worktrees/<change>`) on its
branch. The session brief then names the lifecycle: create the worktree
once, then start each command with `cd <its absolute path> &&` (the shell
may reset the directory between calls) and repeat nothing else; run RED
once; a change building on another's undelivered work branches from that
change's branch, and the final message names the branch holding the whole
delivery; delivery puts the work
on the default branch (merged locally when there is no remote or PR flow);
after delivery and archive, `git worktree remove <that path>` and delete
the merged branch, never the worktrees' container or anything outside the
change's own worktree; handoff files go outside the repository. `jhon
status` shows `worktree    per change` (and `"worktree_per_change": true`
with `--json`) only when it is true; any value other than `true` or
`false` is off, with a note naming it.

## An archived change's leftovers

Once the default branch as fetched holds a change archived (its pull
request and its archive merged, by a merge, a rebase or a squash), what the
change left behind goes at the start of the owner's main session (T347): its
linked worktrees, nested ones and detached ones (`<change>-<sha>`, those in
`<change>-worktrees/`) included, and its local branches (the archive's
`docs/archive-<change>` too). The default branch a removal reads is only
a remote-tracking one (origin/HEAD's branch, origin/main, origin/master):
with none, nothing is removed, and `jhon status` names the leftovers with
their commands and says no session start removes them. A branch or a
worktree whose merge base with the default branch already holds the
change's archive was started after it (a new change of the same name): it
is no leftover, never touched nor named. Jhon removes one only when it can
prove that everything in it is on the default branch or is the change's
own record (its folder, its archive folder, its execution record; of a
tool's data only CodeGraph's index, which is rebuilt: Engram's and
jhon-studio's data are work):

- no untracked, modified or staged file outside the change's own paths,
  and no ignored file git would delete with the worktree;
- every path its commits changed since their merge base with the default
  branch holds there the same content (a pull request merged by a rebase
  or a squash counts; a commit never pushed, or one whose work the default
  branch reverted or changed since, does not), and every path any of those
  commits touched is among them: a file added then dropped, or changed
  then put back, is history its tip no longer has, and keeps it. Not
  checked: an intermediate content of a path whose final content is
  upstream (a squash merge loses it too), and commits only a reflog holds;
- for a worktree: not the main one, not the one the session works in,
  not locked, no rebase, merge, bisect, cherry-pick or revert in progress,
  no submodules, no process working in it, no worktree inside it that
  stays; a worktree inside another goes first;
- for a branch: not a default branch, not checked out in a worktree that
  stays, no stash entry made on it, unchanged since it was read; a
  remote-tracking ref is never touched.

Each worktree is removed whole (`git worktree remove`, `--force` only for
the change's own uncommitted record or CodeGraph's index), the deepest
first whatever its change, before its branch is deleted (`git branch -D`),
so a start cut short leaves what the next one finishes; a git that removes
and takes over 10 s is stopped, and what it removed is left and named.
One start takes at most 5 changes and starts none after 4 s; its last line
says how many wait for the next start. It runs once: at a fresh start of
Claude Code's main interactive session (its SessionStart, never a resume, a
`/clear`, a sub-agent's, `-p` or the SDK) and of pi's (the shell's
`session_start` in the TUI at startup, never in a child, print, json or
rpc), never inside the sandbox. The start says one line per thing:

```text
Jhon removed the worktree <path> of archived change <change>: all of it is on origin/main
Jhon deleted the branch <branch> of archived change <change>: all of it is on origin/main
Jhon left the worktree <path> of archived change <change>: 1 untracked file outside the change (src/x.py); `git worktree remove --force <path>` would remove it and lose that
Jhon left the branch <branch> of archived change <change>: its worktree stays
```

The setting `ldd.clean_archived` (on by default) turns the pass off:
`jhon settings set ldd.clean_archived false`, and no session start removes
or says anything; `jhon status` still names the leftovers with the commands
that remove them, and still says a change is archived.

`jhon status` names the same leftovers and why each stays
(docs/status-json.md, `cleanup`), and removes nothing; run inside a worktree
that still has the change active while the default branch has it archived,
it says so (`archived`), and pi's panel shows the change as archived, never
as the session's open change.

## A workspace of several repositories

A change may span an app and its sibling repositories (T57). The primary
repository names them in its LDD config, each a name (`[a-z0-9-]+`) and a
path relative to its top (its main worktree):

```yaml
workspace:
  lib: ../lib
  web: ../web
```

The siblings' files never change: in each, the owner runs `jhon workspace
join <primary>`, which records a pointer under Jhon's state
(`${XDG_STATE_HOME:-~/.local/state}/jhon/workspace/<sha256 of the sibling's
main worktree>.json`); `jhon workspace leave` removes it and `jhon workspace
list [--json]` shows every pointer. Joining and leaving are the owner's acts:
the safety guard refuses them from an agent, as it refuses `jhon grant` and
`jhon mode`, and keeps the pointers' folder from every agent, as it keeps
the grants': that folder itself, through any link into it; a project whose
own path has a `jhon/workspace` folder is edited as any other. A sibling is a member only while its pointer names a primary
whose config lists a path that is the sibling's top; a path is followed only
to a git repository's top, never up from it.

`jhon status` shows `workspace   primary  (lib joined, web not joined)` in
the primary, `workspace   member lib  (primary <path>)` in a member, and
`workspace` with `--json` (docs/status-json.md); nothing outside a workspace.
Its notes name a listed sibling that has not joined, a path that is no git
repository's top, an ignored name or absolute path, and, in a sibling, a
pointer whose primary does not list it.

In a session whose project is the primary or a joined member, the primary
and every joined member are the project for the guards that judge "outside
the project": the vcs guard's and the safety guard's writes (and their
deletions inside a root; removing a member's root itself stays refused), and
the OS sandbox's writable roots, read from the disk with no git process.
Editing a sibling the owner joined needs no `outside-write` grant. A listed
sibling that has not joined, a joined one the primary does not list, and
any other repository stay outside, as before.

A joined member needs no LDD layout of its own: route-guard lets its edits
and commits through, and judges its PR with the primary's record. The
member's branch names the change (its name, a slash a dash: `feat/c1` is
`feat-c1`), and a PR whose diff alters behaviour in the member, by the
member's own route (a member whose diff alters none needs no RED), opens once the primary's change has its RED before GREEN
in `jhon executions` for that member: the primary's own, or the member's own
under `repos.<name>`, never another member's (T331, each member needs its
own RED and then GREEN); and, on the verified route, its independent
verification (a missing light verify is a note). `jhon deliver check
<change> --action merge` in the member holds the same, and is the one
refusal of a member's missing RED (T337): `jhon status` reads it the same
way and notes it, and `jhon archive` archives with a note (above). Linked delivery, the
primary's own PR for a change with members, is below.

The change lives in the primary; its tests may run in every member (T57
slice 6). `jhon executions run <change> --repo <name>`, in the primary or in
any member, runs member `name`'s own projects (each testable one's resolved
test command, then its code checks) in the member, whole and one after
another, and records the run in the primary's record of the change under
`repos.<name>`: `{working_tree, after_working_tree, executions, passed,
complete}`, the member's working tree read before the first command and
again after the last. Without `--repo` a run is the current repository's,
as before; the primary's own run keeps every member's entry. `--affected`,
`--dry-run` and `--jobs` are not taken with `--repo`; a repository in no
workspace, a name the primary does not list, a member that has not joined
and a change the primary does not have are refused (exit 2), with nothing
written. A record with no member's run has no `repos` key.

A member's words name that run (T328): its merge check's reason for a
missing RED before GREEN names `jhon executions run <change> --repo <name>`
while its new test fails (RED), then again once it passes (GREEN), from the
primary, never `--affected <base>` in the primary, which holds no code of
the change; its delivery reasons name the same run; and `jhon status` in a
member with no change names the primary's change, a branch named after it
and that run (`command`: `git switch -c <change>, then from the primary
jhon executions run <change> --repo <name>`), or, on a branch named after
an active change of the primary's, that change's run (`command`: `from the
primary jhon executions run <change> --repo <name>`). `jhon executions run
<change>` started in a joined member for a change of the primary's refuses
(exit 2) with that line, `jhon executions: <change> is a change of the
workspace's primary <primary>, and this is its member <name>: run …, from
<primary>; nothing was run or recorded`, plain, `--affected`, `--dry-run`
and `--json` alike, where it said that `<changes>/<change>/` does not
exist. A member with its own LDD folder and a change of that name, or on
the branch of its own folderless change, records its own run, as before; a
member that has not joined is no member here, and is read as any
repository.

A slice of tasks.md names the repository it is in with a `Repo: <name>`
line under its heading, written as a `Delivers:` line is; `jhon status`
shows it in the slices line (`next Slice 2: lib (0/1 checked, repo lib)`)
and as the slice's `repo` with `--json`.

`jhon deliver check <change>` in a member, for a change of the primary's,
reads the member's entry with the same tested-tree rules as a change's own
run: it passed and finished, its working tree was the same at its end, the
member's tree is clean, and HEAD's tree is the tree it tested (before the
commit, it says to commit with no re-run). The member's risk is its own
diff's; a high one needs the change's independent verification in the
primary. The scenarios and `delivery: change` stay the primary's check's. A
ready check writes the member's `delivery.json` under its git common dir
(`jhon/changes/<change>/`), as every ready check writes its own, so
neither tree changes.

A change that spans members delivers one PR per repository, the primary's
last (T57 slice 7). Its members are the workspace members a slice of its
tasks.md names (`Repo: <name>`) or its record holds a run of
(`repos.<name>`); a name the primary does not list is none. `jhon deliver
check <change>` in the primary also judges each member's delivery, for a
merge, as the check run in that member does, against the member's HEAD and
the primary's record, and is not ready while a member is not ("workspace
member lib is not ready: run `jhon deliver check c` in <path>"): it prints
`member  lib  ready` or `member  lib  not ready` with that member's reasons,
and `members: [{name, ready, reasons}]` with `--json`. A member that has not
joined is not ready, and is named with the owner's `jhon workspace join
<primary>` instead of the check. `jhon status <change>` in the primary shows
them in one line, `members     lib ready, web not ready  (`jhon deliver check
c` in a member says why)`, and as `members` with `--json`.

Route-guard notes the primary's PR (`gh pr create`) for such a change, an
archived one included (its tasks.md and record read under the archive),
unless every member is ready and the PR's body names, for each member, a pull
request of the repository its `origin` remote names,
`https://<host>/<owner>/<repo>/pull/<n>` (read from the member's git config,
with no network): the command line, a heredoc body included, or the file
its `--body-file` names (a note since T272; the merge check holds the
members' readiness). A member with no hosted `origin` is noted with the
command that shows it. A member's own PR keeps the rule above; a change
with no member, a merge, and every repository outside a workspace are
judged as before. A member's run is recorded only while the change is
active: an archived change is named by its own name, its members' RED
before GREEN is read from its archived record, and for a member that is not
ready route-guard says so, leaves the archive where it is and tells the
agent to tell the owner what holds the member; it never says to move an
archive back. Whether the members' PRs merged is not checked.

Route-guard gives the members' check 6 s, well under the 10 s the shell
waits for a guard (T268). When the check runs out of time, the owner is asked
at the top level, and a sub-agent's PR is refused. Either way the message
says the PR may be opened once more (a first read of a large repository can
be slow, and the second is usually not), and, if it is not judged again,
names `jhon deliver check <change>` in each member it could not judge.

### A tool's own data is never project input

CodeGraph's index (`.codegraph/`, `.codegraph-wsl/`), jhon-studio's output
(`.jhon/studio/`) and Engram's data folder (`.engram/`), at any depth, are
left out of every tree Jhon reads, whatever the project's .gitignore says
(T268). That covers a run's candidate and working tree, deliver check,
status, route-guard, the risk of the diff and the route, an `--affected`
run's selection, and the audit's edit-before-red. Git is given
pathspec excludes, so it never reads their bytes. A tree an earlier jhon
recorded with them in it is still the tested tree once they are ignored.
`jhon doctor` warns about each such folder that git does not ignore, with
the `.gitignore` line.

`jhon status`, deliver check and the guards read the working tree into a
private object directory in the system's temporary folder, with the
repository's objects as an alternate. The tree id is the one a run records,
nothing lands in the repository's `.git`, and the folder is removed after.
They hash at most 10000 untracked files or 128 MB that git does not ignore
(measured: about 2 s on the owner's machine). Over that, the check is not
ready, and it names the untracked folders, the largest first, with the
`.gitignore` lines that leave them out. The risk and the route keep the
same budget: past it they judge the tracked changes only. The risk then
says so once, in the same words; the route lists the untracked files but
counts no line of them. Within the budget, a file over 1 MiB is never read
whole. An untracked binary file (a NUL in its first 8000 bytes, as git
tells one) has no content for the risk's rules, as a tracked one's diff has
no added lines. A reading's folder that a killed process left behind is
removed by the next reading once it is 10 minutes old. A write to `.git/info/exclude`
passes since T273 (it changes nothing that runs); the project's
`.gitignore` is where the same lines are shared with the repository.

## The change's state in Engram

The change's record is its state. The engine keeps one copy of it in
Engram, `ldd state: <change>` (type `ldd-state`, topic key
`ldd-state/<change>`, which `engram save --topic` updates in place), written
after a commit that closes a slice lands, after `jhon executions verify`
records a light verify, and after `jhon archive`: the phase, slices done of
the total, the last test run, the delivery, the decisions the handoff's
search finds, and `Refs:` lines, `<kind> <name> @ <path>` from CodeGraph for
the files and symbols the diff touches (no line numbers, at most 20, none
without a `.codegraph/` index). The write never fails or slows the
transition: 3 s at most, one note line on stderr when it fails, nothing when
Engram does not resolve (`JHON_ENGRAM`, else `engram` on PATH) or
`integrations.engram` is off. `jhon context --handoff` searches decisions
by the change, its areas, and the symbol and file names of its diff, so a
decision saved with its code's refs is found from that code.

Inside Jhon's sandbox Engram's folder (`ENGRAM_DATA_DIR`, else ~/.engram)
stays read-only: a writable one would let a sandboxed command steer what
Engram does outside the sandbox. So a state record written there (a
`jhon executions verify` or `jhon archive` from sandboxed bash), or one
Engram refuses on a read-only file system, is queued instead, one file per
record in `<git common dir>/jhon/engram-queue/`, and the note says `jhon:
the state of <change> was queued for Engram; Jhon saves it outside the
sandbox`. The next jhon command run outside the sandbox (the agent's next
tool call runs a jhon hook, in both runtimes, which flushes the queue of
its payload's folder) saves each queued record to Engram from the
repository's main worktree and removes it. The queue is a sandboxed
command's to write, so only a well-formed state record of Jhon's own is
saved: a file named `<time>-<change>.json`, at most 64 KiB, holding exactly
`title` (`ldd state: <change>`), `topic` (`ldd-state/<change>`), `content`
(the state, opening with the change's name) and `project` (the
repository's main worktree, whatever worktree queued it; Engram never runs
in a folder a record names). Anything else (another title, topic or
project, a link, a folder, a file too large) is moved to
`engram-queue/refused/`, which keeps the newest 100, reported on stderr
with its name quoted, and never saved; a write left half-done for a minute
is removed. A flush takes the entries named as a record first, oldest
first, and the others after, and refuses at most 32 entries, leaving the
rest for the next flush, so nothing sorted before a record keeps it from
being saved. No link is followed anywhere on the way: the git common dir
is opened with `openat2` and `RESOLVE_NO_SYMLINKS|RESOLVE_NO_MAGICLINKS`, so
the kernel refuses a link in any component of its path (a linked
worktree's common dir is a path its `.git` file names, which a sandboxed
command may write, under folders it may swap for a link); `jhon/`, the
queue and `refused/` are then each opened relative to the one before with
`O_NOFOLLOW`, and every read, move and removal is relative to those open
folders, never to a path. Engram is run in the main worktree, opened the
same way and entered through that open folder. So a sandboxed command that
swaps any folder on the way for a link reaches nothing outside it. On a
kernel without `openat2` (before Linux 5.6) the queue fails closed:
nothing is read, written or saved, the next jhon says so once on stderr,
and `jhon doctor` warns with the fix, a Linux kernel 5.6 or newer. Where a
seccomp filter refuses `openat2` (`EPERM`, as an older container profile
answers a syscall it does not know) the queue fails closed the same way,
said as `openat2 is refused here (operation not permitted: a seccomp
filter, as a container's, blocks it)`, with the fix `allow openat2 in the
seccomp filter jhon runs under (a container's profile), or run jhon
outside it`: never as a link, and never with doctor's fix to remove the
queue, which would discard the records it holds. One flush takes at most
5 s, its listing, the ages of `refused/`'s entries and its removals
included, and leaves what it did not reach for the next one. When a flush
keeps records, the next jhon says so once on stderr, counting records
only: `jhon: the Engram queue kept <n> records for the next jhon command:
Engram did not take them ("<why>")` where Engram was asked, `Engram was
not asked ("<why>")` where the flush stopped before asking it (no time
left, the main worktree not opened). `jhon doctor` says why Engram did
not take them, or was not asked, how many records wait, how many entries
were refused, and a queue it cannot read, with the fix, every path quoted.
A queue that cannot be written leaves the note `jhon: the state of
<change> was not saved to Engram (…, and the queue "<path>" could not be
written: "<error>"; fix: run jhon doctor)`, its path and error quoted.
A search inside the sandbox fails the same way: `decisions_note` names the
folder the sandbox keeps read-only and says to search with the MCP memory
tool (`mem_search`). Accepted residuals: a sandboxed command can queue a
well-formed record with false content for any change name, saved under
`ldd-state/<change>` (never under another topic or title); and the Engram
project a record lands in is the one Engram derives from the main
worktree's files (its git remote, `.engram/config.json`), which a sandboxed
command can write, as it can for the agents' own saves.

A sub-agent's first message carries, after its brief, what its launch
found: `## Decisions on record`, the decisions of the handoff packet (`jhon
context [<change>] --phase none --handoff`; id, type and title, at most 12
lines, 2 s), and `## Code map`, CodeGraph's `query` and `callers` for up to
8 files and backticked symbols the brief names (at most 4096 bytes, 3 s;
only with a `.codegraph/` index, or, in a change's linked worktree, the main
checkout's, kept to the files the worktree has). pi's shell appends them to
a launch; in Claude Code `jhon hook pre-tool` does, for an `Agent` call of
the main session that the guards allow: it answers with `updatedInput`, the
input as it came with the prompt extended, and `allow` in the default,
`acceptEdits` and `bypassPermissions` modes, no decision in plan or auto
mode. A deny or an ask is answered as before, with nothing added, and so is
a sub-agent's own `Agent` call. Each block is left out on any failure,
timeout or empty result; with neither, the launch is the brief alone. The
blocks open with their own `## ` heading, so a writer's `## Allowed edit
surfaces` ends where they begin.
`jhon-checker` and the Prism facets also get `## Tests to judge`: each test the
change's execution record marks as turned green while only its own test
file changed in its project (`jhon context --judge`), for the arbiter to
judge whether it was weakened; absent when there is none.

## The retired `jhon ldd on|off`

`jhon ldd` is no command any more. A record an old `jhon ldd off` left in
jhon's state (`$XDG_STATE_HOME/jhon/ldd-switch/`) turns nothing off: the
project's LDD rules, its hooks and route-guard bind as in any LDD project.
Its sessions are told once, "LDD is always on with Jhon now; the old
switch-off no longer applies"; the engine records that it told them
beside the record. The safety guard still refuses `jhon ldd on|off` from
any agent, and any write into jhon's state.

- In a Python repository with no marker (no pyproject.toml), `jhon init`
  reports its root as a Python project with no test command when it finds
  no other project; `/jhon-ldd init` runs the tests' command once and,
  when it runs, writes it as `test_command_override` for `"."`.
- In a uv project whose pytest is declared in exactly one extra or
  dependency group, the test command `jhon init` infers names it:
  `uv run --extra <name> pytest` or `uv run --group <name> pytest`,
  which `jhon executions run` gives to `sh -c`. The name is put there
  only when it is a valid Python package-style name (ASCII letters,
  digits, `.`, `_` and `-`, starting and ending with a letter or digit:
  the packaging specifications' name format, which uv reads extras and
  groups by). Any other name (a quoted pyproject.toml key such as
  `"t;touch${IFS}x;:"`) gives no command: `jhon init` and `jhon status`
  say in one line that uv would need that name, shown quoted, that it is
  not a valid extra (or group) name, and that you set
  `test_command_override` for the project in openspec/config.yaml; the
  project is `unknown` and `jhon executions run` does not run it.
