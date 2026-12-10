package project

import "os/exec"

// PinnedCmd is a command whose child must outlive the OS thread that forked
// it: groupKill gives it the parent-death signal (dieWithJhon), and Go ends a
// thread as soon as the goroutine locked to it returns, which suitepriority's
// does on purpose (P33, #215). Its Run, Output, CombinedOutput, and its
// Start followed by Wait keep the calling goroutine on one OS thread from
// the fork until the child is reaped, so the child dies only with Jhon, never
// with a thread that retired while it ran (T0, P41).
//
// Start and Wait must be called on the same goroutine: Start pins the thread
// and Wait unpins it. A Start that fails unpins it before returning.
type PinnedCmd struct {
	*exec.Cmd
	pinned bool
}

// pinnedCmd is cmd as one to run on the thread that forks it.
func pinnedCmd(cmd *exec.Cmd) *PinnedCmd { return &PinnedCmd{Cmd: cmd} }

// Run is exec.Cmd.Run, held on its thread until the child is reaped.
func (c *PinnedCmd) Run() error {
	pin()
	defer unpin()
	return c.Cmd.Run()
}

// Output is exec.Cmd.Output, held on its thread until the child is reaped.
func (c *PinnedCmd) Output() ([]byte, error) {
	pin()
	defer unpin()
	return c.Cmd.Output()
}

// CombinedOutput is exec.Cmd.CombinedOutput, held the same way.
func (c *PinnedCmd) CombinedOutput() ([]byte, error) {
	pin()
	defer unpin()
	return c.Cmd.CombinedOutput()
}

// Start is exec.Cmd.Start, kept on this goroutine's thread until Wait.
func (c *PinnedCmd) Start() error {
	pin()
	if err := c.Cmd.Start(); err != nil {
		unpin()
		return err
	}
	c.pinned = true
	return nil
}

// Wait is exec.Cmd.Wait, releasing the thread Start pinned: it must run on
// the goroutine that called Start.
func (c *PinnedCmd) Wait() error {
	if !c.pinned {
		return c.Cmd.Wait()
	}
	c.pinned = false
	defer unpin()
	return c.Cmd.Wait()
}
