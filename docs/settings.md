# Dashboard setting

`components.dashboard` is a boolean and defaults to `true`. Read the effective
value with `jhon settings get components.dashboard`.

Use `jhon settings set components.dashboard false` to prevent dashboard starts
and automatic restarts, or set it back to `true` to re-enable them. This edits
only that setting in your existing settings file; it does not start or stop a
server. The matching `settings.toml` entry is:

```toml
[components]
dashboard = false
```

The old `integrations.dashboard` key is still retired and has no effect.
A dashboard launch ignores invalid values for unrelated settings, but refuses
unreadable TOML, an unsupported schema version, or an invalid dashboard switch.

Both `jhon update --rollback` and the interactive rollback refuse to activate a
retained release that does not recognize an explicit `components.dashboard`,
whether it is `true` or `false`. This happens before install-record migration,
runtime projection, or any change to the active release or tool versions. No
settings are rewritten. Compatible releases use the original settings file.

Even without a dashboard key, rollback is refused if Pi or Claude Code is
explicitly disabled, its existing projections could be touched, and Jhon cannot
confirm that the retained renderer respects the opt-out. An empty footprint
does not by itself trigger a capability probe or refusal. For a valid explicit
opt-out, Jhon restricts the install to the other runtime even if the excluded
runtime has no files yet. The selected runtime still has to be enabled in the
live settings. This keeps the installer from writing to the excluded runtime
if a manual edit enables it after the switch. Jhon does not move owner links
or substitute a settings copy. Older compatible renderers perform only the
selected runtime's install in this mode; they skip shared work such as
refreshing the CLI link and pruning legacy skills. When the retained renderer
does not report this itself, `jhon update --rollback` prints the notice that
the disabled runtime was skipped and says that the shared installation was not
refreshed. Run `jhon setup` to refresh it from the active release.

If the TOML or its `components` table is malformed, Jhon cannot tell whether
the key is absent. In that case, or when the key is present, rollback requires
a release that is confirmed to recognize the option. Fix malformed settings
before retrying a rollback to an older release. `JHON_SETTINGS=/dev/null`
still means empty settings.

Settings edits, migration, retired-key cleanup, setup, sync, and retained
rollback coordinate on the settings file, not the installation directory or
`HOME`. A writer addressing the same file through a symlink can also report
that settings are busy; retry when the other operation finishes. A different
settings file is not blocked. Writes to hard-linked settings are refused
because an atomic rewrite cannot preserve that alias. A retained release
confirmed to recognize `components.dashboard` can still read hard-linked
settings or settings in a read-only directory when rolling back, and so can a
sync that has nothing to migrate. Both still honor existing settings locks. An at-risk rollback must acquire the settings
lock even if no lock file exists yet.

Rollbacks using different settings files can run read-only preflight checks in
parallel. Jhon creates `.jhon-rollback.lock` in the installation only after a
retained target passes preflight, never when no target is kept or preflight
fails. An incompatible rollback refuses before creating either lock file.
Before activating, Jhon rechecks the active release, selected target, and live
settings under the installation lock. It checks for edits again before keeping
the rollback, including when you accept it in the interactive wizard. A rejected
attempt does not flush the Engram queue. The installation lock stays held
through activation and recovery or acceptance. Like settings lock files, it is
persistent coordination metadata, not a record of a rollback in progress.

Jhon uses persistent `.jhon-settings-*.lock` files beside the settings file
(or in an existing ancestor when its directory does not yet exist). Don't
remove these files while Jhon is in use. Advisory locks on them are released
when the holding process exits, even on a crash. The filesystem must support
POSIX record locks. On NFS, enable locking and use coherent lookups for new
entries (for Linux clients, `lookupcache=positive` or `lookupcache=none` avoids
stale negative lookups during initial creation). This does not coordinate
manual edits or older Jhon versions. A read-only installation directory does
not prevent settings edits. In a writable settings directory, an atomic edit
can replace a readable file with mode `0400` while preserving that mode.

See [the dashboard guide](dashboard.md) for launch and stop behavior.
