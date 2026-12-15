// T345 D2, D3: before `jhon sync` switches to the new release, the owner's
// recent calls are judged by the installed release's guards and the new
// one's, and every verdict that changed is listed: a notice, never a gate
// (S13). The releases here are fakes (a shell script per release that
// passes the renderer's steps and answers fixed verdicts), so each sync
// builds nothing; the jhon that syncs is this tree's.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	guardCompareTop = `#!/bin/sh
case "$1" in
render-engine) echo "preflight passed"; exit 0 ;;
hook) ;;
*) exit 0 ;;
esac
`
	guardCompareGuards = `if [ "$3" = --matchers ]; then printf 'safety-guard\tBash|Monitor\nsecrets-guard\tRead|Edit|Write\n'; exit 0; fi
p=$(cat)
`
	guardCompareTighten = `*tighten*) echo "safety-guard: refused: tighten; fix: run it in your own terminal" >&2; exit 2 ;;`
	guardCompareAskme   = `*askme*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"push: git push","jhonAskScope":{"class":"push","timedRoot":"%s"}}}\n' "$PWD"; exit 0 ;;`
	guardCompareLoosen  = `*loosen*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"deploy: docker"}}\n'; exit 0 ;;`
	guardCompareSubOnly = `*'"agent_id"'*subonly*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"scope: outside the surfaces"}}\n'; exit 0 ;;`
	guardCompareOld     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	guardCompareNotice  = "the install goes on: a changed verdict is a notice, not a gate"
)

// guardCompareM is a machine with a source checkout (one fixed commit, so twins
// share it), the new release of that commit already placed, and, when
// installed, an older release at current; a project, a mode in the state,
// and a scratch TMPDIR.
type guardCompareM struct {
	base, home, src, proj, state, tmp, head string
	env                                     []string
}

