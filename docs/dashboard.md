# Local dashboard

`jhon dashboard` serves the read-only dashboard at `http://127.0.0.1:7480`.
Use `jhon dashboard --port <n>` to choose another loopback port, or
`/jhon:dashboard` in the pi shell to open the current session's audit.

The dashboard's HTML, CSS, and JavaScript are built into `jhon`. Neither
the dashboard server nor `jhon audit <session> --html` needs Node.js or a
separate dashboard installation. To save an audit as an offline page:

```sh
jhon audit /path/to/session.jsonl --html > audit.html
```

Open `audit.html` in a browser without starting the server. It contains
the session's audit data and the current palette, and works even when the
dashboard server is disabled.

The dashboard is on by default. With
[`components.dashboard = false`](settings.md), `jhon dashboard` exits with
status 1 and explains how to re-enable it. Sync, update and rollback leave
existing dashboard processes alone rather than restarting them. Invalid
settings also prevent starts; `jhon dashboard` reports the settings error.

Turning the setting off does not shut down a server that is already running.
Press Ctrl-C in the terminal that runs it, or stop a detached dashboard by
sending SIGTERM to its process. Re-enabling the setting does not start a new
server by itself.

A rollback is refused before activation if the retained release does not
recognize an explicitly set dashboard switch, even when it is `true`. With
no dashboard switch set, rollback can still be refused to protect existing
files of an explicitly disabled Pi or Claude Code runtime. If changing the
switch reports it is busy during rollback, retry after the rollback finishes.
See [dashboard settings](settings.md).
