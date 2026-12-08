// Package guardreplay compares the guards of two releases over the owner's
// recent tool calls (T345): before `jhon sync` switches to a new release,
// each call is judged by the installed release's guards and the new one's,
// in a scratch folder of its own, and every verdict that changed is listed.
// It is a notice, never a gate (S13): whatever happens here, the install
// goes on.
package guardreplay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/audit"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
)

// Config is one comparison: the owner's home (his sessions, pi's
// jhon.json), his state root (XDG_STATE_HOME's) and the folders of it the
// guards read (modes, grants, always, session grants, workspace), copied
// in; the installed release and the new one; the window, the calls and the
// time it may take, and the calls judged at once.
type Config struct {
	Home, State string
	Copy        []string
	Old, New    string
	Days, Max   int
	Budget      time.Duration
	Jobs        int
}

// Defaults is the comparison `jhon sync` makes: the last 7 days, at most
// 300 distinct calls, 20 s, 4 at once (measured at about 11 ms a call per
// binary with 4 at once).
func Defaults(home, state string, copy []string, old, new string) Config {
	return Config{Home: home, State: state, Copy: copy, Old: old, New: new, Days: 7, Max: 300, Budget: 20 * time.Second, Jobs: 4}
}

// recent reads the calls (a variable for the tests).
var recent = audit.RecentCalls

// verdict is a call's verdict (allow, ask, refuse, error), its answer's
// text, and the scope an ask offers.
type verdict struct {
	kind, text string
	scope      struct {
		Class, TimedRoot string
		Always           struct{ Owner string }
	}
}

