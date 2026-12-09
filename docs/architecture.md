# Architecture

This page maps the whole repository at one level: what each top folder
holds, how one tool call reaches a verdict, and how `jhon sync` builds and
installs a release. Each folder's own README has the detail.

## The top folders

| Folder | What it holds |
|---|---|
| `engine/` | The Go source of the `jhon` binary: the CLI, every hook, and the renderer. Map: `engine/README.md`. |
| `shell/` | `jhon-shell`, the pi package, in TypeScript. It talks to Jhon only through the binary. Map: `shell/README.md`. |
| `dashboard/` | The dashboard's browser page and its tests. The server behind it is in the engine. See `dashboard/README.md`. |
| `prose/` | Everything an agent reads: `prose/agents.yaml`, the orchestrator's texts, the contracts, the agents' bodies, the skills. See `prose/README.md`. |
| `runtimes/` | The parts that run inside a runtime as they are; today the Claude Code plugin in `runtimes/claude-code/plugin/`. See `runtimes/README.md`. |
| `integrations/` | One manifest per integration (`integrations/<name>/manifest.yaml`), built into the binary. See `integrations/README.md`. |
| `test/` | Black-box tests that run the built binary and judge its output, exit code, and files. See `test/README.md`. |
| `tools/` | Tools for working on this repository: the benchmarks, the git hooks, the coverage matrix, and more. Nothing here is installed. See `tools/README.md`. |
| `docs/` | User and maintainer guides, and the README's images. See `docs/README.md`. |
| `third_party/` | Dependencies Jhon patches locally. See `third_party/README.md`. |
| `openspec/` | The LDD config for working on this repository. |
| `.github/` | GitHub workflows and templates. |

## engine/: seven domains

The engine's packages sit in seven folders under `engine/internal/`. Each
folder has a rule of what belongs in it; `engine/README.md` states each rule
and lists every package.

- `entry/`: where a call comes in: the commands, the hook handlers, the
  dashboard's server, the setup screen.
- `safety/`: whether a call may run: the guards, the shell-line reader, the
  owner's grants, the OS sandbox.
- `workflow/`: a change's LDD record: status, specs, delivery, archive.
- `testrun/`: finding a project's tests and running them.
- `record/`: reading back what happened: session audits and Jhon's own
  events.
- `distribution/`: building and installing Jhon: rendering the prose for
  each runtime, settings, `jhon sync`, `jhon update`.
- `foundation/`: small shared pieces that know no domain's rules: paths,
  git state, dates, quoting.

`engine/cmd/jhon/main.go` is the binary's start. It hands every call to
`engine/internal/entry/cli`.

## shell/: jhon-shell

As it stands today:

- `shell/extensions/`: the five entry points pi loads (`jhon.ts`, `ui.ts`,
  `pretty.ts`, `todo.ts`, `quiet.ts`). They register the shell with pi.
- `shell/lib/`: the code behind them. Most modules sit directly in this
  folder: sub-agents, the guards' bridge to the binary (`lib/guards/guards.ts`),
  the sandbox, settings, telemetry.
- `shell/lib/conversation/`: the main session's startup, context, prompts,
  compaction, profiles and stop announcement.
- `shell/lib/workflow/`: worktrees, changes, reviews, and the task list.
- `shell/lib/ui/`: what is drawn in the terminal. `lib/ui/customize/` holds
  the settings screen, `lib/ui/primitives/` the low-level drawing.
- `shell/themes/` and `shell/fixtures/`: pi themes (none today) and the
  reference theme.
- `shell/test/`: the shell's tests, with `test/conversation/` and
  `test/workflow/` beside their code's folders, the shared
  helpers in `test/support/`, and the input data in `test/fixtures/`.

The engine decides whether an action is allowed. The shell turns pi's call
into a question for the binary and shows the answer.

## How one tool call reaches a verdict

1. An agent wants to run a tool, such as a shell command or a file edit.
2. The runtime asks Jhon first. Claude Code runs the plugin's hook
   (`runtimes/claude-code/plugin/hooks/hooks.json`), which runs
   `jhon hook agent-hooks <agent>`; that runs the hooks the agent's rendered
   definition names, among them `jhon hook pre-tool`. pi runs the shell's
   `shell/lib/guards/guards.ts`, which runs `jhon hook pre-tool` itself. Either way
   the call goes to the binary as JSON on stdin.
3. `engine/internal/entry/hook` reads that JSON. `pre-tool` runs each of
   the agent's guards (`safety-guard`, `vcs-guard`, `scope-guard`, and the
   others) in one process.
4. The guards ask `engine/internal/safety/` for the verdict:
   `safety/shellparse` reads what a command line does, `safety/guard`
   decides whether it is allowed, and `safety/grant` holds the owner's
   grants that let an asked call through. With the sandbox on, the model's
   command runs inside `jhon sandbox run` (`safety/sandbox`), so the kernel
   keeps its writes inside the project.
5. The hook gives the answer back to the runtime: exit code 0 lets the call
   run, exit code 2 refuses it with a reason, or it asks the owner. pi's
   shell refuses a call whose guard does not answer in time.

## How `jhon sync` builds and installs a release

`jhon sync` runs from a checkout (`engine/internal/entry/cli` hands it to
`engine/internal/distribution/release`):

1. It refuses a working tree with uncommitted changes.
2. It copies the committed HEAD into `~/.local/share/jhon/releases/<commit>/`
   and builds that release's binary, `build/jhon`.
3. It preflights the release: its Go tests in short mode (foundation/typed's
   two whole-Unicode sweeps check a fixed sample, and four costly sandbox and
   discover tests are skipped; `jhon test` and CI run them all and check
   every rune), then the renderer's checks. A
   release that fails is removed, and `current` stays where it was.
4. It compares the installed release's guards with the new one's over your
   recent calls (`safety/guardreplay`) and lists every verdict that changed.
   This is a notice, not a gate. See [Sync](sync.md).
5. It switches `~/.local/share/jhon/current` to the new release.
6. It installs from the release: `engine/internal/distribution/render`
   writes what each runtime reads, for Claude Code and for pi
   (`~/.pi/jhon/`).
7. It reports the sessions that started before this install.

Every hook then runs the release's own `build/jhon`.
