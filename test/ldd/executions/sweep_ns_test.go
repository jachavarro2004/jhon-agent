package executions

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T256 verify: Jhon's sandbox runs a command under --unshare-pid, where
// jhon is pid 2 and sees none of the host's processes. A sandboxed run's
// sweep must not take a live run's private copy for a killed run's. Its
// late finish must not overwrite a record the other run already published.
func TestExecutionsASandboxedRunDoesNotSweepALiveRunsCopy(t *testing.T) {
	t.Parallel()
	bwrap, err := exec.LookPath("bwrap")
	if err != nil || exec.Command(bwrap, "--dev-bind", "/", "/", "--proc", "/proc", "--unshare-pid", "true").Run() != nil {
		t.Skip("bubblewrap starts the other pid namespace")
	}
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	q := p.Worktree(t)
	mine, theirs := p.OtherRecord(t, 0), p.OtherRecord(t, 1)
	host := exec.Command(support.Bin(t), "executions", "run", "c1", "--affected", "base", "--json")
	release := filepath.Join(t.TempDir(), "release")
	var output bytes.Buffer
	host.Stdout = &output
	host.Dir, host.Env = p.Root, support.Env(append(append([]string{}, p.Env...), "FAKE_UV_RECORD="+mine, "FAKE_UV_WAIT="+release)...)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if host.ProcessState == nil {
			_ = os.WriteFile(release, nil, 0600)
			_ = host.Wait()
		}
	})
	for end := time.Now().Add(30 * time.Second); !slices.ContainsFunc(leftBeside(t, p), func(n string) bool { return strings.HasSuffix(n, ".run") }); {
		if time.Now().After(end) {
			t.Fatal("the host's run made no private copy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	live := leftBeside(t, p)
	before := p.Shared(t)
	r := support.Run(t, support.Cmd{Args: []string{bwrap, "--dev-bind", "/", "/", "--proc", "/proc", "--unshare-pid", "--die-with-parent", support.Bin(t), "executions", "run", "c1", "--affected", "base", "--json"},
		Dir: q.Root, Env: support.Env(append(append([]string{}, q.Env...), "FAKE_UV_RECORD="+theirs)...)})
	lddtest.Equal(t, r.Code, 0, r.Out())
	for _, f := range live {
		if strings.HasSuffix(f, ".run") {
			lddtest.Equal(t, slices.Contains(leftBeside(t, p), f), true, "the live copy survives the sandbox sweep")
		}
	}
	winner := p.Shared(t)
	if winner == before {
		t.Fatal("the sandbox run did not publish")
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := host.Wait(); err != nil {
		t.Fatal(err)
	}
	lddtest.Match(t, output.String(), `shared pytest-testmon history could not be safely replaced; original kept`)
	lddtest.Equal(t, p.Shared(t) == winner, true, "the late run preserved the record published in the other namespace")
}
