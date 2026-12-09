package guardreplay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The fake releases answer the renderer's steps and the guards' hook as a
// script: its cases are a shell `case "$p" in … esac` over the payload $p;
// one snippet that is no case runs first, for every hook call.
const (
	fakeTop = `#!/bin/sh
case "$1" in
render-engine) echo "preflight passed"; exit 0 ;;
hook) ;;
*) exit 0 ;;
esac
`
	fakeGuards = `if [ "$3" = --matchers ]; then printf 'safety-guard\tBash|Monitor\nsecrets-guard\tRead|Edit|Write\n'; exit 0; fi
p=$(cat)
`
)

// Verdict snippets of a fake's case.
const (
	refuseTighten = `*tighten*) echo "safety-guard: refused: tighten; fix: run it in your own terminal" >&2; exit 2 ;;`
	askAskme      = `*askme*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"push: git push","jhonAskScope":{"class":"push","timedRoot":"%s"}}}\n' "$PWD"; exit 0 ;;`
	askLoosen     = `*loosen*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"deploy: docker"}}\n'; exit 0 ;;`
	askSubOnly    = `*'"agent_id"'*subonly*) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"scope: outside the surfaces"}}\n'; exit 0 ;;`
	refuseAll     = `*) echo "route-guard: refused: no change" >&2; exit 2 ;;`
)

func fake(t *testing.T, release string, cases ...string) string {
	t.Helper()
	body := fakeTop + fakeGuards + "case \"$p\" in\n" + strings.Join(cases, "\n") + "\nesac\nexit 0\n"
	if len(cases) == 1 && !strings.Contains(cases[0], ")") {
		body = fakeTop + cases[0] + "\n" + fakeGuards + "exit 0\n"
	}
	bin := filepath.Join(release, "build", "jhon")
	must(t, os.MkdirAll(filepath.Dir(bin), 0o755))
	must(t, os.WriteFile(bin, []byte(body), 0o755))
	return release
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// machine is an owner's home with a project, a state folder holding a
// mode, and a scratch TMPDIR the comparison makes its folder in.
type machine struct{ home, proj, state, tmp string }

func newMachine(t *testing.T) machine {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake releases are shell scripts")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	m := machine{home: filepath.Join(base, "home"), state: filepath.Join(base, "state"), tmp: filepath.Join(base, "tmp")}
	m.proj = filepath.Join(m.home, "work", "app")
	for _, d := range []string{m.proj, filepath.Join(m.state, "jhon", "modes"), m.tmp} {
		must(t, os.MkdirAll(d, 0o755))
	}
	must(t, os.WriteFile(filepath.Join(m.proj, "a.txt"), []byte("x\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(m.state, "jhon", "modes", "x.json"), []byte(`{"mode":"yolo"}`), 0o600))
	t.Setenv("TMPDIR", m.tmp)
	return m
}

// config is the comparison of old and new over m's sessions.
func (m machine) config(old, new string) Config {
	c := Defaults(m.home, m.state, []string{filepath.Join(m.state, "jhon", "modes")}, old, new)
	c.Budget = 10 * time.Second
	return c
}

// release is a release folder under m's share named by a commit.
func (m machine) release(commit string) string {
	return filepath.Join(m.home, ".local", "share", "jhon", "releases", commit)
}

// piSession writes a pi session in m's project whose main thread made the
// Bash calls commands and, when sub is set, whose sub-agent made sub.
func (m machine) piSession(t *testing.T, name string, commands []string, sub ...string) {
	t.Helper()
	dir := filepath.Join(m.home, ".pi", "jhon", "sessions", "--work-app--")
	n, at := 0, time.Now().Add(-time.Hour)
	line := func(typ string, kv map[string]any) string {
		n++
		kv["type"], kv["id"], kv["timestamp"] = typ, fmt.Sprintf("%08x", n), at.Add(time.Duration(n)*time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
		b, _ := json.Marshal(kv)
		return string(b)
	}
	call := func(cid, name string, args map[string]any) []string {
		return []string{line("message", map[string]any{"message": map[string]any{"role": "assistant", "api": "claude-bridge", "stopReason": "toolUse",
			"content": []any{map[string]any{"type": "toolCall", "id": cid, "name": name, "arguments": args}}}}),
			line("message", map[string]any{"message": map[string]any{"role": "toolResult", "toolCallId": cid, "toolName": name,
				"content": []any{map[string]any{"type": "text", "text": "ok"}}, "isError": false, "durationMs": 5}})}
	}
	// session is one session file; child names the sub-agent its main
	// thread launched last.
	session := func(id string, calls []string, task, child string) string {
		lines := []string{strings.Replace(line("session", map[string]any{"version": 3, "cwd": m.proj}), fmt.Sprintf(`"id":"%08x"`, n), `"id":"`+id+`"`, 1)}
		if task != "" {
			lines = append(lines, line("message", map[string]any{"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": task}}}}))
		}
		for i, c := range calls {
			lines = append(lines, call(fmt.Sprintf("call-%d", i), "bash", map[string]any{"command": c})...)
		}
		if child != "" {
			lines = append(lines, call(child, "subagent", map[string]any{"agent": "worker", "task": "Apply task 1."})...)
		}
		return strings.Join(lines, "\n") + "\n"
	}
	id := "01a17000-0000-7000-8000-00000000000" + name
	base := "2026-12-01T10-00-00-000Z_" + id
	must(t, os.MkdirAll(filepath.Join(dir, base, "subagents"), 0o755))
	if len(sub) > 0 {
		child := "toolu_child" + name
		must(t, os.WriteFile(filepath.Join(dir, base, "subagents", "2026-12-01T10-00-01-000Z_"+child+".jsonl"), []byte(session(child, sub, "Apply task 1.", "")), 0o644))
		meta, _ := json.Marshal(map[string]any{"agentType": "worker", "toolUseId": child, "parentSession": id})
		must(t, os.WriteFile(filepath.Join(dir, base, "subagents", child+".meta.json"), meta, 0o644))
	}
	child := ""
	if len(sub) > 0 {
		child = "toolu_child" + name
	}
	must(t, os.WriteFile(filepath.Join(dir, base+".jsonl"), []byte(session(id, commands, "", child)), 0o644))
}

// snapshot is every file under the folders with its content and time.
func snapshot(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, _ := e.Info()
			b, _ := os.ReadFile(p)
			out[p] = fmt.Sprintf("%v %v %q", info.Mode(), info.ModTime().UnixNano(), b)
			return nil
		})
	}
	return out
}

