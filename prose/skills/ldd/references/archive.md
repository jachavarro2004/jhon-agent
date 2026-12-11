## Archive

Archive only a change with a folder and its RED before GREEN on record
(`tests.red_before_green` in `jhon status --json`); `jhon archive` refuses
one without it, except a change that alters no behaviour while its diff
against the default branch is not empty. A change with no folder has
nothing to archive: its commit or PR text and its runs are its record.

Close a change: merge its delta specs into the main specs, then move it into
the archive. File content never passes through the model: compose and move
with the tools below, never by reading and rewriting files.

1. `jhon status {change-name} --json`: record in the archive report, as
   facts, any unchecked task and a verification that did not pass. Report the change as it is at close, not as an earlier report
   described it.
2. For each delta spec with a main spec, run
   `jhon compose "openspec/specs/{domain}/spec.md" "openspec/changes/{change-name}/specs/{domain}/spec.md"`.
   A nonzero exit wrote nothing: report `blocked` with its stderr, and do
   not archive.
3. For a domain without a main spec, copy the file with the shell and check
   it:
   ```bash
   mkdir -p "openspec/specs/{domain}"
   cp "openspec/changes/{change-name}/specs/{domain}/spec.md" "openspec/specs/{domain}/spec.md"
   diff "openspec/changes/{change-name}/specs/{domain}/spec.md" "openspec/specs/{domain}/spec.md"
   ```
4. From the project root, run
   `jhon archive "{change-name}" "YYYY-MM-DD"`
   with today's date. It refuses an existing destination, moves with
   `git mv` or `mv`, and checks the result with `diff -r`. Include its
   `method:` and `readback:` lines, or its stderr, verbatim; a failure is
   final.
5. Deliver the archive yourself, by a slice's path
   (`contracts/delivery.md`): commit it, with the archive report in the
   commit's message or the pull request's description, never as a file
   (the archive folder holds only what `jhon archive` moved); push the
   branch and open the PR; in the change's worktree, run
   `jhon deliver check {change-name} --action merge` on its own line,
   then `gh pr merge <n> --match-head-commit <the head it printed>`
   (`--rebase` under `delivery: change`). When the check stays not ready
   (for example, the change has no RED before GREEN on record), report its
   reasons to the owner and do not merge. Save to Engram only a
   non-obvious decision.
6. `jhon archive`'s last line suggests a fresh session for the next
   change: pass it to the owner once.

Archive after the change's code is merged, on a branch of its own: its
check is ready only for a branch that carries the archive (the moved
folder and the main specs its delta specs compose into) and nothing else,
with the change's RED before GREEN on record. Anything else goes with a
change of its own.
