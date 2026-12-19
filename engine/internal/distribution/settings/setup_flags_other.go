//go:build !unix

package settings

// Unix open flags are unavailable here. The descriptor must still match
// the regular file inspected before opening it.
const setupReadFlags = 0
