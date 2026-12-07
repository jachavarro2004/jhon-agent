# engine/

The `jhon` binary, in Go: the CLI, every hook, and the renderer. One binary
does all of it; `jhon sync` builds it into each release as `build/jhon`, and
the installed CLI and every runtime hook run that copy.

Build it with `go build -o build/jhon ./engine/cmd/jhon` (from the repository
root, where `go.mod` is). A binary outside a release or checkout finds its
tree through `JHON_ROOT`.

## How a call is routed

`cmd/jhon/main.go` hands the arguments to `internal/entry/cli`:

- `jhon hook <name> [args]` runs a hook handler from `internal/entry/hook`
  (`hook.Handlers`), which reads the runtime's JSON payload on stdin and
  answers with an exit code (2 refuses), a message, or an ask.
- `jhon <command> [args]` runs a command registered in
  `internal/entry/cli/cmd_<command>.go`. `jhon help` lists them, and `jhon
  validate` checks that every `jhon <command>` the prose names is one of
  them.

## The domains (`internal/`)

The packages live in seven domains, one folder each under `internal/`. Each
domain has a rule: what belongs in it and what does not. The packages are
listed with their paths under `engine/`.

### `internal/entry/`: where a call comes in

Belongs: reading a command's arguments and printing its output; turning a
runtime's event or payload into a call, and the verdict back into the answer
the runtime expects; the servers and screens a person opens.
Does not belong: any rule about what is allowed. That is `safety/`.

| Package | What it does |
|---|---|
| `internal/entry/cli` | Routes a call; one `cmd_<name>.go` per command. |
| `internal/entry/hook` | The hook handlers (`hook.Handlers` in `hook.go`): `pre-tool`, which runs an agent's guards in one process, `safety-guard`, `vcs-guard`, `framework-guard`, `scope-guard`, `secrets-guard`, `route-guard`, `inspect-guard`, `context-notice`, `return-shape`, `announce-stop`, `format-edit`, `merge-gate`, `agent-hooks`, `session-brief`, `archived-cleanup`. |
| `internal/entry/dashboard` | `jhon dashboard`: the local read-only HTTP server and JSON API. The page itself is the repository's `dashboard/`. |
| `internal/entry/setupui` | The terminal UI `jhon setup` and `jhon update` open. |
| `internal/entry/mcp` | `jhon mcp`: a read-only MCP server exposing `audit` and `status`. |
| `internal/entry/palette` | Rose ink, Jhon's one colour source. |

### `internal/safety/`: whether a call may run

Belongs: deciding whether a call may run, write, read, or leave the machine;
reading what a command line does; the owner's grants; comparing two
releases' verdicts.
Does not belong: reading a runtime's payload format (that is `entry/hook`);
recording what happened (that is `record/`).

| Package | What it does |
|---|---|
| `internal/safety/guard` | What the guards decide beyond one hook: the destructive and outward-facing operations, protected paths, a sub-agent's unbounded wait loops, and a writer's edit surfaces (shared with the audit). |
| `internal/safety/shellparse` | Reads a shell command line as the guards judge it: parses it (mvdan.cc/sh) and reduces it to programs, arguments, redirections, and inline code. |
| `internal/safety/grant` | The owner's time-boxed grants of an ask class (`jhon grant`). |
| `internal/safety/sandbox` | The OS sandbox (bubblewrap) a model-chosen command runs under. |
| `internal/safety/guardreplay` | Before `jhon sync` switches release, compares the two releases' guards over the owner's recent calls; a notice, never a gate. |

### `internal/workflow/`: a change's LDD record

Belongs: a change's LDD record (its state, phases, delivery, and archive),
specs and how a delta spec is applied, the mutation witness, and the
workspace of several repositories.
Does not belong: running tests (that is `testrun/`); whether an action is
allowed (that is `safety/`).

| Package | What it does |
|---|---|
| `internal/workflow/ldd` | The LDD records a change carries: `status`, `context`, `risk`, `deliver`, verification, and `archive`. |
| `internal/workflow/lddconfig` | A project's LDD config: its strict TDD resolution and `worktree_per_change`. |
| `internal/workflow/ldd/layout` | Where a project keeps its LDD record: its config, its changes, the archive, and the main specs. |
| `internal/workflow/requirements` | The structure of a spec file. |
| `internal/workflow/compose` | Applies a delta spec to a main spec (`jhon compose`). |
| `internal/workflow/mutate` | The mutation witness for existing behaviour (`jhon mutate`). |
| `internal/workflow/workspace` | A primary repository and the sibling repositories it joins. |
| `internal/workflow/lddswitch` | Reads the records of the retired `jhon ldd on/off`. |

### `internal/testrun/`: finding and running tests

Belongs: finding a tree's projects, their stacks, and their test commands;
choosing, running, narrowing, and recording test runs.
Does not belong: what a run means for delivery (that is `workflow/`).

| Package | What it does |
|---|---|
| `internal/testrun/discover` | `jhon init`'s read-only project discovery and the resolved projects. |
| `internal/testrun/execution` | Runs and records a change's test runs (`jhon executions`): which projects `--affected` selects, and how pytest-testmon, Nx, and Vitest narrow them. |

