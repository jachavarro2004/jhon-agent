//go:build !linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
)

// Bridge is nothing off Linux, where the sandbox does not run.
type Bridge struct{}

// NewBridge makes no bridge off Linux.
func NewBridge(in Input, tools []BridgeTool, jhon string, start Starter, judge Judge) (*Bridge, error) {
	return nil, nil
}

func (b *Bridge) View() *BridgeView { return nil }
func (b *Bridge) SetRoot(pid int)   {}
func (b *Bridge) Note() string      { return "" }
func (b *Bridge) Close()            {}

// EndNote says nothing off Linux.
func (b *Bridge) EndNote(bool) string { return "" }

// Audit records nothing off Linux.
func (b *Bridge) Audit(func(BridgeEnded)) {}

// Substitute takes no copy's place off Linux (T286 S5).
func (b *Bridge) Substitute(Host, Input) (bool, string) { return false, "" }

// SetCopyNote keeps nothing off Linux.
func (b *Bridge) SetCopyNote(string, []CopyUntaken) {}

// SetBroker sets up nothing off Linux.
func (b *Bridge) SetBroker(*Broker, Input, string) error { return nil }

// CredentialsMain hands nothing off Linux.
func CredentialsMain(args []string) int {
	fmt.Fprintln(os.Stderr, "jhon sandbox: no credentials: the sandbox, and its bridge, run only on Linux")
	return 1
}

// ToolSandbox starts nothing off Linux.
func ToolSandbox(bwrap string, in Input) Starter {
	return func(BridgeCall) (*exec.Cmd, func(), string) {
		return nil, nil, "the sandbox does not run on this system"
	}
}

// BridgeCallMain runs nothing off Linux.
func BridgeCallMain(args []string) int {
	fmt.Fprintln(os.Stderr, "jhon bridge: nothing was run: the sandbox, and its bridge, run only on Linux")
	return 126
}