func guardCompareMachine(t *testing.T, installed bool, oldCases, newCases []string) guardCompareM {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake releases are shell scripts")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	m := guardCompareM{base: base, home: filepath.Join(base, "home"), state: filepath.Join(base, "state"), tmp: filepath.Join(base, "tmp")}
	m.src, m.proj = filepath.Join(m.home, "dev", "jhon"), filepath.Join(m.home, "work", "app")
	for _, d := range []string{m.proj, filepath.Join(m.state, "jhon", "modes"), m.tmp, filepath.Join(base, "config"), filepath.Join(base, "cache")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	support.Write(t, m.home, map[string]string{".gitconfig": "[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"})
	support.Write(t, m.proj, map[string]string{"a.txt": "x\n"})
	support.Write(t, m.state, map[string]string{"jhon/modes/x.json": `{"mode":"yolo"}`})
	support.Write(t, m.src, map[string]string{"engine/cmd/jhon/main.go": "package main\n"})
	git := func(args ...string) string {
		r := support.Run(t, support.Cmd{Args: append([]string{"git", "-c", "user.name=t345", "-c", "user.email=t345@example.invalid", "-c", "commit.gpgsign=false",
			"-c", "init.defaultBranch=main"}, args...), Dir: m.src, Env: append(support.Env(), "GIT_AUTHOR_DATE=2026-12-01T10:00:00Z", "GIT_COMMITTER_DATE=2026-12-01T10:00:00Z", "HOME="+m.home)})
		if r.Code != 0 {
			t.Fatalf("git %v: %s", args, r.Stderr)
		}
		return strings.TrimSpace(r.Stdout)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "the source")
	m.head = git("rev-parse", "HEAD")
	share := filepath.Join(m.home, ".local", "share", "jhon")
	guardCompareFake(t, filepath.Join(share, "releases", m.head), newCases)
	if installed {
		guardCompareFake(t, filepath.Join(share, "releases", guardCompareOld), oldCases)
		must(t, os.Symlink(filepath.Join(share, "releases", guardCompareOld), filepath.Join(share, "current")))
	}
	for _, kv := range support.Env() {
		if k, _, _ := strings.Cut(kv, "="); !strings.HasPrefix(k, "JHON_") && !strings.HasPrefix(k, "XDG_") && k != "HOME" && k != "TMPDIR" {
			m.env = append(m.env, kv)
		}
	}
	m.env = append(m.env, "HOME="+m.home, "XDG_STATE_HOME="+m.state, "XDG_CONFIG_HOME="+filepath.Join(base, "config"), "XDG_CACHE_HOME="+filepath.Join(base, "cache"),
		"TMPDIR="+m.tmp, "JHON_TELEMETRY=off", "JHON_ROOT="+m.src, "JHON_SYNC_GO_TEST=0", "JHON_ENGRAM="+support.NoEngram)
	return m
}

// guardCompareFake writes a release whose binary is a script: cases answer the
// guards' hook; one snippet that is no case runs first, for every hook call.
func guardCompareFake(t *testing.T, release string, cases []string) {
	t.Helper()
	body := guardCompareTop + guardCompareGuards + "case \"$p\" in\n" + strings.Join(cases, "\n") + "\nesac\nexit 0\n"
	if len(cases) == 1 && !strings.Contains(cases[0], ")") {
		body = guardCompareTop + cases[0] + "\n" + guardCompareGuards + "exit 0\n"
	}
	support.Write(t, release, map[string]string{"build/jhon": body})
	must(t, os.Chmod(filepath.Join(release, "build", "jhon"), 0o755))
}

// piSession writes a pi session of the project: the main thread's Bash
// calls and, with sub, a sub-agent (worker) that made sub's.
func (m guardCompareM) piSession(t *testing.T, commands []string, sub ...string) {
	t.Helper()
	n, at := 0, time.Now().Add(-time.Hour)
	line := func(typ string, kv map[string]any) string {
		n++
		kv["type"], kv["timestamp"] = typ, at.Add(time.Duration(n)*time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
		if kv["id"] == nil {
			kv["id"] = fmt.Sprintf("%08x", n)
		}
		b, err := json.Marshal(kv)
		must(t, err)
		return string(b)
	}
	call := func(id, name string, args map[string]any) []string {
		return []string{line("message", map[string]any{"message": map[string]any{"role": "assistant", "api": "claude-bridge", "stopReason": "toolUse",
			"content": []any{map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}}}}),
			line("message", map[string]any{"message": map[string]any{"role": "toolResult", "toolCallId": id, "toolName": name,
				"content": []any{map[string]any{"type": "text", "text": "ok"}}, "isError": false, "durationMs": 5}})}
	}
	session := func(id string, commands []string, task, child string) string {
		lines := []string{line("session", map[string]any{"id": id, "version": 3, "cwd": m.proj})}
		if task != "" {
			lines = append(lines, line("message", map[string]any{"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": task}}}}))
		}
		for i, c := range commands {
			lines = append(lines, call(fmt.Sprintf("call-%d", i), "bash", map[string]any{"command": c})...)
		}
		if child != "" {
			lines = append(lines, call(child, "subagent", map[string]any{"agent": "worker", "task": "Apply task 1."})...)
		}
		return strings.Join(lines, "\n") + "\n"
	}
	id, child := "01a17000-0000-7000-8000-000000000001", ""
	dir := filepath.Join(m.home, ".pi", "jhon", "sessions", "--work-app--")
	base := "2026-12-01T10-00-00-000Z_" + id
	if len(sub) > 0 {
		child = "toolu_child"
		meta, _ := json.Marshal(map[string]any{"agentType": "worker", "toolUseId": child, "parentSession": id})
		support.Write(t, filepath.Join(dir, base, "subagents"), map[string]string{
			"2026-12-01T10-00-01-000Z_" + child + ".jsonl": session(child, sub, "Apply task 1.", ""), child + ".meta.json": string(meta)})
	}
	support.Write(t, dir, map[string]string{base + ".jsonl": session(id, commands, "", child)})
}

