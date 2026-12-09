package guardreplay

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Closing stdin lets cat exit normally; Wait proves it was reaped, even if
// the observation fails. No signal is needed to control these fixtures.
func heldChild(t *testing.T) (record string, release func()) {
	t.Helper()
	cmd := exec.Command("cat")
	in, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	release = sync.OnceFunc(func() {
		if err := in.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", cmd.Process.Pid))
	must(t, err)
	return strings.TrimSpace(string(b)), release
}

func TestObserveReplayChildren(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux /proc stat")
	}
	t.Run("exit_in_remaining_time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			record, release := heldChild(t)
			start := time.Now()
			time.Sleep(time.Second) // replay already consumed part of the outer bound
			time.AfterFunc(time.Second, release)
			must(t, observeChildren(record, start, start.Add(5*time.Second)))
			if elapsed := time.Since(start); elapsed < 2*time.Second || elapsed >= 5*time.Second {
				t.Errorf("returned at %s; want after exit and before the deadline", elapsed)
			}
		})
	})
	t.Run("still_live_at_shared_deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			first, release := heldChild(t)
			last, _ := heldChild(t)
			start := time.Now()
			time.Sleep(time.Second + time.Millisecond) // remaining time is not a whole sampling interval
			time.AfterFunc(time.Second, release)
			err := observeChildren(first+"\n"+last, start, start.Add(5*time.Second))
			if err == nil {
				t.Fatal("accepted a still-live child")
			}
			f := strings.Fields(last) // known comm: (cat)
			for _, want := range []string{f[0] + " (cat)", "pgid=" + f[4], "state=", "start_ticks=" + f[21], "elapsed=5s"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q missing from %q", want, err)
				}
			}
			if got := time.Since(start); got != 5*time.Second {
				t.Errorf("observed for %s from the original start; want 5s", got)
			}
			t.Log(err)
		})
	})
	t.Run("same_pid_different_start", func(t *testing.T) {
		record, _ := heldChild(t)
		f := strings.Fields(record) // synthetic older identity for the same live PID
		f[21] = "0"
		now := time.Now()
		must(t, observeChildren(strings.Join(f, " "), now, now))
	})
}
