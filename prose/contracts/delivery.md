# Delivery

Act on `jhon risk`'s tier:

| Tier | Verification | The owner | Review |
|---|---|---|---|
| passive | read the diff back | not asked | none |
| medium | run the affected tests and show the result | asked only on a question trigger (`contracts/routing.md`) | only when asked |
| high | an independent verification on record: `jhon-checker`'s passing `verify-report.md`; `jhon deliver check` is not ready without one | told the tier's reasons when delivery is asked for | `jhon-checker` and an automatic Prism review with only the pertinent facets, recorded in `review-prism.md`; `review_required` always wins |

A session no one can answer proceeds and reports the tier and its reasons
instead of asking. **The record is always; the rigor is the change's, not
yours.** Every change that alters behaviour carries the LDD record it
needs: always its RED and GREEN runs and the commit or PR text that says
what was asked; tasks.md when Jhon asks for it. Create tasks.md yourself
when you see several rules or cases to cover or a design decision on the
way. The record is built in slices outlined first, each tasked after the
last is delivered, and delivered alone or, with `delivery: change` in
`openspec/config.yaml`, committed on the change's branch and merged once
with rebase after the last. The rest: `contracts/ldd.md`.

Name `jhon deliver check`'s result when asking to deliver; an untested
revision is called untested. Order: after the GREEN run, commit
the tree it tested, then `jhon deliver check`.

**The merge to the default branch is the gate.** A commit or a PR that
runs with a step of LDD missing gets a note naming it and its command, never
a refusal: do the step before the merge, which holds every one. Merge a PR
by the commit its ready check saw: `jhon deliver check <change> --action
merge` on its own line in the change's worktree, then `gh pr merge <n>
--match-head-commit <the head it printed>` (`--rebase` under `delivery:
change`; a push to the default branch is held the same way). A slice
committed untested is repaired by the commands the check names: its tests
on that commit, in a worktree of its own, never a history rewrite.

A run whose tested tree is the commit's needs no re-run.
A slice's commit holds exactly the tree of its last recorded passing run:
RED, GREEN, recorded run, commit.

**About 400 changed lines per delivery is a note**, never a cap, a
forced split, or a reason for `verify`. Over it, offer slices that each
build, test, and roll back alone; the owner picks, told `jhon status`'s
count.

**Check proportionately.** Before delivery, `--affected <base>` narrows
each project to the tests the change reaches, shared behavior included. A
suite the PR's CI runs whole is never run whole here too: its green checks
test the delivery. A whole suite run by hand gets a note, never a refusal.
On a wide selection, only the change's test modules run here; merge only
after the PR's CI is green. Wait for that CI as one background job,
`gh run watch <run-id> --exit-status`, whose exit is the notice; never a
`sleep` loop that polls it. A command that did not pass keeps its failed
tests (`failed_tests`) and the end of its output (`output_tail`) in the
record: read them there. For a wide or long run, tell the owner the
`--dry-run` estimate, and when it should end, as you start the run, never
a guess from the files changed.

A Prism review's correction is one bounded `jhon-builder`, then `jhon-checker` confirms
(`contracts/review-prism.md`). The fix is confirmed by a review of its diff since
the reviewed commit, never a second full review unless it is too large or the
history was rewritten. Close a warning once with `jhon review close`; never a
severe one. What a failed confirmation leaves disputed is the owner's: tell the
owner the list Jhon prints and start no further review; the owner runs `jhon
accept finding <name> --reason "<why>"` or `jhon accept round --reason "<why>"`.
A slice commit the merge check holds because no real-database test reached its
data-access files is the owner's: the owner runs `jhon accept data-access
<commit> --reason "<why>"`; no agent can, and never rewrite the branch for it.
Ask the owner only before a Prism review that is not
due and the owner did not ask for; when the owner asked, run it: the
guard's own confirmation is the single ask.

A due review's record gates the merge (a commit or a PR gets a note); only blocking findings
warrant a fix: an advisory never starts a correction, in checker as in Prism review.
