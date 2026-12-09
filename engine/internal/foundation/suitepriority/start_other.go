//go:build !linux

package suitepriority

import "os/exec"

// Other Unix systems may apply setpriority to the whole process. Use nice
// around the resolved launcher rather than changing the controller there.
func startLowered(cmd *exec.Cmd, _ <-chan struct{}) error {
	nice, err := exec.LookPath("nice")
	if err != nil {
		return err
	}
	cmd.Args = append([]string{"nice", "-n", "10", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = nice
	return cmd.Start()
}
