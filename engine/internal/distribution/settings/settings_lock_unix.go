//go:build unix

package settings

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// POSIX record locks are propagated by NFS and released on process death.
// They are per process: avoid even opening/closing an inode we already hold,
// since POSIX closes release all of this process's locks for that inode.
var localSettingsLocks struct {
	sync.Mutex
	held map[*os.File]os.FileInfo
}

func takeSettingsLock(path string, create bool) (func(), error) {
	localSettingsLocks.Lock()
	defer localSettingsLocks.Unlock()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := filepath.Base(path)
	ownerLock := func(info os.FileInfo) bool {
		st, ok := info.Sys().(*syscall.Stat_t)
		return ok && info.Mode().IsRegular() && st.Nlink == 1 && int(st.Uid) == os.Geteuid() && info.Mode().Perm()&0o022 == 0
	}
	before, err := root.Lstat(name)
	flags := os.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if errors.Is(err, os.ErrNotExist) && create {
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil {
		return nil, err
	} else if !ownerLock(before) {
		return nil, errors.New("unsafe settings lock file")
	}
	for _, info := range localSettingsLocks.held {
		if before != nil && os.SameFile(info, before) {
			return nil, ErrBusy
		}
	}
	file, err := root.OpenFile(name, flags, 0o600)
	if errors.Is(err, os.ErrExist) && flags&os.O_EXCL != 0 {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !ownerLock(info) || before != nil && !os.SameFile(info, before) {
		return nil, errors.New("unsafe settings lock file")
	}
	record := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0}
	for {
		err = unix.FcntlFlock(file.Fd(), unix.F_SETLK, &record)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EAGAIN) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, err
	}
	current, err := os.Lstat(path)
	if err != nil || !ownerLock(current) || !os.SameFile(info, current) {
		return nil, errSettingsChanged
	}
	if localSettingsLocks.held == nil {
		localSettingsLocks.held = make(map[*os.File]os.FileInfo)
	}
	localSettingsLocks.held[file] = info
	keep = true
	return func() {
		localSettingsLocks.Lock()
		defer localSettingsLocks.Unlock()
		_ = file.Close()
		delete(localSettingsLocks.held, file)
	}, nil
}

func multiplyLinked(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}

func settingsDirectoryWritable(dir string) error {
	return unix.Access(dir, unix.W_OK|unix.X_OK)
}
