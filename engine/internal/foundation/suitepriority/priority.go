// Package suitepriority lowers the scheduling priority of suites, not the controller.
package suitepriority

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
)

// Policy is shared by the suite commands of one invocation.
type Policy struct {
	once    sync.Once
	workers string
}

// Start keeps the launching thread alive until finished closes: on Linux a
// child with Pdeathsig watches its launching thread, not just the process.
func (p *Policy) Start(cmd *exec.Cmd, finished <-chan struct{}) error {
	if p == nil {
		return cmd.Start()
	}
	const key = "PYTEST_XDIST_AUTO_NUM_WORKERS"
	p.once.Do(func() {
		n := max(1, runtime.NumCPU()/2)
		if existing, err := strconv.Atoi(os.Getenv(key)); err == nil && existing > 0 {
			n = min(n, existing)
		}
		p.workers = strconv.Itoa(n)
		fmt.Fprintf(os.Stderr, "suite priority lowered; xdist auto <= %d\n", n)
	})
	cmd.Env = append(cmd.Env, key+"="+p.workers)
	return startLowered(cmd, finished)
}