// claudeSession writes a Claude Code session of the project whose sub-agent
// (worker) ran command.
func (m guardCompareM) claudeSession(t *testing.T, command string) {
	t.Helper()
	id := "c1a17000-0000-7000-8000-000000000001"
	dir := filepath.Join(m.home, ".claude", "projects", "-work-app")
	common := func(kv map[string]any) string {
		kv["cwd"], kv["sessionId"], kv["version"], kv["userType"], kv["timestamp"] = m.proj, id, "2.1.280", "external", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		b, _ := json.Marshal(kv)
		return string(b) + "\n"
	}
	main := common(map[string]any{"type": "user", "uuid": "m1", "parentUuid": nil, "isSidechain": false, "message": map[string]any{"role": "user", "content": "go"}}) +
		common(map[string]any{"type": "assistant", "uuid": "m2", "parentUuid": "m1", "isSidechain": false, "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "id": "toolu_a1", "name": "Agent", "input": map[string]any{"description": "Task", "subagent_type": "worker", "prompt": "Apply task 1."}}}}}) +
		common(map[string]any{"type": "user", "uuid": "m3", "parentUuid": "m2", "isSidechain": false, "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_a1", "content": "done"}}}})
	sub := common(map[string]any{"type": "user", "uuid": "s1", "parentUuid": nil, "isSidechain": true, "agentId": "a1", "message": map[string]any{"role": "user", "content": "Apply task 1."}}) +
		common(map[string]any{"type": "assistant", "uuid": "s2", "parentUuid": "s1", "isSidechain": true, "agentId": "a1", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "id": "toolu_s1", "name": "Bash", "input": map[string]any{"command": command}}}}}) +
		common(map[string]any{"type": "user", "uuid": "s3", "parentUuid": "s2", "isSidechain": true, "agentId": "a1", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_s1", "content": "ok"}}}})
	support.Write(t, dir, map[string]string{id + ".jsonl": main,
		id + "/subagents/agent-a1.jsonl":     sub,
		id + "/subagents/agent-a1.meta.json": `{"agentType":"worker","description":"Task","toolUseId":"toolu_a1"}`})
}

// sync runs `jhon sync` with args: its exit code, stdout with the machine's
// folder written <BASE>, and stderr.
func (m guardCompareM) sync(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	r := support.Jhon(t, m.home, m.env, append([]string{"sync"}, args...)...)
	return r.Code, strings.ReplaceAll(r.Stdout, m.base, "<BASE>"), strings.ReplaceAll(r.Stderr, m.base, "<BASE>")
}

func TestSyncLowersOnlyItsGoSuitePriority(t *testing.T) {
	m := guardCompareMachine(t, false, nil, nil)
	bin := filepath.Join(m.base, "bin")
	out := filepath.Join(m.base, "observed")
	support.Write(t, bin, map[string]string{"go": `#!/bin/sh
printf '%s\n' "$*" > "$PROBE_OUT"
printf '%d:%s\n' "$(ps -o ni= -p $$)" "$PYTEST_XDIST_AUTO_NUM_WORKERS" >> "$PROBE_OUT"
exit 3
`})
	must(t, os.Chmod(filepath.Join(bin, "go"), 0755))
	m.env = append(m.env, "JHON_SYNC_GO_TEST=1", "PATH="+bin+":"+os.Getenv("PATH"), "PROBE_OUT="+out, "PYTEST_XDIST_AUTO_NUM_WORKERS=1")
	parent, err := exec.Command("ps", "-o", "ni=", "-p", strconv.Itoa(os.Getpid())).Output()
	must(t, err)
	ni, err := strconv.Atoi(strings.TrimSpace(string(parent)))
	must(t, err)
	code, _, stderr := m.sync(t)
	if code != 1 {
		t.Fatalf("failed preflight: exit %d; want 1", code)
	}
	b, err := os.ReadFile(out)
	must(t, err)
	want := fmt.Sprintf("test -trimpath -short -timeout 300s ./engine/...\n%d:1\n", min(19, ni+10))
	if string(b) != want || strings.Count("\n"+stderr, "\nsuite priority lowered; xdist auto <= 1\n") != 1 {
		t.Fatalf("probe %q; want %q; stderr %q", b, want, stderr)
	}
	if _, err := os.Lstat(filepath.Join(m.home, ".local", "share", "jhon", "current")); !os.IsNotExist(err) {
		t.Fatalf("current after failure: %v", err)
	}
}

func TestSyncWithoutGoTestOmitsSuitePriorityNotice(t *testing.T) {
	m := guardCompareMachine(t, false, nil, nil) // fixture sets JHON_SYNC_GO_TEST=0
	code, _, stderr := m.sync(t)
	if code != 0 || strings.Contains(stderr, "suite priority lowered;") {
		t.Fatalf("skipped preflight: exit %d, stderr %q", code, stderr)
	}
}

func TestReleasePackGoTestKeepsCallerPriorityAndUnsetXdist(t *testing.T) {
	m := guardCompareMachine(t, false, nil, nil)
	// Pack refuses a commit with no shell/ folder before it builds (T233 S17).
	support.Write(t, m.src, map[string]string{"shell/package.json": "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.0.0-dev\"\n}\n"})
	support.Git(t, m.src, "add", "-A")
	support.Git(t, m.src, "commit", "-q", "--no-verify", "-m", "a shell")
	bin := filepath.Join(m.base, "bin")
	probe := filepath.Join(m.base, "pack-test")
	support.Write(t, bin, map[string]string{"go": `#!/bin/sh
case "$1" in
env) echo amd64 ;;
build) while [ "$#" -gt 1 ]; do
  if [ "$1" = -o ]; then mkdir -p "$(dirname "$2")" && printf '#!/bin/sh\nexit 0\n' > "$2" && chmod +x "$2"; exit $?; fi
  shift
done; exit 2 ;;
test) printf '%d:%s\n' "$(ps -o ni= -p $$)" "${PYTEST_XDIST_AUTO_NUM_WORKERS+set}" > "$PROBE_OUT"; exit 3 ;;
*) exit 2 ;;
esac
`})
	must(t, os.Chmod(filepath.Join(bin, "go"), 0755))
	m.env = slices.DeleteFunc(m.env, func(v string) bool { return strings.HasPrefix(v, "PYTEST_XDIST_AUTO_NUM_WORKERS=") })
	m.env = append(m.env, "JHON_SYNC_GO_TEST=1", "PATH="+bin+":"+os.Getenv("PATH"), "PROBE_OUT="+probe)
	parent, err := exec.Command("ps", "-o", "ni=", "-p", strconv.Itoa(os.Getpid())).Output()
	must(t, err)
	r := support.Jhon(t, m.home, m.env, "release", "pack", "--out", filepath.Join(m.base, "out"))
	b, err := os.ReadFile(probe)
	if err != nil {
		t.Fatalf("pack did not reach Go tests: %v; %s", err, r.Out())
	}
	want := strings.TrimSpace(string(parent)) + ":\n"
	if r.Code != 1 || string(b) != want || strings.Contains(r.Stderr, "suite priority lowered;") {
		t.Fatalf("pack test: observed %q, want %q; exit %d: %s", b, want, r.Code, r.Out())
	}
	t.Logf("pack go test: nice %s, xdist unset", strings.TrimSpace(string(parent)))
}

// snap is every file under the project and the state's mode, grants and
// always folders, with its content and time.
func (m guardCompareM) snap(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, d := range []string{m.proj, filepath.Join(m.state, "jhon", "modes"), filepath.Join(m.state, "jhon", "grants"), filepath.Join(m.state, "jhon", "always")} {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err == nil {
				info, _ := e.Info()
				b, _ := os.ReadFile(p)
				out[p] = fmt.Sprintf("%v %d %q", info.Mode(), info.ModTime().UnixNano(), b)
			}
			return nil
		})
	}
	return out
}

