# tools/guarddiff

The guards' verdict differential (T128f). It feeds every line of a checked-in set to the guards of two jhon
binaries, as Claude Code calls them, and prints each verdict that differs. It is the gate for moving guard code
into the sandbox: every changed verdict must be listed and accepted, and the pre-push hook runs it against the
last release.

```sh
go run ./tools/guarddiff --old <jhon> [--old-root <tree>] --new <jhon> [--new-root <tree>] [--allow tools/guarddiff/allow.tsv] [--jobs 4] [--texts]
go run ./tools/guarddiff gen-fuzz      # rewrites test/guards/corpus/fuzz.tsv from its seed
```

`--jobs` is how many hook calls run at once: 4 by default, because the owner works on the machine it runs on (one
per CPU, the old default, drove a 16-CPU machine's load to about 40 even niced). Raise it on a machine of its own.

`--texts` (T317) also compares, where both binaries give the same verdict other than allow, the answer's whole text (a
refusal's stderr, an ask's reason, the fixtures' path written `<SCRATCH>` and each binary's `--old-root` or `--new-root`
`<ROOT>` and its own state folder `<STATE>`; give each a tree that is a git repository, as a source checkout is, or the two name different sources): each that differs prints as `id  guard
verdict  TEXT CHANGED  "<old>" -> "<new>"`, then `guarddiff: <n> changed texts of <m> answers with the same verdict`, and
the exit is 1. A change that only rewords or escapes a refusal keeps every verdict; this is how it is seen.

Each changed verdict prints as `id  guard  old -> new  allowed|NOT ALLOWED  reason`, then the new binary's verdict
counts and `guarddiff: <n> lines, <k> changed verdicts (<a> allowed, <u> not on the allow list)`. Exit 1 when a
changed verdict is not on the allow list, 2 when the run cannot be made, 0 otherwise.

- **Calls.** Per line, each binary gets one `jhon hook pre-tool --agent '*'` call naming every guard whose
  matcher (`jhon hook pre-tool --matchers`) takes the tool: safety, vcs, framework, secrets, scope and
  route-guard, with the arguments the Claude Code render gives them. When it does not allow, each guard is
  called alone, route-guard through `jhon hook route-guard`. A verdict is `allow`, `ask`, `refuse` (exit 2 or a
  deny) or `error`. `sandbox.mode` is off for both, but in the sandbox places: the sandbox is no guard. A Monitor
  row goes to the guards that take Bash in a binary whose matchers do not name Monitor yet (T293 U8), as
  pre-tool judges a Monitor's command as the same Bash line.
- **Fixtures.** Built under `/var/tmp/jhon-guarddiff` (`--scratch`; the user cache directory where there is
  no `/var/tmp`) and removed after the run, a folder with no hidden part outside `/tmp`, as the sandbox's
  fence (T273b) closes a folder with a hidden part and the user cache is one: per place a
  project (`proj`), a repository beside it (`<OTHER>`), a TMPDIR (`<TMP>`) and a HOME holding the framework's
  install (`<HOME>`, `<FW>`), from `test/guards/corpus/trees.txt`. Places: `repo` (a git repository with an
  uncommitted behaviour change), `ldd` (the same with LDD and the change's record), `folder` (no repository),
  `corpus` (corpus_test.go's tree); `ldd` and `repo` take a mode (`ldd:yolo`, `repo:super-yolo`), which each
  binary sets itself with `jhon mode`. Named only explicitly: `ws` and `ws:super-yolo` (T281), and the
  sandbox places `sbx`, `sbx:yolo` and `sbx:super-yolo` (T273b, `sandbox.tsv`): `repo` with `sandbox.mode on`,
  the session pinned to the project (`JHON_SANDBOX_PROJECT`) and a media folder `<MEDIA>` in the home, outside
  every writable area, where a write the owner's mode covers opens its folder for the line; and `sbxnone`, the
  `folder` place with `sandbox.mode on` and no project pinned (a pi session in no repository). Callers: `top-default`, `top-bypass`, `subagent` (a `worker`, jhon-builder's old name, which both binaries read, launched
  with the surfaces `src/a.ts`, `src/parse/`, `svc/src/**`, so scope-guard judges it), and `inspector`, named only
  explicitly (`*` is the other three): a Prism facet (`prism-safety`) whose call runs inspect-guard first, with the
  `inspect_allow` of each binary's own tree (prose/agents.yaml), then safety, framework, secrets and route-guard (T271).
- **The set** (`test/guards/corpus/*.tsv`): the corpus (8 columns, corpus_test.go; a safety-guard line runs at
  the top level, the others in the sub-agent), and 6-column lines `place, fixture, caller, tool, input, source`
  where a place or caller is a name, a comma list or `*` (every one) and the input is Go-quoted (a Bash command,
  else the tool input as JSON, with the placeholders above): `matrix.tsv` (the T59 matrix,
  TestGuarddiffMatrixRows), `rows.tsv` (route-guard and scope-guard), `inspect.tsv` (the inspector's lines, T271) and
  `fuzz.tsv` (generated, never edited).
  A line's id is `file:line`, with `@place/caller` for a 6-column one.
- **The allow list** (`allow.tsv`): `id, guard, old, new, why`, tab-separated; `*` matches any value.
- **The baseline** (`baseline.txt`): v0.3.7 against the head this tool landed on: no changed verdict.
