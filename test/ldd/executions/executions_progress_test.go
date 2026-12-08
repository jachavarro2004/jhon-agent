// T299 part 1: while a project's command runs, `jhon executions run` (and
// prime) writes a progress line to stderr at a steady interval: the first
// after 30 s, then one every 60 s (JHON_EXECUTIONS_PROGRESS shortens them
// here). A command that is not pytest, or a pytest that did not load Jhon's
// plugin (the fake uv here), says its elapsed time and its last output line;
// --json's document stays alone on stdout. A real pytest's numbers are in
// executions_testmon_real_test.go.
//
// No test here reads the wall clock for what a line says: each holds the
// command at a known point (a file it waits for) until the line it expects
// was written, so a loaded machine writes the same lines, later.
package executions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// progressLines are stderr's progress lines of label.
func progressLines(stderr, label string) []string {
	return regexp.MustCompile(`(?m)^\.\.\. `+regexp.QuoteMeta(label)+`: running .*$`).FindAllString(stderr, -1)
}

// bgRun is a jhon started in the background, its output read as it comes.
type bgRun struct {
	cmd            *exec.Cmd
	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	done           chan struct{}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// startJhon starts `jhon <args>` in dir with env; the test's end kills it
// if it still runs.
func startJhon(t *testing.T, dir string, env []string, args ...string) *bgRun {
	t.Helper()
	r := &bgRun{done: make(chan struct{})}
	r.cmd = exec.Command(support.Bin(t), args...)
	r.cmd.Dir, r.cmd.Env = dir, env
	r.cmd.Stdout, r.cmd.Stderr = lockedWriter{&r.mu, &r.stdout}, lockedWriter{&r.mu, &r.stderr}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		r.cmd.Wait()
		close(r.done)
	}()
	t.Cleanup(func() {
		select {
		case <-r.done:
		default:
			r.cmd.Process.Kill()
			<-r.done
		}
	})
	return r
}

func (r *bgRun) Stderr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stderr.String()
}

func (r *bgRun) Stdout() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stdout.String()
}

// waitLines waits until stderr holds n progress lines of label matching re.
func (r *bgRun) waitLines(t *testing.T, label, re string, n int) {
	t.Helper()
	want := regexp.MustCompile(re)
	for end := time.Now().Add(120 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got := 0
		for _, l := range progressLines(r.Stderr(), label) {
			if want.MatchString(l) {
				got++
			}
		}
		if got >= n {
			return
		}
		select {
		case <-r.done:
			t.Fatalf("jhon ended before %d lines matching %s:\n%s", n, re, r.Stderr())
		default:
		}
		if time.Now().After(end) {
			t.Fatalf("no %d lines matching %s:\n%s", n, re, r.Stderr())
		}
	}
}

// wait waits for jhon's end and is its exit code.
func (r *bgRun) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(300 * time.Second):
		t.Fatalf("jhon did not end:\n%s", r.Stderr())
	}
	return r.cmd.ProcessState.ExitCode()
}