// untouched fails unless the project and the owner's state are as before
// and the comparison's scratch folder is gone.
func (m guardCompareM) untouched(t *testing.T, before map[string]string) {
	t.Helper()
	guardCompareEqual(t, m.snap(t), before, "the project and the state")
	left, _ := filepath.Glob(filepath.Join(m.tmp, "jhon-guard-compare-*"))
	guardCompareEqual(t, len(left), 0, "the comparison's scratch folder")
}

// current is the release current points at.
func (m guardCompareM) current(t *testing.T) string {
	t.Helper()
	target, _ := os.Readlink(filepath.Join(m.home, ".local", "share", "jhon", "current"))
	return filepath.Base(target)
}

// withNotice is the stdout of a sync with no notice with lines inserted
// after the preflight's line, before the switch.
func withNotice(t *testing.T, plain string, lines ...string) string {
	t.Helper()
	const at = "  preflight passed\n"
	if !strings.Contains(plain, at) {
		t.Fatalf("no preflight line in:\n%s", plain)
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	return strings.Replace(plain, at, at+b.String(), 1)
}

// twin is the stdout of the same sync on an identical machine with the
// comparison turned off.
func twin(t *testing.T, installed bool, oldCases, newCases []string, sessions func(guardCompareM)) string {
	t.Helper()
	m := guardCompareMachine(t, installed, oldCases, newCases)
	sessions(m)
	code, stdout, _ := m.sync(t, "--no-guard-compare")
	guardCompareEqual(t, code, 0, stdout)
	return stdout
}

func guardCompareHeader(count, result string) string {
	return "guards: " + count + " of your calls of the last 7 days, judged by the installed Jhon (aaaaaaa) and this one (%s): " + result
}

func TestSyncSaysNoVerdictChangedBeforeTheSwitch(t *testing.T) {
	t.Parallel()
	cases := []string{guardCompareAskme}
	sessions := func(m guardCompareM) { m.piSession(t, []string{"git status", "askme now"}) }
	m := guardCompareMachine(t, true, cases, cases)
	sessions(m)
	before := m.snap(t)
	code, stdout, _ := m.sync(t)
	guardCompareEqual(t, code, 0, stdout)
	guardCompareEqual(t, stdout, withNotice(t, twin(t, true, cases, cases, sessions), fmt.Sprintf(guardCompareHeader("2", "no verdict changed"), m.head[:7])))
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
}

// The owner's case: calls that worked and would stop working are listed
// before the switch, each with what allows it; a sub-agent's call is
// judged as that sub-agent's, in pi and in Claude Code; the install goes on.
func TestSyncListsTheStricterAndLooserVerdictsBeforeTheSwitch(t *testing.T) {
	t.Parallel()
	old, new := []string{guardCompareLoosen}, []string{guardCompareTighten, guardCompareAskme, guardCompareSubOnly}
	sessions := func(m guardCompareM) {
		m.piSession(t, []string{"tighten-it", "askme now", "loosen up"}, "subonly pi")
		m.claudeSession(t, "subonly claude")
	}
	m := guardCompareMachine(t, true, old, new)
	sessions(m)
	// The Claude Code session is the older one.
	ago := time.Now().Add(-2 * time.Hour)
	must(t, os.Chtimes(filepath.Join(m.home, ".claude", "projects", "-work-app", "c1a17000-0000-7000-8000-000000000001.jsonl"), ago, ago))
	before := m.snap(t)
	code, stdout, _ := m.sync(t)
	guardCompareEqual(t, code, 0, stdout)
	guardCompareEqual(t, stdout, withNotice(t, twin(t, true, old, new, sessions),
		fmt.Sprintf(guardCompareHeader("7", "4 stricter, 1 looser"), m.head[:7]),
		"  ask, was allow: subonly pi (~/work/app, sub-agent jhon-builder): report it",
		"  ask, was allow: askme now (~/work/app): allowed by `jhon grant push --root ~/work/app`",
		"  refuse, was allow: tighten-it (~/work/app): fix: run it in your own terminal",
		"  ask, was allow: subonly claude (~/work/app, sub-agent jhon-builder): report it",
		"  allow, was ask: loosen up (~/work/app)",
		guardCompareNotice))
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
}

// Nothing to compare is silence: a first install, or no session at all.
// With no session, sync prints and exits as with the comparison off.
func TestSyncIsSilentWithNothingToCompare(t *testing.T) {
	t.Parallel()
	tight := []string{guardCompareTighten}
	for _, installed := range []bool{false, true} {
		m := guardCompareMachine(t, installed, nil, tight)
		if !installed {
			m.piSession(t, []string{"tighten-it"})
		}
		before := m.snap(t)
		code, stdout, stderr := m.sync(t)
		guardCompareEqual(t, code, 0, stdout)
		guardCompareEqual(t, stdout, twin(t, installed, nil, tight, func(m guardCompareM) {
			if !installed {
				m.piSession(t, []string{"tighten-it"})
			}
		}), fmt.Sprint("installed ", installed))
		guardCompareNoMatch(t, stdout+stderr, "guards:")
		guardCompareEqual(t, m.current(t), m.head)
		m.untouched(t, before)
	}
}

func TestSyncSaysNotComparedWhenTheInstalledBinaryIsMissing(t *testing.T) {
	t.Parallel()
	sessions := func(m guardCompareM) { m.piSession(t, []string{"tighten-it"}) }
	m := guardCompareMachine(t, true, nil, []string{guardCompareTighten})
	sessions(m)
	must(t, os.Remove(filepath.Join(m.home, ".local", "share", "jhon", "releases", guardCompareOld, "build", "jhon")))
	before := m.snap(t)
	code, stdout, _ := m.sync(t)
	guardCompareEqual(t, code, 0, stdout)
	plain := twin(t, true, nil, []string{guardCompareTighten}, func(m guardCompareM) {
		sessions(m)
		must(t, os.Remove(filepath.Join(m.home, ".local", "share", "jhon", "releases", guardCompareOld, "build", "jhon")))
	})
	guardCompareEqual(t, stdout, withNotice(t, plain, "guards: not compared (the installed Jhon at ~/.local/share/jhon/releases/"+guardCompareOld+" has no binary); the install goes on"))
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
}

// An installed release whose guards hang is ended at the budget, with its
// process group, and the install goes on.
func TestSyncSaysNotComparedWhenTheInstalledGuardsHang(t *testing.T) {
	t.Parallel()
	pids := filepath.Join(t.TempDir(), "pids")
	hang := []string{`sleep 60 & echo $! >> "` + pids + `"; wait`}
	sessions := func(m guardCompareM) { m.piSession(t, []string{"tighten-it"}) }
	m := guardCompareMachine(t, true, hang, []string{guardCompareTighten})
	sessions(m)
	before := m.snap(t)
	start := time.Now()
	code, stdout, _ := m.sync(t)
	took := time.Since(start)
	guardCompareEqual(t, code, 0, stdout)
	guardCompareEqual(t, stdout, withNotice(t, twin(t, true, []string{"true"}, []string{guardCompareTighten}, sessions),
		"guards: not compared (the installed Jhon's guards did not answer within 20s); the install goes on"))
	if took < 20*time.Second || took > 45*time.Second {
		t.Errorf("the sync took %v; the budget is 20 s", took)
	}
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
	b, _ := os.ReadFile(pids)
	for _, pid := range strings.Fields(string(b)) {
		if st, err := os.ReadFile("/proc/" + pid + "/stat"); err == nil && !strings.Contains(string(st), ") Z ") {
			t.Errorf("the hook's child %s outlived the budget", pid)
		}
	}
}

func TestSyncSaysHowManyItComparedWhenTheBudgetEnds(t *testing.T) {
	t.Parallel()
	var commands []string
	for i := range 320 {
		commands = append(commands, fmt.Sprintf("slow %d", i))
	}
	slow := []string{`*slow*) sleep 0.3 ;;`}
	m := guardCompareMachine(t, true, slow, slow)
	m.piSession(t, commands)
	before := m.snap(t)
	code, stdout, _ := m.sync(t)
	guardCompareEqual(t, code, 0, stdout)
	re := regexp.MustCompile(`\n  preflight passed\n  guards: compared (\d+) of 300 of your calls of the last 7 days before its 20s ran out, judged by the installed Jhon \(aaaaaaa\) and this one \(` + m.head[:7] + `\): no verdict changed\n  ok    current -> `)
	if g := re.FindStringSubmatch(stdout); g == nil || g[1] == "0" || g[1] == "300" {
		t.Errorf("stdout:\n%s", stdout)
	}
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
}

// `--no-guard-compare` turns it off; any other argument is still a usage
// error, and the help names the option.
func TestSyncNoGuardCompare(t *testing.T) {
	t.Parallel()
	m := guardCompareMachine(t, true, nil, []string{guardCompareTighten})
	m.piSession(t, []string{"tighten-it"})
	before := m.snap(t)
	code, stdout, stderr := m.sync(t, "--no-guard-compare")
	guardCompareEqual(t, code, 0, stdout)
	guardCompareNoMatch(t, stdout+stderr, "guards:")
	guardCompareEqual(t, m.current(t), m.head)
	m.untouched(t, before)
	for _, args := range [][]string{{"--dry-run"}, {"--no-guard-compare", "--no-guard-compare"}, {"--no-guard-compare", "x"}} {
		code, stdout, stderr = m.sync(t, args...)
		guardCompareEqual(t, code, 2, stdout)
		guardCompareMatch(t, stderr, regexp.QuoteMeta("sync takes no argument but --no-guard-compare: "+strings.Join(args, " ")))
	}
	r := support.Jhon(t, m.home, m.env, "sync", "--help")
	guardCompareEqual(t, r.Code, 0)
	guardCompareMatch(t, r.Stdout, `jhon sync \[--no-guard-compare\]`)
	guardCompareMatch(t, r.Stdout, `--no-guard-compare skips`)
}

// A signal during the comparison removes its folder, ends its processes
// and ends the sync as the signal would, before the switch.
func TestSyncInterruptedDuringTheComparison(t *testing.T) {
	t.Parallel()
	pids := filepath.Join(t.TempDir(), "pids")
	m := guardCompareMachine(t, true, []string{`sleep 60 & echo $! >> "` + pids + `"; wait`}, []string{guardCompareTighten})
	m.piSession(t, []string{"tighten-it"})
	before := m.snap(t)
	cmd := exec.Command(support.Bin(t), "sync")
	cmd.Dir, cmd.Env = m.home, m.env
	must(t, cmd.Start())
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, _ := os.ReadFile(pids); len(b) > 0 {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the comparison never started")
		}
	}
	must(t, cmd.Process.Signal(syscall.SIGINT))
	err := cmd.Wait()
	ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if err == nil || !ws.Signaled() || ws.Signal() != syscall.SIGINT {
		t.Errorf("sync after SIGINT: %v", err)
	}
	guardCompareEqual(t, m.current(t), guardCompareOld)
	m.untouched(t, before)
	time.Sleep(200 * time.Millisecond)
	b, _ := os.ReadFile(pids)
	for _, pid := range strings.Fields(string(b)) {
		if st, err := os.ReadFile("/proc/" + pid + "/stat"); err == nil && !strings.Contains(string(st), ") Z ") {
			t.Errorf("the hook's child %s outlived the signal", pid)
		}
	}
}