// Notice is the lines `jhon sync` prints before its switch: none when there
// is nothing to compare (no installed release, the same one, no recent
// call), else the comparison or why it could not be made.
func Notice(c Config) (out []string) {
	defer func() {
		if p := recover(); p != nil {
			out = notCompared(fmt.Sprint("an error in the comparison: ", p))
		}
	}()
	if c.Old == "" || c.Old == c.New {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.Budget)
	defer cancel()
	// A signal ends the comparison and the sync with it (watch).
	w := newWatch(cancel)
	defer w.done()
	since := time.Now().Add(-time.Duration(c.Days) * 24 * time.Hour)
	cwds := map[string]bool{}
	calls := recent(ctx, c.Home, since, c.Max, func(a audit.Call) bool {
		if _, ok := cwds[a.Cwd]; !ok {
			fi, err := os.Stat(a.Cwd)
			cwds[a.Cwd] = filepath.IsAbs(a.Cwd) && err == nil && fi.IsDir()
		}
		return cwds[a.Cwd] && slices.ContainsFunc(guard.Matchers, func(m guard.Matcher) bool { return slices.Contains(m.Tools, a.Tool) })
	})
	if ctx.Err() != nil {
		return notCompared(fmt.Sprintf("your sessions could not be read within %v", c.Budget))
	}
	if len(calls) == 0 {
		return nil
	}
	if fi, err := os.Stat(filepath.Join(c.Old, "build", "jhon")); err != nil || !fi.Mode().IsRegular() {
		return notCompared("the installed Jhon at " + tilde(c.Home, c.Old) + " has no binary")
	}
	dir, err := w.mkdir()
	if err != nil {
		return notCompared("no scratch folder: " + err.Error())
	}
	defer os.RemoveAll(dir)
	r := &run{c: c, w: w, dir: dir, args: guardArgs(c.Home)}
	for i, rel := range []string{c.Old, c.New} {
		if err := r.prepare(i, rel); err != nil {
			return notCompared(err.Error())
		}
		if why := r.answers(ctx, i); why != "" {
			return notCompared([]string{"the installed Jhon's ", "this release's "}[i] + why)
		}
	}
	judged := make([]*[2]verdict, len(calls))
	next := make(chan int)
	var wg sync.WaitGroup
	for range max(c.Jobs, 1) {
		wg.Go(func() {
			for i := range next {
				o, ok1 := r.judge(ctx, 0, calls[i])
				n, ok2 := r.judge(ctx, 1, calls[i])
				if ok1 && ok2 {
					judged[i] = &[2]verdict{o, n}
				}
			}
		})
	}
feed:
	for i := range calls {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	return report(c, calls, judged, ctx.Err() != nil)
}

// run is one comparison's folder and each release's environment.
type run struct {
	c    Config
	w    *watch
	dir  string
	args []string
	bins [2]string
	envs [2][]string
}

// prepare gives release i a home, a state holding a copy of the owner's,
// caches and a TMPDIR in the folder, the sandbox off (the sandbox is no
// guard), and no telemetry or Engram.
func (r *run) prepare(i int, release string) error {
	name := filepath.Join(r.dir, fmt.Sprint(i))
	state := filepath.Join(name, "state")
	for _, d := range []string{"home", "config", "cache", "tmp"} {
		if err := os.MkdirAll(filepath.Join(name, d), 0o700); err != nil {
			return err
		}
	}
	for _, from := range r.c.Copy {
		_ = filepath.WalkDir(from, func(p string, e fs.DirEntry, err error) error {
			rel, rerr := filepath.Rel(r.c.State, p)
			if err != nil || rerr != nil || !e.Type().IsRegular() {
				return nil
			}
			if info, err := e.Info(); err != nil || info.Size() > 1<<20 {
				return nil
			}
			if b, err := os.ReadFile(p); err == nil && os.MkdirAll(filepath.Dir(filepath.Join(state, rel)), 0o700) == nil {
				_ = os.WriteFile(filepath.Join(state, rel), b, 0o600)
			}
			return nil
		})
	}
	settings := filepath.Join(name, "settings.toml")
	r.bins[i] = filepath.Join(release, "build", "jhon")
	r.envs[i] = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(name, "home"), "XDG_STATE_HOME=" + state,
		"XDG_CONFIG_HOME=" + filepath.Join(name, "config"), "XDG_CACHE_HOME=" + filepath.Join(name, "cache"), "TMPDIR=" + filepath.Join(name, "tmp"),
		"JHON_ROOT=" + release, "JHON_SETTINGS=" + settings, "JHON_TELEMETRY=off", noEngram, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0"}
	return os.WriteFile(settings, []byte("[sandbox]\nmode = \"off\"\n"), 0o600)
}

// answers is "" when release i's hook names its guards, else why not.
func (r *run) answers(ctx context.Context, i int) string {
	code, _, _, why := r.output(ctx, i, r.dir, []string{"hook", "pre-tool", "--matchers"}, nil)
	switch {
	case why == "" && code != 0 || why == "overflow":
		return "guards did not answer"
	case why == "deadline":
		return fmt.Sprintf("guards did not answer within %v", r.c.Budget)
	}
	return why
}

// maxOutput is the most a run may print on each of stdout and stderr.
const maxOutput = 1 << 20

// capped keeps at most maxOutput bytes; past them it ends the run (F6).
type capped struct {
	b    bytes.Buffer
	over func()
}

func (w *capped) Write(p []byte) (int, error) {
	if w.b.Len()+len(p) > maxOutput {
		w.over()
		return len(p), nil
	}
	return w.b.Write(p)
}

// output runs release i in cwd, in its own process group: its exit code,
// stdout and stderr; why is "" or what kept it from answering: it could
// not start ("binary cannot run: …"), the budget ended ("deadline"), or it
// printed too much ("overflow", it is then ended with its group).
func (r *run) output(ctx context.Context, i int, cwd string, args []string, stdin []byte) (code int, stdout, stderr []byte, why string) {
	c := exec.CommandContext(ctx, r.bins[i], args...)
	c.Dir, c.Env, c.Stdin, c.WaitDelay = cwd, r.envs[i], bytes.NewReader(stdin), time.Second
	group(c)
	var over atomic.Bool
	end := func() {
		if !over.Swap(true) {
			killGroup(c.Process.Pid)
		}
	}
	out, errs := &capped{over: end}, &capped{over: end}
	c.Stdout, c.Stderr = out, errs
	if err := r.w.start(c); err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return 0, nil, nil, "binary cannot run: " + err.Error()
	}
	defer r.w.forget(c.Process.Pid)
	_ = c.Wait()
	switch {
	case ctx.Err() != nil:
		why = "deadline"
	case over.Load():
		why = "overflow"
	}
	return c.ProcessState.ExitCode(), out.b.Bytes(), errs.b.Bytes(), why
}