// untouched fails unless the project, the state and the scratch TMPDIR
// are as before (the TMPDIR empty).
func (m machine) untouched(t *testing.T, before map[string]string) {
	t.Helper()
	after := snapshot(t, m.proj, m.state)
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s changed: %s -> %s", p, v, after[p])
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s was written", p)
		}
	}
	if es, _ := os.ReadDir(m.tmp); len(es) != 0 {
		t.Errorf("the scratch folder is left: %v", es)
	}
}

type childStat struct {
	pid, pgid   int
	comm, state string
	startTicks  uint64
}

func parseChildStat(stat string) (childStat, error) {
	pidText, rest, _ := strings.Cut(stat, " (")
	pid, err := strconv.Atoi(pidText)
	// comm can contain spaces and closing parentheses; state follows its last ')'.
	end := strings.LastIndex(rest, ") ")
	if err == nil && pid > 0 && end >= 0 {
		f := strings.Fields(rest[end+2:]) // starts at field 3 (state)
		if len(f) >= 20 && len(f[0]) == 1 {
			pgid, pgErr := strconv.Atoi(f[2])
			ticks, tickErr := strconv.ParseUint(f[19], 10, 64)
			if pgErr == nil && pgid >= 0 && tickErr == nil {
				return childStat{pid: pid, pgid: pgid, comm: rest[:end], state: f[0], startTicks: ticks}, nil
			}
		}
	}
	return childStat{}, fmt.Errorf("malformed /proc stat: %q", stat)
}

func observeChildren(records string, start, deadline time.Time) error {
	var pending []childStat
	for _, record := range strings.Split(records, "\n") {
		child, err := parseChildStat(record)
		if err != nil {
			return err
		}
		pending = append(pending, child)
	}
	for {
		final := !time.Now().Before(deadline)
		live := pending[:0]
		var failures []error
		for _, child := range pending {
			b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", child.pid))
			// A child can disappear after procfs opened stat but before the read.
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
				continue
			}
			if err != nil {
				return err
			}
			s, err := parseChildStat(string(b))
			if err != nil {
				return fmt.Errorf("child %d: %w", child.pid, err)
			}
			if s.startTicks != child.startTicks || s.state == "Z" {
				continue
			}
			if final {
				failures = append(failures, fmt.Errorf("child observed live: process=%d (%s) state=%s pgid=%d start_ticks=%d elapsed=%s", s.pid, s.comm, s.state, s.pgid, s.startTicks, time.Since(start)))
			}
			live = append(live, child)
		}
		if final || len(live) == 0 {
			return errors.Join(failures...)
		}
		pending = live
		time.Sleep(min(10*time.Millisecond, time.Until(deadline)))
	}
}
