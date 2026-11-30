package execution

import (
	"os/exec"
	"runtime"
	"syscall"
	"testing"
)

// The command gets SIGTERM when this process dies first (T299): a jhon
// killed with SIGKILL, or by a job's stop, ends its pytest as a stop does.
func TestRunOneGivesTheCommandAParentDeathSignal(t *testing.T) {
	cmd := exec.Command("true")
	runWithParentDeath(cmd)
	defer runtime.UnlockOSThread()
	if a := cmd.SysProcAttr; a == nil || !a.Setsid || a.Pdeathsig != syscall.SIGTERM {
		t.Errorf("%+v", cmd.SysProcAttr)
	}
}
