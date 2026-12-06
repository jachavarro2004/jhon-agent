package guardreplay

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"time"
)

// watch holds the comparison's processes and folder while it runs. On
// SIGINT, SIGTERM or SIGHUP it kills every process group, removes the
// folder and dies by that signal: the comparison never returns to the
// sync, which never reaches its switch (F2, F3). Once done, the signals
// are the sync's own again.
type watch struct {
	mu           sync.Mutex
	dying        bool
	dir          string
	groups       map[int]bool
	cancel       func()
	sigs         chan os.Signal
	stop, exited chan struct{}
}

var errEnded = errors.New("the comparison was ended by a signal")

func newWatch(cancel func()) *watch {
	w := &watch{groups: map[int]bool{}, cancel: cancel, sigs: make(chan os.Signal, 1), stop: make(chan struct{}), exited: make(chan struct{})}
	signal.Notify(w.sigs, dieSignals...)
	go func() {
		select {
		case s := <-w.sigs:
			w.die(s)
		case <-w.stop:
			signal.Stop(w.sigs)
			select {
			case s := <-w.sigs:
				w.die(s)
			default:
			}
			close(w.exited)
		}
	}()
	return w
}

// done gives the signals back; it never returns while the watch dies.
func (w *watch) done() {
	close(w.stop)
	<-w.exited
}

func (w *watch) die(s os.Signal) {
	w.mu.Lock()
	w.dying = true
	for pid := range w.groups {
		killGroup(pid)
	}
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		left := false
		for pid := range w.groups {
			left = left || !gone(pid)
		}
		if !left {
			break
		}
	}
	if w.dir != "" {
		_ = os.RemoveAll(w.dir)
	}
	w.mu.Unlock()
	w.cancel()
	raise(s)
}

// mkdir is the comparison's scratch folder.
func (w *watch) mkdir() (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dying {
		return "", errEnded
	}
	dir, err := os.MkdirTemp("", "jhon-guard-compare-")
	w.dir = dir
	return dir, err
}

// start starts c and holds its group until forget.
func (w *watch) start(c *exec.Cmd) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dying {
		return errEnded
	}
	if err := c.Start(); err != nil {
		return err
	}
	w.groups[c.Process.Pid] = true
	return nil
}

func (w *watch) forget(pid int) {
	w.mu.Lock()
	delete(w.groups, pid)
	w.mu.Unlock()
}
