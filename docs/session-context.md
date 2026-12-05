# What a session starts with: lean or full

A Jhon session starts with one of two fixed texts (T146h).

- **Lean** is used when no change is active, or the active change is small.
  It is `prose/lean.md`, rendered for each runtime, and stays under 5 KB
  (about 1.1k tokens). It holds four things:
  - identity, with the reply language (below);
  - the limits that cannot be dropped: a refusal stops that path, not the
    work, credential files, remote work, observed success, and the owner's
    choices, and the rule to keep going (below);
  - the small change's steps;
  - what to read when the work grows.

  The small change's steps are: `git switch -c <name>`; the test first;
  `jhon executions run` while it fails (RED); `jhon executions run` again
  once it passes (GREEN); then `git commit` and `jhon deliver check`, with
  no re-run. That is two runs exactly, with no unit's run between.
- **Full** is used when the active change is not small. It is today's
  orchestrator and always-on layer. The install writes it for each runtime
  as `~/.local/share/jhon/current/prose/full-claude-code.md` and
  `full-pi.md`.

Sub-agents keep the full always-on layer in every case.

## Keep going

Both texts, on both runtimes, carry one rule in the same words (T290):
inside work the owner authorized, keep going until it is done or truly
blocked. A turn ends only on a question asked with the runtime's ask tool
(`AskUserQuestion`, `ask_user`), a refusal the owner must resolve, a job or
sub-agent being waited on, or the finished result; never on an announced
step or a list of work left that the agent can do now. It widens nothing
done without asking: refusals, destructive, outward and owner-only steps (a
commit, push, PR or merge the rules give the owner) and a read-only or plan
request keep their rules. A guard's refusal stops that path, not the work:
the agent applies the fix its text names or does the rest; only the owner
lifts the refusal. A question that waits for the owner goes through the ask
tool, and only such a question makes a turn wait.

