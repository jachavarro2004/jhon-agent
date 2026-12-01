//go:build !unix

package discover

import "os"

// ownedByMe is false where Jhon cannot read a folder's owner: a stale
// folder there is left as it is.
func ownedByMe(os.FileInfo) bool { return false }
