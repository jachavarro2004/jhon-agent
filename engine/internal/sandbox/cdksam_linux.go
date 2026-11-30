package sandbox

import (
	"syscall"
	"time"
)

// changedSince is whether the file at p, or the link at p, changed at or
// after t (its inode change time, which no process of the user's can set
// back, as it can a modification time; a write, a rename onto it, a link
// and a mode change all set it); false for a file that is not there.
func changedSince(p string, t time.Time) bool {
	for _, stat := range []func(string, *syscall.Stat_t) error{syscall.Lstat, syscall.Stat} {
		var st syscall.Stat_t
		if stat(p, &st) == nil && !time.Unix(st.Ctim.Sec, st.Ctim.Nsec).Before(t.Add(-changedSlack)) {
			return true
		}
	}
	return false
}