When a main-session turn still ends on a step left for the agent ("revisaré
…", "me falta …", "el siguiente paso es …", "queda …", "Próximos pasos:",
"Next: …", "I'll …", "I still need to …", "slice 2 is next"), with nothing
running and no question asked, `jhon hook announce-stop` sends it back once
per owner turn (`agents.act_on_announce`). The reason never says to take
the step unconditionally: if the step is the agent's, inside the work the
owner authorized, it takes it now; if it is the owner's (a commit, push, PR
or merge the rules give the owner; a mode, settings or grant change; sudo;
credentials; a message that leaves the machine), someone else's or another
task's, or nothing is left, it says so in one line and stops. What runs is
pi's shell's count of the agent's running jobs, monitors and sub-agents and
the notices held for the turn's end, published again at every session start
(a `/new`, a resume or a fork), or in Claude Code the background calls in
the transcript whose end no task notification reported; when neither can
tell, nothing is sent back. Not sent back: a close whose left step is the
owner's (delivery, a decision, the owner's review of a diff), on the hard
line or outward (a mode or settings change, sudo, a key or token, an email,
a comment on an issue), handed to the owner or to others ("the next step is
yours", "falta que ejecutes …", QA by the team), of another task, worker or
phase, about data that does not exist, or "none"; a refusal or a block, a
stop, a new session, or a deletion. A closing list is judged by its items:
it is sent back only when one of them is the agent's, and the reason names
those.

## The reply language

Both texts, on both runtimes, carry the same rule (T194): Jhon answers the
owner in the language of the owner's latest own natural-language message.
That covers everything addressed to the owner: replies, progress lines, todo
text, and each question with its header, options, descriptions and
recommended tag. A slash command, a short confirmation ("ok", "sí") or
pasted text does not change it. Harness notes, background notices,
sub-agent results, tool output, skills and summaries are not the owner and
never change it; a sub-agent's result is translated when the main session
relays it. Error text, refusals and quoted output stay literal when
relayed; only the explanation is translated. Artifacts (code, commits,
docs) stay in English, and that is not the reply language.

pi hands the shell's own messages to the model as user text, so each opens
with `[From the Jhon shell, not the owner; it does not set the reply
language]`: the `jhon-full` message, the task notices, the steers and
notices, the todo list block, and the route line. pi's `ask_user`
description says the same of its questions and options. `jhon audit` counts
a user message that opens with the mark (pi records the announce-stop
send-back and the stall continue as user messages) as the shell's, not as
an owner message or answer.

## When the full context loads

- **`jhon status`, both runtimes.** For a change that is not small, the
  first note reads `not small: read <full file> before the next edit`. The
  file named is the one for the runtime the command runs in: pi when
  `PI_CODING_AGENT_DIR` is set, Claude Code when `CLAUDECODE` is set. With
  neither, the note names Claude Code's file and pi's beside it. A small
  change is never told this. Its next command is the bare
  `jhon executions run`.
- **Session start.**
  - Claude Code's main agent definition, `~/.claude/agents/jhon-orchestrator.md`,
    is the lean text. SessionStart hands the full file instead when the
    active change is not small. In print mode, where the definition is the
    system prompt, the full file follows as SessionStart context.
  - pi's `jhon hook session-brief` says `"context": "lean"` or `"full"`.
    The shell appends `~/.pi/jhon/jhon-lean.md` (jhon.json `lean`) or the
    orchestrator (`orchestrator`) to match.
- **pi, mid-session.** The full context arrives as one persisted
  `jhon-full` message, once per session. Two calls trigger it: a
  `jhon status` whose output carries the not-small line, whatever route
  read it (`bash`, `inspect`, or the jhon MCP server's `mcp__jhon__status`
  tool); and a call that may make or select a change, or a `subagent` or
  `subagent_continue` launch (in its `cwd`, else the session's), when the
  engine then says the work is not small (below). A launch on small work,
  or with no change selected, loads nothing (T277). The system prompt is
  never swapped, so its cached prefix holds.
- **Claude Code, mid-session.** PostToolUse adds a pointer to the full
  file, once per session. It fires on the same two triggers: `jhon status`
  (through Bash or the jhon MCP server's status tool,
  `mcp__plugin_jhon_jhon__status`), and a call that makes or selects a
  change, or an `Agent` or `Task` launch (in the session's folder), when
  the work is not small. The full text exceeds the
  10,000 characters a hook's context shows, so the pointer names the file
  instead.
- **A change that appears mid-session, both runtimes.** A fresh
  repository starts lean: no change exists yet. Once the agent makes or
  selects one, the session switches before its next edit, with no
  `jhon status` needed. The moments are a write or edit under the layout's
  changes folder (`ldd/changes/` or `openspec/changes/`, such as a new
  `tasks.md`), and a bash command that switches branch
  (`git switch`, `git checkout`), runs `jhon executions` or `jhon risk`, or
  names the changes folder, and a sub-agent launch. Only at such a moment, and only while the
  session is still lean, the engine is asked as at the start: pi runs
  `jhon hook session-brief` and switches on `"context": "full"` (an
  answer slower than 3 seconds counts as unknown: the session stays lean); Claude
  Code's hook reads the same answer (the active change is not small). A
  small change, or no change, keeps the session lean. Other tools never
  ask.

## pi's tools on a lean session

Until the full context loads, the following tools are registered but
deferred behind `tools_more`:

- `jhon_review` and `m365_read`;
- every Engram tool.

The skills list is deferred too; the `jhon-full` message carries it.

The delegation tools are never deferred: `subagent`, `subagent_continue`,
`task_list`, `task_result`, `task_stop`, `bash_background` and `monitor`
are offered from the first request of every main session, lean or full, on
every provider. pi-claude-bridge reads the tool list only when a prompt
starts, so a tool held back at the start would stay out of reach for the
rest of that prompt.

`tools_more` asked for a tool the session already has answers
`Already enabled: <names>.`, and for a tool it enables
`Enabled: <names> (callable from the next step on).`. On claude-bridge a
tool enabled during a turn reaches the model only at the next prompt, so
both answers end with `On claude-bridge the tool list is read when a prompt
starts, so it is available but reaches the model only from the next prompt:
its absence from this prompt's tools does not make it unavailable.` (`they
are … them` for several), and the enabled one drops the next-step note.

These stay available too: `todo`, `ask_user`, `inspect` and codegraph. A lean
session gets no todo start rule and no start nudge, and the todo tool's
guideline says a small change keeps no list.

## Help

`jhon executions --help` and `jhon executions run --help` open with the
two-line common case: `jhon executions run` while the new test fails (RED),
then again once it passes (GREEN).
