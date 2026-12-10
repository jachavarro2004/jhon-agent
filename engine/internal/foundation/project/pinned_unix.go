//go:build unix

package project

import "runtime"

// pin keeps the calling goroutine on its OS thread until unpin: the child's
// parent-death signal follows the thread that forked it, not the process.
func pin() { runtime.LockOSThread() }

// unpin releases the thread pin held.
func unpin() { runtime.UnlockOSThread() }