func guardCompareEqual(t *testing.T, got, want any, what ...any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v:\ngot:\n%v\nwant:\n%v", what, got, want)
	}
}

func guardCompareMatch(t *testing.T, s, re string) {
	t.Helper()
	if !regexp.MustCompile(re).MatchString(s) {
		t.Errorf("%q does not match %q", s, re)
	}
}

func guardCompareNoMatch(t *testing.T, s, re string) {
	t.Helper()
	if regexp.MustCompile(re).MatchString(s) {
		t.Errorf("%q matches %q", s, re)
	}
}

// F1 (L429): a sub-agent transcript that is a FIFO or a link to an endless
// device, or a FIFO meta file, never holds `jhon sync`: the session is
// skipped and the install goes on.
func TestSyncIsNotHeldByASubAgentFIFO(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, subs string){
		"a FIFO transcript": func(t *testing.T, subs string) {
			p := filepath.Join(subs, "2026-12-01T10-00-01-000Z_toolu_child.jsonl")
			must(t, os.Remove(p))
			must(t, syscall.Mkfifo(p, 0o644))
		},
		"a transcript linked to /dev/zero": func(t *testing.T, subs string) {
			p := filepath.Join(subs, "2026-12-01T10-00-01-000Z_toolu_child.jsonl")
			must(t, os.Remove(p))
			must(t, os.Symlink("/dev/zero", p))
		},
		"a FIFO meta": func(t *testing.T, subs string) {
			p := filepath.Join(subs, "toolu_child.meta.json")
			must(t, os.Remove(p))
			must(t, syscall.Mkfifo(p, 0o644))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := guardCompareMachine(t, true, nil, []string{guardCompareTighten})
			m.piSession(t, []string{"tighten-it"}, "subonly x")
			spoil(t, filepath.Join(m.home, ".pi", "jhon", "sessions", "--work-app--", "2026-12-01T10-00-00-000Z_01a17000-0000-7000-8000-000000000001", "subagents"))
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, support.Bin(t), "sync")
			cmd.Dir, cmd.Env = m.home, m.env
			start := time.Now()
			out, err := cmd.CombinedOutput()
			if took := time.Since(start); err != nil || took > 45*time.Second {
				t.Fatalf("sync: %v after %v\n%s", err, took, out)
			}
			guardCompareEqual(t, m.current(t), m.head)
		})
	}
}

