package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"golang.org/x/sys/unix"
)

func syncTerminal(t *testing.T, answer string) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	if _, err := master.WriteString(answer + "\n"); err != nil {
		t.Fatal(err)
	}
	return slave
}

func TestSyncKeepsOnlyTheHooksApprovedOnSuccess(t *testing.T) {
	root := filepath.Join(syncHome(t), "work")
	syncPut(t, settings.Path(), "schema = 1\n[sandbox]\nallow_write = [\"~/work\"]\n")
	syncPut(t, filepath.Join(root, ".claude/hooks/original.sh"), "#!/bin/sh\n")
	t.Chdir(root)

	prompt := "jhon: what runs outside the sandbox in 1 folder you never started in, to record as approved:\n" +
		"  " + root + ": 1 file that runs\n" +
		"jhon: `jhon start` asks once in each of them unless you record them now; record them? [y/N] "
	run := func(t *testing.T, releaseCode int, wantErr string) {
		t.Helper()
		stdin := os.Stdin
		os.Stdin = syncTerminal(t, "y")
		defer func() { os.Stdin = stdin }()
		code, stdout, stderr, err := captureSync(t, func() (int, error) {
			return runSyncRelease([]string{"--no-guard-compare"}, func(_ release.Roots, o *release.Out) int {
				if releaseCode != 0 {
					syncAbsent(t, hookRecordPath(root))
					return o.Die("synthetic release failure after consent")
				}
				return 0
			})
		})
		if code != releaseCode || err != nil || stdout != "" || stderr != wantErr {
			t.Errorf("sync exit %d (%v), stdout %q, stderr %q; want exit %d, no stdout, and stderr %q", code, err, stdout, stderr, releaseCode, wantErr)
		}
	}
	t.Run("failure discards consent", func(t *testing.T) {
		run(t, 1, prompt+"jhon: synthetic release failure after consent\n")
		syncAbsent(t, hookRecordPath(root))
	})
	t.Run("success records consent", func(t *testing.T) {
		run(t, 0, prompt+"jhon: recorded 1 folder\n")
		var approved bool
		code, stdout, stderr, _ := captureSync(t, func() (int, error) {
			var code int
			code, approved = hooksApproved("Claude Code", "jhon start", false)
			return code, nil
		})
		if code != 0 || !approved || stdout != "" || stderr != "" {
			t.Errorf("unchanged hooks: exit %d approved=%v, stdout %q, stderr %q", code, approved, stdout, stderr)
		}
	})
	t.Run("next sync is quiet and new hooks still require consent", func(t *testing.T) {
		record, err := os.ReadFile(hookRecordPath(root))
		if err != nil {
			t.Fatal(err)
		}
		syncPut(t, filepath.Join(root, ".claude/hooks/new.sh"), "#!/bin/sh\n")
		run(t, 0, "")
		syncContents(t, hookRecordPath(root), string(record))

		stdin := os.Stdin
		os.Stdin = syncTerminal(t, "n")
		defer func() { os.Stdin = stdin }()
		var approved bool
		code, stdout, stderr, _ := captureSync(t, func() (int, error) {
			var code int
			code, approved = hooksApproved("Claude Code", "jhon start", false)
			return code, nil
		})
		wantErr := "jhon: what runs outside the sandbox here changed since you last approved it:\n" +
			"  " + root + "\n    new .claude/hooks/new.sh\n      + #!/bin/sh\n" +
			"jhon: approve these and start Claude Code? [y/N] jhon: Claude Code not started; nothing was approved\n"
		if code != 1 || approved || stdout != "" || stderr != wantErr {
			t.Errorf("changed hooks: exit %d approved=%v, stdout %q, stderr %q", code, approved, stdout, stderr)
		}
		syncContents(t, hookRecordPath(root), string(record))
	})
}