// noEngram points Jhon's Engram command at nothing: a hook flushes no
// queued record of the owner's project into Engram.
var noEngram = "JHON_" + strings.ToUpper(integrations.Engram) + "=/dev/null/" + integrations.Engram

// guardArgs are the guards pi's shell names and their arguments
// (shell/lib/guards/guards.ts), from the installed pi config when it has them.
func guardArgs(home string) []string {
	var cfg struct{ VcsDirs, Protected []string }
	if b, err := os.ReadFile(filepath.Join(home, ".pi", "jhon", "jhon.json")); err != nil || json.Unmarshal(b, &cfg) != nil || len(cfg.VcsDirs) == 0 {
		share := filepath.Join(home, ".local", "share", "jhon")
		cfg.VcsDirs, cfg.Protected = []string{".git", ".hg", ".svn"}, []string{filepath.Join(share, "releases"), filepath.Join(share, "current"), filepath.Join(home, ".local", "bin", "jhon")}
	}
	args := append([]string{"hook", "pre-tool", "--agent", "*", "safety-guard", "vcs-guard"}, cfg.VcsDirs...)
	return append(append(append(args, "framework-guard"), cfg.Protected...), "secrets-guard", "route-guard")
}

// judge is release i's verdict on call a, as its caller made it; false
// when it did not answer.
func (r *run) judge(ctx context.Context, i int, a audit.Call) (verdict, bool) {
	var input any
	_ = json.Unmarshal([]byte(a.Input), &input)
	p := map[string]any{"hook_event_name": "PreToolUse", "tool_name": a.Tool, "tool_input": input, "cwd": a.Cwd, "session_id": a.Session, "permission_mode": "default"}
	args := r.args
	if a.Agent != "" {
		args = append(slices.Clone(args), "scope-guard")
	}
	switch {
	case a.Runtime == "pi" && a.Agent != "":
		delete(p, "permission_mode")
		p["jhon_runtime"], p["agent_id"], p["launch_prompt"] = "pi", "pi-child", a.Launch
	case a.Runtime == "pi":
		p["jhon_runtime"] = "pi"
	case a.Agent != "":
		p["agent_id"], p["agent_type"], p["transcript_path"] = a.Agent, a.AgentType, a.Transcript
	}
	payload, _ := json.Marshal(p)
	code, stdout, stderr, why := r.output(ctx, i, a.Cwd, args, payload)
	if why != "" {
		return verdict{}, false
	}
	var v verdict
	var j struct {
		Out struct {
			Decision string           `json:"permissionDecision"`
			Reason   string           `json:"permissionDecisionReason"`
			Scope    *json.RawMessage `json:"jhonAskScope"`
		} `json:"hookSpecificOutput"`
	}
	switch {
	case code == 2:
		v.kind, v.text = "refuse", string(stderr)
	case code != 0:
		v.kind = "error"
	case json.Unmarshal(stdout, &j) == nil && j.Out.Decision == "ask":
		v.kind, v.text = "ask", j.Out.Reason
		if j.Out.Scope != nil {
			_ = json.Unmarshal(*j.Out.Scope, &v.scope)
		}
	case j.Out.Decision == "deny":
		v.kind, v.text = "refuse", j.Out.Reason
	default:
		v.kind = "allow"
	}
	return v, true
}