// F2, F3 (L429): SIGINT, SIGTERM or SIGHUP during the comparison never
// half-switches the install: the sync dies by that signal before the
// switch, prints nothing after it, and leaves no scratch folder and no
// hook process. Ten times each: it is a race.
func TestASignalNeverHalfSwitches(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			for i := range 10 {
				pids := filepath.Join(t.TempDir(), "pids")
				m := guardCompareMachine(t, true, []string{`sleep 60 & echo $! >> "` + pids + `"; wait`}, []string{guardCompareTighten})
				m.piSession(t, []string{"tighten-it"})
				before := m.snap(t)
				cmd := exec.Command(support.Bin(t), "sync")
				cmd.Dir, cmd.Env = m.home, m.env
				var stdout strings.Builder
				cmd.Stdout = &stdout
				must(t, cmd.Start())
				for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					if b, _ := os.ReadFile(pids); len(b) > 0 {
						break
					}
					if time.Now().After(deadline) {
						_ = cmd.Process.Kill()
						t.Fatal("the comparison never started")
					}
				}
				time.Sleep(time.Duration(i*7) * time.Millisecond)
				must(t, cmd.Process.Signal(sig))
				_ = cmd.Wait()
				ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
				if !ws.Signaled() || ws.Signal() != sig {
					t.Errorf("run %d: sync ended %v, not by %v", i, cmd.ProcessState, sig)
				}
				guardCompareEqual(t, m.current(t), guardCompareOld, "run", i, "current")
				if !strings.HasSuffix(stdout.String(), "  preflight passed\n") {
					t.Errorf("run %d: printed after the signal:\n%s", i, stdout.String())
				}
				m.untouched(t, before)
				time.Sleep(100 * time.Millisecond)
				b, _ := os.ReadFile(pids)
				for _, pid := range strings.Fields(string(b)) {
					if st, err := os.ReadFile("/proc/" + pid + "/stat"); err == nil && !strings.Contains(string(st), ") Z ") {
						t.Errorf("run %d: the hook's child %s outlived the signal", i, pid)
						if n, err := strconv.Atoi(pid); err == nil {
							_ = syscall.Kill(n, syscall.SIGKILL)
						}
					}
				}
			}
		})
	}
}
