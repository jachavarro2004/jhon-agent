# jhon sync: the guards' changed verdicts

`jhon sync` builds a release from the committed HEAD, preflights it, switches `~/.local/share/jhon/current` to it and
installs from it (`jhon sync --help`). Once the new release passes its preflight and before the switch, it compares the
guards of the installed release with the new release's guards over your own recent calls, and lists every verdict that
changed (T345). This is a notice, not a gate: the install goes on whatever it finds, and the exit code is the same.

If activation reports a failure after switching, sync puts back the previous `current` link and the generated files
it may have changed. It also restores the modern and legacy install records if activation fails, including during
preflight. A first install removes the projections it created. When Claude Code is enabled, activation refuses a
non-regular target at `~/.claude/CLAUDE.md`, even through a symlink. It checks before running the incoming release's
preflight (including older releases), and checks again when saving the runtime projections. A missing file or dangling
link is still skipped, and a disabled Claude Code runtime leaves this path alone.

Recovery saves `CLAUDE.md` only when the renderer would remove a Jhon block. A readable regular target that needs no
write is left alone, even if it has another owner, no Markdown extension, or exceeds the backup size limit. A write
still requires a user-owned Markdown file within `HOME` that is not hard-linked and fits the backup limit. Malformed
markers are still reported by the renderer. Recovery preserves a legacy install-record symlink without copying its
target. It reports a detected write through that link if activation fails. It does not copy pi credential files and
removes only matching credential links that were absent before activation. If recovery itself fails, sync reports the
original failure and names what it could not restore. This does not cover abrupt termination.

Sync may migrate old settings so the renderer can read them. If sync reports failure, it removes the settings,
backup, and install-record migration created during preparation, along with newly created parent directories that are
still empty. The legacy files and unrelated entries are left in place. Sync can remove the migrated install record after
an in-place installer update, but never removes a replacement at that path as part of preparation cleanup. If an
artifact cannot be restored, the command names it. Sync can ask for hook
approvals before building, but only records them after success. This preparation cleanup does not cover abrupt exits.
If the migrated settings opted in to telemetry, sync can still record its own failure after cleanup, without keeping
those settings or opting future commands in.

## What it reads, and what it does not touch

- **Your calls.** The tool calls of your sessions changed in the last 7 days: Claude Code's under
  `~/.claude/projects/` and Jhon's pi sessions under `~/.pi/jhon/sessions/`. Each distinct call counts once,
  newest first, up to 300. A sub-agent's call is judged as that sub-agent made it. A call whose folder no longer
  exists, a tool no guard judges, and a session the reader cannot read are skipped. A session is skipped whole when
  its transcript, a sub-agent's transcript or meta file, or a saved tool result is not a regular file (a link, a FIFO,
  a device) or is over 64 MiB. Nothing leaves your machine.
- **Your state, as a copy.** Your modes, grants, always grants, session grants and workspace joins are copied into a
  scratch folder of the comparison's own, so both releases judge under your mode and grants. Neither release can
  write your copies of them.
- **How a call is judged.** Each release judges each call with one `jhon hook pre-tool` run in the call's own folder.
  It runs with its own home, state, caches and TMPDIR in the scratch folder, with telemetry and Engram off and the
  sandbox off (the sandbox is no guard), and git reads take no lock. The guards get the arguments of your installed pi
  configuration (`~/.pi/jhon/jhon.json`), or the defaults when there is none.
- **Its bound.** 20 seconds for the whole comparison, reading your sessions included, 4 calls at a time. At the end
  of the budget every running process is killed with its process group, and the line says how many calls were
  compared. A run that prints more than 1 MiB on its output or its errors is killed with its group and counts as not
  answering. The scratch folder is removed afterwards.
- **A signal.** SIGINT (Ctrl-C), SIGTERM or SIGHUP during the comparison kills every process group of the
  comparison and removes its folder. The sync then dies by that same signal before the switch, and prints nothing
  more: `current` stays on the installed release. Before and after the comparison, the sync handles signals as it
  always did.

## What it prints

Nothing when there is nothing to compare: a first install, the same release again, or no recent call. Otherwise one
line under the release, and one line per changed verdict, stricter first:

```text
  guards: 214 of your calls of the last 7 days, judged by the installed Jhon (226d635) and this one (a473141): no verdict changed
```

```text
  guards: 214 of your calls of the last 7 days, judged by the installed Jhon (226d635) and this one (a473141): 3 stricter, 1 looser
    ask, was allow: docker … (~/work/api): allowed by `jhon grant deploy --root ~/work/api`
    refuse, was allow: git branch … (~/work/api): fix: run it in your own terminal
    ask, was allow: Edit ~/work/web/src/x.ts (~/work/web, sub-agent jhon-builder): report it
    allow, was ask: git push origin … (~/work/api)
  the install goes on: a changed verdict is a notice, not a gate
```

Each stricter line shows what allows the call: the grant the new ask offers, or the new answer's first line that
names a fix or a grant. When there is neither, it says "report it": the new release stops a call that worked, and
nothing you can grant brings it back. At most 10 change lines are shown, then `and N more`.

A call never shows an argument's value. A shell command shows its program's name and at most three plain words of
its first line, then `…` when anything was left out. A plain word has no leading `-` and no `=`, `:`, `/`, `@`,
quote, `$` or backtick, and the words stop at the first one that is not plain or at a shell operator. So
`mysql -u root -pX db` shows `mysql …`, `git clone https://u:p@h/x` shows `git clone …`, and `git branch -D old`
shows `git branch …`. A file tool shows the tool and its path, with your home as `~`. Every shown call, and every fix
line taken from an answer (which may quote the command), then has its credential-looking values replaced by `…`:
a key block, a URL's user and password, an `Authorization`, `X-Api-Key` or `PRIVATE-TOKEN` header, curl's `-u`,
mysql's `-p<password>`, an AWS key id, and the value of an option or a variable named for a password, token, secret,
key or auth. Then it is cut to 160 characters and escaped.

When the comparison cannot be made, one line says why. The install goes on:

```text
  guards: not compared (the installed Jhon's guards did not answer within 20s); the install goes on
  guards: not compared (this release's binary cannot run: exec format error); the install goes on
  guards: compared 180 of 300 of your calls of the last 7 days before its 20s ran out, judged by the installed Jhon (226d635) and this one (a473141): no verdict changed
```

`jhon sync --no-guard-compare` skips the comparison. There is no setting for it.

## Limits

- Verdicts are compared, not the wording of an answer: a refusal reworded under the same verdict is not listed.
- With the sandbox off, a verdict that only the sandbox's wrap would change is not compared.
- A Claude Code call is judged with the guard arguments of pi's configuration, not with its agent's own hook
  arguments.
- Your state is copied when the sync runs. A grant that expired since the call was made judges the call in both
  releases alike.
