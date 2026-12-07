//go:build windows

package guardreplay

import (
	"os"
	"os/exec"
)

var dieSignals = []os.Signal{os.Interrupt}

// group leaves c as it is: its end kills the process.
func group(*exec.Cmd) {}

func killGroup(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func gone(int) bool { return true }

func raise(os.Signal) { os.Exit(1) }
