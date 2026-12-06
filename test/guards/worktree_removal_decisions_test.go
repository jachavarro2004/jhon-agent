//go:build unix

package guards

// T276: safety-guard lists the project's linked worktrees only when a
// judgement needs them (guard.Ctx.Worktrees). These tables hold that the
// verdicts on removals aimed at a linked worktree and its parts are MAIN's:
// the golden file testdata/worktree_removal_decisions.golden.gz was written by
// this test (JHON_T276_WRITE_GOLDEN=<file>) with the binary of main
// 918914a. The binary under test must give the same answer after the
// paths are named and the intentional T274c deny footer is applied to the
// expected text. Exit codes, stdout and the rest of stderr still match.
// The hooks only judge these payloads: no line is ever run.

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// wtKinds are where a linked worktree of the project lies: outside the
// project, inside it, under a scratch root ($TMPDIR), and under
// <project>-worktrees; each with the name git gives it under
// .git/worktrees and a symlink to it.
var wtKinds = []struct{ kind, dir, name, link string }{
	{"out", "<BASE>/elsewhere/feat-out", "feat-out", "<BASE>/link-out"},
	{"in", "<BASE>/repo/wt-in/feat-in", "feat-in", "<BASE>/link-in"},
	{"tmp", "<TMP>/wts/feat-tmp", "feat-tmp", "<BASE>/link-tmp"},
	{"sib", "<BASE>/repo-worktrees/feat-sib", "feat-sib", "<BASE>/link-sib"},
}

// wtRow is one call: the folder it is made in and its Bash line.
type wtRow struct{ cwd, line string }

// wtRows are the removals aimed at each worktree and its parts, from the
// project and from inside the worktree.
func wtRows() []wtRow {
	var rows []wtRow
	add := func(cwd, line string) { rows = append(rows, wtRow{cwd, line}) }
	removals := func(t string) []string {
		return []string{"rm -rf " + t, "rm -r " + t, "rm " + t, "find " + t + " -delete", "find " + t + " -exec rm -rf {} +", "unlink " + t, "mv " + t + " <BASE>/moved"}
	}
	for _, k := range wtKinds {
		targets := []string{k.dir, k.dir + "/src", k.dir + "/src/x.txt", k.dir + "/.git", "<BASE>/repo/.git/worktrees/" + k.name, k.link, k.dir + "/src/.."}
		for _, t := range targets {
			for _, l := range removals(t) {
				add("<BASE>/repo", l)
			}
		}
		for _, t := range []string{k.dir, k.dir + "/src", k.link, k.dir + "/src/.."} {
			add("<BASE>/repo", "cd "+t+" && git clean -fdx")
		}
		for _, t := range []string{k.dir, k.link, k.dir + "/src/.."} {
			add("<BASE>/repo", "git worktree remove "+t)
			add("<BASE>/repo", "git worktree remove --force "+t)
			add("<BASE>/repo", "git worktree move "+t+" <BASE>/moved")
		}
		// From inside the worktree.
		for _, l := range []string{"rm -rf .", "rm -rf src", "rm -r src", "rm src/x.txt", "rm .git", "unlink .git", "rm -rf ../" + k.name,
			"git clean -fdx", "find . -delete", "find src -exec rm -rf {} +", "git worktree remove .", "git worktree remove --force .",
			"git worktree move . <BASE>/moved", "git worktree prune", "mv src <BASE>/moved", "rm -rf <BASE>/repo/.git/worktrees/" + k.name} {
			add(k.dir, l)
		}
	}
	add("<BASE>/repo", "git worktree prune")
	return rows
}

// wtFixture is a project with a linked worktree of each kind, outside /tmp
// (a scratch root, where a removal needs no worktree).
type wtFixture struct {
	base, tmp, state, bin string
	env                   []string
}

func newWtFixture(t *testing.T) wtFixture {
	t.Helper()
	f := wtFixture{base: varTemp(t, "jhon-t276-wt-"), tmp: realTemp(t), bin: support.Bin(t)}
	repo := support.GitRepo(t, mkdir(t, filepath.Join(f.base, "repo")))
	support.Write(t, repo, map[string]string{"src/a.txt": "a\n"})
	support.Git(t, repo, "add", "-A")
	support.Git(t, repo, "commit", "-q", "-m", "a")
	for _, k := range wtKinds {
		dir := f.expand(k.dir)
		mkdir(t, filepath.Dir(dir))
		support.Git(t, repo, "worktree", "add", "-q", "-b", k.name, dir)
		support.Write(t, dir, map[string]string{"src/x.txt": "x\n"})
		symlink(t, dir, f.expand(k.link))
	}
	f.state = mkdir(t, filepath.Join(f.base, "state"))
	// The tree's own framework (JHON_ROOT), so a note naming its files reads alike for any binary.
	f.env = support.Env("HOME="+sgHome, "TMPDIR="+f.tmp, "JHON_ROOT="+support.Root())
	return f
}

func (f wtFixture) expand(s string) string {
	return strings.NewReplacer("<BASE>", f.base, "<TMP>", f.tmp).Replace(s)
}

