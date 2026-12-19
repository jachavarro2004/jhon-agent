## Components

Jhon works the same whether everything is installed, only some components,
or only the core (T234). This contract names the install profiles, the
components, the version each boundary declares today, and what a component
may and may not change. `jhon doctor`'s components section reports it.

### Install profiles

| Profile | What decides it |
|---|---|
| Claude Code only | `runtimes.claude_code` true, `runtimes.pi` false |
| pi with jhon-shell only | `runtimes.pi` true, `runtimes.claude_code` false |
| Claude Code and pi with jhon-shell | both true |
| no runtime | neither on: no `runtimes.*` setting is true, and a runtime with no setting is not found (the settings refuse both false); doctor names `jhon setup` |
| With or without the optional tools | each optional integration's setting: `integrations.context7` (on by default), `integrations.studio` (off by default), `claude_code.connectors` for Microsoft 365 (off by default) |

A runtime with no setting is on where it is found: its folder under the
home (.claude, .pi) or its program on PATH. The settings refuse both
runtimes off. `jhon setup` picks the runtimes and jhon-studio;
`jhon settings set` changes any of these settings.

### Components and the version each declares

| Component | Version today | Declared in |
|---|---|---|
| core: the `jhon` binary (guards, sandbox, LDD, audit, delivery, renderer) | the release version (`jhon version`; 0.0.0-dev in a development build) | `engine/internal/distribution/version/version.go`, stamped at build |
| shell: jhon-shell, the pi package | the release version, the binary's (0.0.0-dev in the repository), and the contract it speaks, `jhon.shell/v1` | shell/package.json (`version`, stamped at packaging with the binary's version by `jhon release pack` and `jhon sync`, as are the root `version` entries of shell/package-lock.json; `jhon.contract`); `jhon release pack` packs it as its own artifact, `jhon-shell-<version>.tar.gz` (the folder `shell/`), beside the core's `jhon-<version>-linux-<arch>.tar.gz`, which holds no `shell/` (a commit with no `shell/` is refused before the build, nothing packed), and `jhon release install` makes it the release's `shell/` when it lies beside the core, refusing one stamped with another version or owned by another user than the core's owner (nothing changed), and replacing an existing release's shell and binary as one step; test/release/shell_version_test.go in the source holds the version equal to the binary's; the binary's side of the contract is `shell_contract` in `contracts/vocabulary.yaml` |
| dashboard: the browser page `jhon dashboard` serves | no declared version | dashboard/CONTRACT.md lists its surface |
| Engram (required for now) | pins the version its manifest's `doctor.version` names | integrations/engram/manifest.yaml |
| CodeGraph (required for now) | pins the version its manifest's `doctor.version` names | integrations/codegraph/manifest.yaml |
| Context7 (optional) | no declared version: a hosted endpoint, nothing installed | integrations/context7/manifest.yaml |
| Microsoft 365 (optional) | no declared version: a claude.ai connector | integrations/m365/manifest.yaml |
| jhon-studio (optional) | the version Jhon was tested with, never a pin; its answer names the jhon it requires | integrations/studio/manifest.yaml |

### How jhon-shell reaches an install

The shell lives in the release's `shell/`, so the one `current` link
activates the pair. `jhon sync` takes the checkout's `shell/`;
`jhon release install` takes `jhon-shell-<version>.tar.gz` lying beside the
core, opened once without waiting (a link, or what is not a regular file
such as a FIFO, is refused), its checksum and unpack of that one open file
and its owner judged on it, or on its entry when it cannot be opened. The
`.sha256` beside the core or the shell is read only when it is a regular
file of at most 4 KiB: a link, a FIFO, a directory, a larger file or one
that cannot be opened is refused. `jhon update` (plain, `--json`, the update screens
and setup's), with pi on and a core artifact that holds no `shell/`,
downloads the shell's three assets, found by name in the same release,
beside the core, verifies them as it verifies the core (the sha256, then the
cosign keyless signature of the release workflow), and installs the pair
before `current` is switched: any failure (a missing asset, the checksum,
the signature, the version stamped in the shell) changes nothing, and what
was active stays active. A core that holds `shell/` (a release from before
the two artifacts) installs as it did; with pi off no shell is downloaded.
A core installed alone (by an updater that knows one artifact, by
`jhon release install` of a core alone, or by the installers, which
download only the core) gets it from its own binary: with pi on, a released
version, in the step that installs the runtimes from the release
(`jhon render-engine --install`, which activation and `jhon setup`'s Install
step run), once the runtimes are installed, fetches
`jhon-shell-<version>.tar.gz` with its sha256 file and its cosign bundle
from release `<version>`, checks the sha256, the cosign keyless signature (the
release workflow, as for the core) and the version stamped in it, and places
it as the release's `shell/` (a `shell/` with no `shell/package.json` is
replaced). When it cannot, the other runtimes are installed already, and
the step fails naming the artifact, why, and the fix (run
`jhon setup` again); nothing of the fetch is left, and a `shell/` it would
have replaced is as it was. With pi off, a `shell/package.json` already
there, or a development build, nothing is fetched. While the active release
has no `shell/package.json`, `jhon doctor` warns and `jhon start pi`
refuses, both naming `jhon setup` (`jhon sync` from a source checkout).

