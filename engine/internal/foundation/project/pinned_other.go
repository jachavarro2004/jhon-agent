//go:build !unix

package project

// pin does nothing where there is no parent-death signal to follow the thread
// that forked the child.
func pin() {}

// unpin does nothing where pin does.
func unpin() {}
