package execution

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"syscall"
)

// runNumber is a random number, the part of a run's file name that makes it
// the run's own.
func runNumber() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return strconv.FormatUint(uint64(binary.BigEndian.Uint32(b[:])), 10)
}

// lockFile is the lock beside a run's file: `<file>.lock`.
func lockFile(file string) string { return file + ".lock" }

// hold makes and takes the lock beside a run's file, which this process
// holds while the file is its (T256, L1728): the kernel lets it go when the
// process ends, killed or not, and a process in another pid namespace (a
// sandboxed jhon is pid 2 and sees no host process) sees it held exactly as
// a host process does. Taken before the file is made, so a sweep never
// meets the file of a live run without its lock held; a lock a sweep removed
// between its making and its taking is made again.
func hold(file string) (*os.File, error) {
	for range 100 {
		f, err := os.OpenFile(lockFile(file), os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
		if same(f, lockFile(file)) {
			return f, nil
		}
		f.Close()
	}
	return nil, errors.New("could not hold the lock of " + file)
}

// same is whether the open file f is still the one at path.
func same(f *os.File, path string) bool {
	a, err1 := f.Stat()
	b, err2 := os.Stat(path)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// let lets go of the lock hold took on file's, and removes it: the file is
// gone or published.
func let(lock *os.File, file string) {
	if lock == nil {
		return
	}
	if same(lock, lockFile(file)) {
		os.Remove(lockFile(file))
	}
	lock.Close()
}

// regular is whether path is a regular file of its own, not a link (Lstat).
func regular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}