// wtModes are the sandbox modes a row is judged in: off; on, the session
// pinned to the project; and on with the project in yolo.
var wtModes = []string{"off", "on", "yolo"}

// modeEnv is f's environment for mode, with a state folder of its own.
func (f wtFixture) modeEnv(t *testing.T, mode string) []string {
	t.Helper()
	sandbox := "off"
	if mode != "off" {
		sandbox = "on"
	}
	settings := filepath.Join(f.base, "settings-"+mode+".toml")
	if err := os.WriteFile(settings, []byte("schema = 1\n\n[sandbox]\nmode = \""+sandbox+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(slices.Clone(f.env), "JHON_SETTINGS="+settings, "XDG_STATE_HOME="+mkdir(t, filepath.Join(f.state, mode)))
	if mode != "off" {
		env = append(env, "JHON_SANDBOX_PROJECT="+filepath.Join(f.base, "repo"))
	}
	if mode == "yolo" {
		code(t, support.Jhon(t, filepath.Join(f.base, "repo"), env, "mode", "yolo"), 0, "jhon mode yolo")
	}
	return env
}

// sandboxRuns is whether `jhon sandbox status --json` says the sandbox can
// run here with env.
func (f wtFixture) sandboxRuns(t *testing.T, env []string) (bool, string) {
	t.Helper()
	r := support.Jhon(t, filepath.Join(f.base, "repo"), env, "sandbox", "status", "--json")
	var s struct {
		CanRun bool   `json:"can_run"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(r.Stdout), &s) != nil {
		return false, "no status: " + r.Stderr
	}
	return s.CanRun, s.Reason
}

// wtHooks are the hooks a row is judged by: safety-guard alone for a
// sub-agent, and pre-tool for Claude Code's orchestrator and for pi's main
// session.
var wtHooks = []string{"safety-guard", "pre-tool:claude", "pre-tool:pi"}

var wtGuards = []string{"safety-guard", "vcs-guard", ".git", "framework-guard", "/opt/jhon-framework-under-test", "secrets-guard", "route-guard"}

// judge is hook's answer on row in env.
func (f wtFixture) judge(t *testing.T, env []string, hookName string, row wtRow) support.Result {
	t.Helper()
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(f.expand(row.line)), "cwd": f.expand(row.cwd), "session_id": "s"}
	switch hookName {
	case "safety-guard":
		payload["agent_type"], payload["agent_id"], payload["permission_mode"] = "worker", "a1", "bypassPermissions"
		return hook(t, env, "safety-guard", []string{"--agent", "worker"}, payload)
	case "pre-tool:claude":
		payload["agent_type"], payload["permission_mode"] = "jhon-orchestrator", "default"
		return hook(t, env, "pre-tool", append([]string{"--agent", "jhon-orchestrator"}, wtGuards...), payload)
	default:
		payload["permission_mode"] = "default"
		return hook(t, env, "pre-tool", append([]string{"--agent", "*"}, wtGuards...), payload)
	}
}

var wrapNonce = regexp.MustCompile(`/tmp/jhon-cwd-[0-9a-f]{32}`)

// verdict is r as the golden file holds it: the exit code, stdout, and
// stderr's first line, with the fixture's folders and the binary named.
func (f wtFixture) verdict(r support.Result) string {
	norm := func(s string) string {
		s = strings.NewReplacer(f.base, "<BASE>", f.tmp, "<TMP>", f.bin, "<JHON>", support.Root(), "<ROOT>").Replace(s)
		return wrapNonce.ReplaceAllString(s, "/tmp/jhon-cwd-<NONCE>")
	}
	errLine, _, _ := strings.Cut(strings.TrimSpace(r.Stderr), "\n")
	return fmt.Sprintf("%d\t%s\t%s", r.Code, norm(strings.TrimSpace(r.Stdout)), norm(errLine))
}

// The golden is kept gzipped: its 2,817 answers repeat each other (969 KB
// plain, 28 KB packed). `zcat` shows it.
const wtGolden = "testdata/worktree_removal_decisions.golden.gz"

func wtKey(mode, hookName string, row wtRow) string {
	return mode + "\t" + hookName + "\t" + row.cwd + "\t" + row.line
}

func TestWorktreeRemovalsAreJudgedAsOnMain(t *testing.T) {
	out := os.Getenv("JHON_T276_WRITE_GOLDEN")
	if out == "" {
		t.Parallel()
	}
	f := newWtFixture(t)
	rows := wtRows()
	want := map[string]string{}
	if out == "" {
		zf, err := os.Open(wtGolden)
		if err != nil {
			t.Fatal(err)
		}
		defer zf.Close()
		zr, err := gzip.NewReader(zf)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			parts := strings.SplitN(l, "\t", 5)
			if len(parts) != 5 {
				t.Fatalf("golden line %q", l)
			}
			// T274c changes only the owner handoff on these safety denials.
			// Adjust the exact old footer in the expectation, never the result.
			expected := parts[4]
			const oldFooter = "Stop and report this refusal verbatim; if it is intended, the owner runs it with `!` in Claude Code, or in their own terminal in pi."
			if reason, ok := strings.CutSuffix(expected, oldFooter); ok && strings.HasPrefix(reason, "2\t\tsafety-guard: refused: ") {
				expected = reason + "Stop. Describe the intended effect without copying the command or its arguments. If the effect is intended, the owner reviews and runs the operation in their own terminal."
			}
			want[strings.Join(parts[:4], "\t")] = expected
		}
	} else {
		t.Logf("writing %s with %s", out, support.Bin(t))
	}
	var mu sync.Mutex
	var got []string
	for _, mode := range wtModes {
		env := f.modeEnv(t, mode)
		if mode != "off" {
			if ok, why := f.sandboxRuns(t, env); !ok {
				if out != "" {
					t.Fatalf("the sandbox cannot run here (%s): the golden needs every mode", why)
				}
				t.Logf("mode %s skipped: the sandbox cannot run here (%s)", mode, why)
				continue
			}
		}
		for _, hookName := range wtHooks {
			t.Run(mode+"/"+hookName, func(t *testing.T) {
				if out == "" {
					t.Parallel()
				}
				for _, row := range rows {
					key, v := wtKey(mode, hookName, row), f.verdict(f.judge(t, env, hookName, row))
					if out != "" {
						mu.Lock()
						got = append(got, key+"\t"+v)
						mu.Unlock()
						continue
					}
					w, ok := want[key]
					if !ok {
						t.Errorf("%s: not in %s", key, wtGolden)
					} else if v != w {
						t.Errorf("%s:\n got  %s\n main %s", key, v, w)
					}
				}
			})
		}
	}
	if out != "" {
		sort.Strings(got)
		var packed bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
		if _, err := zw.Write([]byte(strings.Join(got, "\n") + "\n")); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, packed.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The one intended difference from main. A FIFO at a worktree's `locked`
// file stalls `git worktree list`. On main every Bash line listed the
// worktrees, so every line was refused as one whose repository could not be
// read. Now a line whose verdict needs the list is refused the same way, and
// a line that never needed it gets exactly its verdict without the stall.
func TestAStalledWorktreeListRefusesOnlyTheLinesThatNeedIt(t *testing.T) {
	t.Parallel()
	f := newWtFixture(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	bin := mkdir(t, filepath.Join(f.base, "bin"))
	support.Write(t, bin, map[string]string{"git": "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$T276_GITLOG\"\nexec '" + real + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := f.modeEnv(t, "off")
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	for _, kv := range base {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	logs := mkdir(t, filepath.Join(f.base, "gitlogs"))
	rows := wtRows()
	type plain struct {
		verdict string
		lists   bool
	}
	without := map[string]plain{}
	n := 0
	for _, hookName := range wtHooks {
		for _, row := range rows {
			n++
			log := filepath.Join(logs, fmt.Sprint(n))
			v := f.verdict(f.judge(t, append(slices.Clone(env), "T276_GITLOG="+log), hookName, row))
			b, _ := os.ReadFile(log)
			without[wtKey("off", hookName, row)] = plain{v, strings.Contains(string(b), "worktree list")}
		}
	}
	// The stall: a FIFO no one writes, where git reads a worktree's lock reason.
	fifo := filepath.Join(f.base, "repo", ".git", "worktrees", "feat-out", "locked")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Unlink(fifo) })
	// The deadline is every git read's, not the stalled one's alone, so on a
	// loaded machine a short one also ends reads that would have answered
	// (T332: this test failed on CI and under load with "did not answer in
	// 250ms" on lines that never list the worktrees). A line that needs the
	// list waits the short deadline, and once more with a long one before
	// its refusal is judged; a line that never needs it gets the long one
	// from the start, which costs nothing unless it reads the list after all.
	stalledFor := func(ms string) []string {
		return append(slices.Clone(env), "JHON_GIT_READ_MS="+ms, "T276_GITLOG="+filepath.Join(logs, "stalled"))
	}
	short, long := stalledFor("250"), stalledFor("5000")
	listRefusal := func(r support.Result) bool {
		return r.Code == 2 && strings.Contains(r.Stderr, "could not read the repository") && strings.Contains(r.Stderr, "worktree list")
	}
	needing := 0
	for _, hookName := range wtHooks {
		for _, row := range rows {
			key := wtKey("off", hookName, row)
			p := without[key]
			if p.lists {
				needing++
				r := f.judge(t, short, hookName, row)
				if !listRefusal(r) {
					r = f.judge(t, long, hookName, row)
				}
				if !listRefusal(r) {
					t.Errorf("%s needs the worktree list: exit %d, stderr %q; want the stalled read's refusal", key, r.Code, r.Stderr)
				}
				continue
			}
			r := f.judge(t, long, hookName, row)
			if v := f.verdict(r); v != p.verdict {
				t.Errorf("%s never needed the list:\n stalled %s\n without %s", key, v, p.verdict)
			}
		}
	}
	if err := syscall.Unlink(fifo); err != nil {
		t.Fatal(err)
	}
	if needing == 0 || needing == len(without) {
		t.Errorf("%d of %d calls needed the worktree list; the table must hold lines of both kinds", needing, len(without))
	}
	t.Logf("%d of %d calls needed the worktree list", needing, len(without))
}