### `internal/record/`: reading back what happened

Belongs: reading back after the fact: session audits, the names of the
audit's checks, Jhon's own event log.
Does not belong: deciding (that is `safety/`); the install record (that is
`distribution/session`).

| Package | What it does |
|---|---|
| `internal/record/audit` | `jhon audit`: reads a session after the fact (Claude Code transcripts, pi sessions in `pi.go`), sub-agents included, and reports safety findings and outcomes. |
| `internal/record/auditcheck` | Names the audit's checks, so render can check them without importing audit. |
| `internal/record/telemetry` | Jhon's own events, one JSON line each, and their report (`jhon telemetry`). |

### `internal/distribution/`: building and installing Jhon

Belongs: projecting the prose onto each runtime and validating it; the
manifests of agents, profiles, and integrations; the owner's settings;
`sync`, `publish`, `release pack`, and `update`; the version stamped at build
time; names retired in earlier versions.
Does not belong: the safety rules the settings feed (that is `safety/`);
the screen that edits settings (that is `entry/setupui`).

| Package | What it does |
|---|---|
| `internal/distribution/render` | Projects `prose/` onto Claude Code (`claude.go`) and pi (`pi.go`), validates the prose (`validate.go`), and installs from a release. |
| `internal/distribution/release` | `jhon sync` (build, test, preflight, activate, install) and `jhon publish`, and the roots both resolve. |
| `internal/distribution/update` | `jhon update`: fetches, verifies, and activates a published release. |
| `internal/distribution/manifest` | Reads `prose/agents.yaml`: agents, tiers, capabilities, and the runtime capability matrix. |
| `internal/distribution/profiles` | The owner's model profiles (`jhon profile`). |
| `internal/distribution/integrations` | The one reader of `integrations/<name>/manifest.yaml`. |
| `internal/distribution/settings` | The owner's settings file, `~/.config/jhon/settings.toml`, and its schema. |
| `internal/distribution/session` | The install record, and whether a session predates the last install, so a refusal can say so. |
| `internal/distribution/version` | The version stamped into the binary at build time (`jhon version`). |
| `internal/distribution/retirednames` | Names retired in an earlier version, read as their new ones. |

### `internal/foundation/`: small shared pieces

Belongs: small pieces that know no domain's rules and that two or more
domains use: paths and roots, git state, bounded reads, dates, JavaScript
semantics, regular expressions, TOML, quoting.
Does not belong: anything that decides or records. Three imports break this
today and are recorded in `test/architecture/imports.txt`: `project` imports
`workflow/ldd/layout` and `workflow/lddswitch`, and `vcs` imports
`workflow/ldd/layout`.

| Package | What it does |
|---|---|
| `internal/foundation/project` | The project root of a directory, and where a write may land without asking. |
| `internal/foundation/vcs` | The VCS state of a project root. |
| `internal/foundation/boundedfile` | Reads a file without blocking and within a limit, and writes one without following a link. |
| `internal/foundation/contract` | Reads the values the contracts declare (`prose/contracts/vocabulary.yaml` and small YAML blocks in the contracts). |
| `internal/foundation/toml` | A structural TOML reader, enough for `pyproject.toml`. |
| `internal/foundation/typed` | Quotes a value so fish, bash, zsh, and sh each read it literally. |
| `internal/foundation/lazyregexp` | A regular expression compiled on its first use. |
| `internal/foundation/isodate`, `internal/foundation/jscompat` | Timestamps, JSON, and string rules exactly as Jhon's records and outputs need them. |

## Where a new file goes

- A new file goes in the package whose job it does. A new package goes in
  the domain whose rule says it belongs there.
- A small piece that two domains use, and that decides nothing, goes in
  `foundation/`.
- Never add a package directly under `internal/`, outside the seven
  domains. If no domain's rule fits, the owner decides.
- A new import between packages is added to `test/architecture/imports.txt`
  in the same commit.

## The boundary between entry/hook and safety/

A hook handler in `internal/entry/hook` reads the runtime's payload, asks
`safety/` for the verdict, and turns that verdict into the runtime's answer.
The rules themselves live in `safety/` (`guard`, `shellparse`, `grant`,
`sandbox`). A handler holds no rule of its own about what is allowed.

## Layout

- A Go package is one directory, so each directory's files are flat:
  `entry/cli/` holds one `cmd_<command>.go` per command, and the code of
  `jhon executions` is `entry/cli/cmd_executions.go` plus the
  `testrun/execution` package.
- Unit tests sit beside each package (`*_test.go`), where Go lets them reach
  its unexported names; the black-box conformance suite, which runs the built
  binary from outside, is under `test/` (see its README).
- `entry/cli/cmd_testsuite.go` is the `jhon test` command, not a test: a file
  named `*_test.go` would be one, and left out of the binary.
- The imports between packages are fixed: `test/architecture/imports.txt`
  lists every one, and its test holds the tree to that list. Only
  `cmd/jhon` imports `entry/cli`. The same test keeps the leaf packages
  (`jscompat`, `isodate`, `boundedfile`, `typed`, `contract`, `toml`, and
  `requirements`) from importing anything beyond the few leaves it allows
  them.
