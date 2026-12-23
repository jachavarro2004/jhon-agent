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
settings are rewritten. Compatible releases use the original settings file,
and an absent key does not block a rollback.

If the TOML or its `components` table is malformed, Jhon cannot tell whether
the key is absent. In that case, or when the key is present, rollback requires
a release that is confirmed to recognize the option. Fix malformed settings
before retrying a rollback to an older release. `JHON_SETTINGS=/dev/null`
still means empty settings.

While a rollback activates a retained release, `jhon settings set
components.dashboard …` for the same installation reports that the setting
is busy instead of waiting. Retry when the rollback finishes. The commands
coordinate on the existing installation directory without creating a lock
file. This does not coordinate with manual edits, older binaries, or commands
using a different installation directory, even if they name the same
settings file. Rollback refuses to proceed if the filesystem cannot lock
the installation directory.

See [the dashboard guide](dashboard.md) for launch and stop behavior.
