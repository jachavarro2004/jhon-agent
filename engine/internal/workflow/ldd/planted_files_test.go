//go:build unix

package ldd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// T301: a change's tasks file of each kind a sandboxed command can leave (a
// FIFO, a folder, a file over TasksLimit, a link to a device or to a file
// outside the project) is no record: Documented is false, without
// blocking, never true from a file it did not read.
func TestATasksFileThatCannotBeReadIsNoRecord(t *testing.T) {
	record := "## Intent\nx\nDelivers: x\nNo spec change: a refactor\n"
	for _, kind := range []string{"regular", "fifo", "dir", "big", "device", "outside"} {
		dir := t.TempDir()
		p := filepath.Join(dir, "tasks.md")
		var err error
		switch kind {
		case "regular":
			err = os.WriteFile(p, []byte(record), 0o644)
		case "fifo":
			err = syscall.Mkfifo(p, 0o600)
		case "dir":
			err = os.Mkdir(p, 0o755)
		case "big":
			err = os.WriteFile(p, []byte(record+strings.Repeat("\n", TasksLimit)), 0o644)
		case "device":
			err = os.Symlink("/dev/zero", p)
		case "outside":
			far := filepath.Join(t.TempDir(), "far.md")
			if err = os.WriteFile(far, []byte(record), 0o644); err == nil {
				err = os.Symlink(far, p)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() { done <- Documented(layout.For(dir), dir, High) }()
		select {
		case got := <-done:
			if got != (kind == "regular") {
				t.Errorf("%s: Documented = %v", kind, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: Documented did not return in 5s", kind)
		}
	}
}

// L149 A1: a link planted at the delivery record's temporary name (in the
// project, writable from the sandbox) is not written through.
func TestWriteDeliveryNeverWritesThroughAPlantedLink(t *testing.T) {
	owner := filepath.Join(t.TempDir(), "owner")
	if err := os.WriteFile(owner, []byte("# owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	abs := DeliveryRecord(root, "c1")
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(owner, fmt.Sprintf("%s.tmp-%d", abs, os.Getpid())); err != nil {
		t.Fatal(err)
	}
	if err := WriteDelivery(root, "c1", Delivery{}); err == nil {
		t.Error("the delivery was written through the planted link")
	}
	if b, _ := os.ReadFile(owner); string(b) != "# owner\n" {
		t.Errorf("the owner's file became %q", b)
	}
}