// waitFile waits until path exists; a run it waits on is said when it does not.
func waitFile(t *testing.T, path string, on ...*bgRun) {
	t.Helper()
	for end := time.Now().Add(120 * time.Second); !lddtest.Exists(path); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			said := ""
			for _, r := range on {
				said += "\n" + r.Stdout() + "\n" + r.Stderr()
			}
			t.Fatalf("%s never appeared%s", path, said)
		}
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A command that is not pytest: elapsed and its last line, one line per
// interval at most, on stderr; its output held while other projects run
// beside it, its progress never held.
func TestExecutionsRunSaysWhereALongCommandIs(t *testing.T) {
	t.Parallel()
	app := `printf 'step one\n'; printf '\033[1mbuilding\033[0m 42%%'; echo $$ > "$T299_PRINTED"; while [ ! -e "$T299_RELEASE" ]; do sleep 0.05; done`
	root := lddtest.NodeWorkspace(t, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: true\n  app: " + app + "\n  tool: true\n  other: true\n"})
	scratch := lddtest.Temp(t)
	line := regexp.MustCompile(`^\.\.\. app: running (\d+) s; (no output yet|last output: (step one|building 42%))$`)
	for i, args := range [][]string{{"--json"}, {"--force"}} {
		printed, release := filepath.Join(scratch, "printed"+strconv.Itoa(i)), filepath.Join(scratch, "release"+strconv.Itoa(i))
		endAtCleanup(t, printed)
		start := time.Now()
		r := startJhon(t, root, support.Env("JHON_EXECUTIONS_PROGRESS=1,1", "T299_PRINTED="+printed, "T299_RELEASE="+release), append([]string{"executions", "run", "c1"}, args...)...)
		waitFile(t, printed)
		// Two lines once the command wrote its output: its last line, cleaned.
		r.waitLines(t, "app", `^\.\.\. app: running \d+ s; last output: building 42%$`, 2)
		touch(t, release)
		lddtest.Equal(t, r.wait(t), 0, r.Stderr())
		took := time.Since(start)
		lines := progressLines(r.Stderr(), "app")
		last := -1
		for _, l := range lines {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("a progress line: %q", l)
			}
			// One line per interval at most: each later than the one before by
			// a whole interval, and no more of them than seconds the run took.
			s, _ := strconv.Atoi(m[1])
			if s <= last {
				t.Errorf("a line at %d s after one at %d s:\n%s", s, last, r.Stderr())
			}
			last = s
		}
		if len(lines) > int(took.Seconds()) {
			t.Errorf("%d progress lines in %v", len(lines), took)
		}
		lddtest.NoMatch(t, r.Stdout(), `running \d`, "no progress on stdout")
		if args[0] == "--json" {
			var doc map[string]any
			if err := json.Unmarshal([]byte(r.Stdout()), &doc); err != nil {
				t.Fatalf("stdout is not one JSON document: %v\n%s", err, r.Stdout())
			}
			// Held output comes after its progress, whole.
			lddtest.Match(t, r.Stderr(), `(?s)\.\.\. app: running \d+ s.*==> app: .*step one`)
		}
	}
}

// A run shorter than the first interval (30 s) says nothing more than before.
func TestExecutionsAShortRunWritesNoProgress(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, nil)
	r := jhonGitEnv(t, root, nil, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.NoMatch(t, r.Stderr, `running`)
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, r.Stdout)
	}
}

// A pytest that did not load Jhon's plugin (the fake uv) gets the elapsed
// and its last output line, like any other command; so does prime.
func TestExecutionsAPytestWithoutThePluginSaysItsLastLine(t *testing.T) {
	t.Parallel()
	say := `collected 4 items\ntests/test_util.py ..`
	for _, args := range [][]string{{"executions", "run", "c1", "--affected", "base", "--json"}, {"executions", "prime"}} {
		p := lddtest.NewPytestProject(t)
		scratch := lddtest.Temp(t)
		release, ready := filepath.Join(scratch, "release"), filepath.Join(scratch, "ready")
		endAtCleanup(t, ready)
		r := startJhon(t, p.Root, support.Env(append(append([]string{}, p.Env...), "FAKE_UV_SAY="+say, "FAKE_UV_WAIT="+release, "FAKE_UV_READY="+ready, "JHON_EXECUTIONS_PROGRESS=1,1")...), args...)
		r.waitLines(t, "lib", `^\.\.\. lib: running \d+ s; last output: tests/test_util\.py \.\.$`, 1)
		touch(t, release)
		lddtest.Equal(t, r.wait(t), 0, r.Stderr())
	}
}

// jhonGitEnv runs jhon in root with env added to the test environment.
func jhonGitEnv(t *testing.T, root string, env []string, args ...string) support.Result {
	t.Helper()
	return support.Jhon(t, root, support.Env(env...), args...)
}

// endAtCleanup ends, when the test ends whatever its outcome, the process
// whose pid each file holds (a process the test holds at a point of its
// own, which wrote it): only when that process's environment names the file
// (a pid another process took since is never touched), with SIGKILL, and it
// waits for it to go. No test leaves a process behind, also when an
// assertion fails before the test released it (L144).
func endAtCleanup(t *testing.T, pidFiles ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, f := range pidFiles {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil || pid <= 1 {
				continue
			}
			env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
			if err != nil || !bytes.Contains(env, []byte("="+f+"\x00")) {
				continue
			}
			syscall.Kill(pid, syscall.SIGKILL)
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				st, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
				if err != nil || strings.Contains(string(st), ") Z ") {
					break
				}
			}
		}
	})
}