### Recovery during setup

`jhon setup` and **Change setup** on the update screen apply component
choices using the active release, including its version for tool
compatibility. They publish settings only after all settings edits
validate. Publishing replaces a settings symlink, including a dangling
one, without writing through it. A runtime or managed tool failure,
receipt cleanup failure, or terminal exit during an unfinished install
restores the prior settings, managed tool links, generated runtime files,
and install records. That includes undoing a legacy install-record
migration or a shell added to the active release during the attempt.
Recovery keeps prior settings bytes and mode, a literal settings symlink,
or the prior absence. Nothing is reinstalled to restore that state.

The attempt stays provisional until the wizard finishes successfully;
**Retry** starts another attempt with the selected choices. Setup reports
anything it could not restore alongside the install or terminal error.
It leaves settings that another process has replaced or edited alone
when it detects the change, refuses to write through an unsafe linked
`CLAUDE.md`, and does not relink an unverified older tool release. A file
that needs no `CLAUDE.md` update is left alone. Downloaded tool releases,
external installs, and development clones are not removed. Setup does
not switch the active core release or cover abrupt exits.

### Recovery of managed tool links

After the core step, `jhon update` (plain, `--json`, and the update screens)
and `jhon update --rollback` process enabled tools installed by Jhon. An
operation error or a failure to clean up a tool recovery receipt fails that
batch. Jhon restores tool command links in reverse order. Plain, JSON, and
interactive updates and rollbacks also restore the prior core and shell,
active release link, runtime projections, and install records if activation
already switched. Dashboard restart waits until successful settlement. If a
JSON update switched to a new core but the batch fails, it reports `failed`,
not `updated`.

In the update screens, a ready result is still provisional: **Done** or
`q` on that screen accepts it, while terminal shutdown or Ctrl-C stops and
drains the current command before restoring the previous state. Choosing
**Roll back** from a provisional update restores the exact release that was
active before the attempt, even if the running executable reports an older
version. It undoes that attempt's tool links without selecting another core
or tool predecessor or restarting the dashboard. **Retry** after a failed
standalone rollback retries the same release. **Change setup** still uses the
active release and does not install the selected tools twice. If final cleanup
reports an error after interactive core settlement is irreversible, Jhon keeps
the tool links with that activation, reports the error, and does not restart
the dashboard.

Jhon reports anything it could not restore or clean up alongside the original
error. For an older tool install whose prior release cannot be verified, it
reports incomplete recovery rather than relinking an unverified release.
Recovery does not delete downloaded tool releases or cover abrupt exits.
External installs and development clones are left alone. `--json` still
installs; `--check` (with or without `--json`) does not install, relink or
migrate install records.

### Boundaries and their versions

| Boundary | Version | Declared in | Checked |
|---|---|---|---|
| binary and jhon-shell | `jhon.shell/v1` | `contracts/vocabulary.yaml` (`shell_contract`), shell/package.json; test/release/contract_test.go in the source holds them equal | by the shell at load (`jhon contract --json`), and by `jhon doctor` |
| integration manifests, and a cli tool's `integration --json` answer | `jhon.integration/v1` | `engine/internal/distribution/integrations/integrations.go` (`Schema`), `engine/internal/distribution/integrations/compat.go` (`Contract`); each manifest's `schema:` | manifests by `jhon validate`; a cli tool's answer by `jhon start`, `jhon setup` and `jhon doctor` |
| settings file | `schema = 1` | `engine/internal/distribution/settings/settings.go` (`Schema`) | when the settings are read |
| execution record | `jhon.execution-record/v2` | `contracts/vocabulary.yaml` (`execution_record_schema`) | by the engine that reads it |
| pi session entries | `jhon.session/v1`, `jhon.delegation/v1` | `engine/internal/record/audit/pi.go`, beside the shell's constants | by the audit that reads them |
| install record and the dashboard's API | no declared version | `engine/internal/distribution/session/stale.go`; dashboard/CONTRACT.md | not checked |

A settings file with another schema is not used: `jhon settings` names the
problem, the runtimes fall back to detection and the optional tools stay off.

### What a component may add, and may not change

- **It adds a surface:** a command, a prompt, a plugin, an MCP server's
  tools, a setup row, a section of `jhon doctor`.
- **It never changes a decision of the core:** what the guards refuse or
  ask, the sandbox, LDD's states and gates, the audit, or a delivery
  decision. The same call gets the same decision in every profile.

### A version that differs

A version that differs is one note or warning with its fix, never a
refusal of the work. The one refusal that stays: jhon-shell refuses every
call a guard would judge while its contract differs from the binary's, and
names `jhon sync`. A cli tool whose answer does not fit this jhon is off for
that run, with one note naming the fix.

### A component that is absent

An absent component is never an error. Its command or check gives one
message that says what is missing and the fix (`jhon setup`, or how to
install the program when setup does not install it), and the component's
settings and data stay where they are.
