//go:build !linux

package sandbox

import "time"

// changedSince tells nothing off Linux, where the sandbox and its bridge do
// not run.
func changedSince(string, time.Time) bool { return false }
