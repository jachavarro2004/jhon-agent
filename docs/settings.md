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

When rolling back to a release that predates `components.dashboard`, Jhon omits
only this key from the private settings view used by that release's renderer.
This preserves choices such as `runtimes.pi = false` during activation without
editing your settings file. The older binary itself does not gain support for
the new key.

See [the dashboard guide](dashboard.md) for launch and stop behavior.
