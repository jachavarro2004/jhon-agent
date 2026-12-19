package update

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"golang.org/x/sys/unix"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// The actual CLI/terminal boundary: a graceful SIGTERM is not the Done key,
// even while the terminal is already showing the provisional result.
func TestInteractiveUpdateSettlement(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and drives the CLI with signed synthetic releases")
	}
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	trusted := trustedRoot(t, vs)
	jhon := cli(t, "0.1.0")
	stage, archive := temp(t), filepath.Join(temp(t), name("0.2.0"))
	recoveryRelease(t, stage, "0.2.0", nextCommit)
	if b, err := exec.Command("tar", "-czf", archive, "-C", stage, "build", "shell").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	body := []byte(support.Read(t, archive))
	core, studio := &releases{}, &studioReleases{}
	var base string
	var lookups atomic.Int32
	coreHTTP := core.handler(&base)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" || strings.HasPrefix(r.URL.Path, "/dl/jhon-") {
			coreHTTP.ServeHTTP(w, r)
		} else {
			if r.URL.Path == "/repos/jachavarro2004/jhon-studio/releases" {
				lookups.Add(1)
			}
			studio.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	n := name("0.2.0")
	core.set("v0.2.0", map[string][]byte{n: body, n + ".sha256": fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(body), n), n + ".sigstore.json": signBundle(t, vs, workflow, body)})
	studio.add(t, vs, base, "0.1.0", ">=0.2.0", "https://github.com/jachavarro2004/jhon-studio/.github/workflows/release.yml@refs/tags/v0.1.0")
	const staleExecutable = "Roll back with different executable and active versions"
	const failedCheck = "Quit after failed check"
	for _, end := range []string{"Done", "terminal SIGTERM", "Roll back from Update", staleExecutable, "irreversible core settlement failure", failedCheck} {
		t.Run(end, func(t *testing.T) {
			e := scratch(t, trusted)
			pi := end == "terminal SIGTERM"
			settings := fmt.Sprintf("schema = 1\n\n[runtimes]\nclaude_code = true\npi = %t\n\n[integrations]\nstudio = true\n", pi)
			support.Write(t, e.home, map[string]string{legacyFile: oldRecord, ".claude/CLAUDE.md": ownerMD, "settings.toml": settings})
			const piFile = ".pi/jhon/settings.json"
			if pi {
				support.Write(t, e.home, map[string]string{piFile: "owner pi settings\n"})
			}
			root := share(e.home)
			lookups.Store(0)
			priorID := priorCommit
			if end == "irreversible core settlement failure" {
				priorID = nextCommit // Restamping this core retains a backup through Done.
			}
			prior := "releases/" + priorID
			active := "0.1.0"
			const dashboard = ".local/state/jhon/dashboard/35639.json"
			const record = `{"pid":2147483647,"port":"35639"}`
			if end == staleExecutable {
				active = "0.1.5"
				baked := strings.Repeat("c", 40)
				recoveryRelease(t, filepath.Join(root, "releases", baked), "0.1.0", baked)
				// A scan would remove the dead owner's record; undo must not scan.
				support.Write(t, e.home, map[string]string{dashboard: record})
			}
			recoveryRelease(t, filepath.Join(root, prior), active, priorID)
			current := filepath.Join(root, "current")
			if err := os.Symlink(prior, current); err != nil {
				t.Fatal(err)
			}
			tool := filepath.Join(e.home, ".local/bin/jhon-studio")
			terminal, slave := updatePTY(t)
			defer terminal.Close()
			defer slave.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, jhon, "update")
			cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
			cmd.Env = support.Env("HOME="+e.home, "PATH="+e.bin+":/usr/bin:/bin", "TERM=xterm", "JHON_ROOT="+current, "JHON_SOURCE=",
				"JHON_TEST_TRUSTED_ROOT="+e.root, "XDG_CACHE_HOME="+filepath.Join(e.home, ".cache"), "XDG_STATE_HOME="+filepath.Join(e.home, ".local/state"),
				"JHON_SETTINGS="+filepath.Join(e.home, "settings.toml"), "JHON_RELEASES_URL="+base+"/latest", "JHON_TOOL_RELEASES_URL="+base,
				"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "https_proxy=http://127.0.0.1:1", "http_proxy=http://127.0.0.1:1")
			var stderr strings.Builder
			if end == failedCheck {
				unavailable := httptest.NewServer(http.NotFoundHandler())
				defer unavailable.Close()
				cmd.Env = append(cmd.Env, "JHON_RELEASES_URL="+unavailable.URL+"/latest")
				cmd.Stderr = &stderr
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			slave.Close()
			defer func() { cancel(); _ = cmd.Wait() }()
			var raw strings.Builder
			readThrough := func(marker string) {
				t.Helper()
				var b [8192]byte
				for !strings.Contains(ansi.Strip(raw.String()), marker) {
					n, err := terminal.Read(b[:])
					raw.Write(b[:n])
					if err != nil {
						out := ansi.Strip(raw.String())
						t.Fatalf("waiting for %q: %v; terminal tail: %q", marker, err, out[max(0, len(out)-2000):])
					}
				}
			}
			write := func(s string) {
				t.Helper()
				if _, err := terminal.WriteString(s); err != nil {
					t.Fatal(err)
				}
			}
			if end == failedCheck {
				readThrough("Could not reach GitHub")
				write("q")
				if err := cmd.Wait(); err != nil {
					t.Errorf("quit after failed check: %v", err)
				}
				equal(t, stderr.String(), "")
				equal(t, lookups.Load(), 0)
				got, err := os.Readlink(current)
				if err != nil {
					t.Fatal(err)
				}
				equal(t, got, prior)
				equal(t, support.Read(t, filepath.Join(e.home, legacyFile)), oldRecord)
				equal(t, support.Read(t, filepath.Join(e.home, "settings.toml")), settings)
				for _, path := range []string{filepath.Join(root, "releases", nextCommit), tool, filepath.Join(e.home, modernFile)} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Errorf("failed check left %s (%v)", path, err)
					}
				}
				return
			}
			readThrough("Update available")
			write("\r")
			readThrough("Update ready: 0.2.0")
			if strings.Contains(raw.String(), "✓ Updated") || strings.Contains(raw.String(), "installed jhon-studio") {
				t.Fatalf("reported success before Done: %q", raw.String())
			}
			selected := filepath.Join(root, "releases", nextCommit)
			got, _ := os.Readlink(current)
			equal(t, got, selected)
			_, err = os.Readlink(tool)
			if err != nil {
				t.Fatalf("tool not staged beside the core: %v", err)
			}
			switch end {
			case "terminal SIGTERM":
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
				readThrough("jhon: update cancelled before completion")
				equal(t, support.Read(t, filepath.Join(e.home, piFile)), "owner pi settings\n")
			case "Roll back from Update", staleExecutable:
				readThrough("Roll back to " + active)
				write("\x1b[C\r")
				readThrough("Rollback ready: " + active)
				got, _ := os.Readlink(current)
				equal(t, got, prior)
				write("\r")
			case "irreversible core settlement failure":
				// Replace the release directory after staging, so terminal
				// settlement cannot discard the retained core/shell backups.
				if err := os.Rename(selected, filepath.Join(root, "displaced")); err != nil {
					t.Fatal(err)
				}
				recoveryRelease(t, selected, "0.2.0", nextCommit)
				write("\r")
				readThrough("the previous core activation was not restored; tool links were kept: activation recovery incomplete:")
			default:
				write("\r")
				readThrough("updated jhon 0.1.0 -> 0.2.0")
				readThrough("installed jhon-studio 0.1.0")
			}
			err = cmd.Wait()
			equal(t, lookups.Load(), 1)
			if end == "terminal SIGTERM" || end == "irreversible core settlement failure" {
				if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 {
					t.Fatalf("exit = %v; want exit 1", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			got, _ = os.Readlink(current)
			if end == "Done" || end == "irreversible core settlement failure" {
				equal(t, got, selected)
				want := filepath.Join(e.home, ".local/share/jhon-studio/0.1.0/bin/jhon-studio")
				linked, _ := os.Readlink(tool)
				equal(t, linked, want)
			} else {
				equal(t, got, prior)
				equal(t, support.Read(t, filepath.Join(e.home, ".claude/CLAUDE.md")), ownerMD)
				equal(t, support.Read(t, filepath.Join(e.home, legacyFile)), oldRecord)
				if end == staleExecutable {
					equal(t, support.Read(t, filepath.Join(e.home, dashboard)), record)
				}
				for _, path := range []string{selected, tool, filepath.Join(e.home, modernFile)} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Errorf("recovery left %s (%v)", path, err)
					}
				}
			}
		})
	}
}

func updatePTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("PTY unavailable: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	id, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", id), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: 100, Row: 24}); err != nil {
		t.Fatal(err)
	}
	return master, slave
}
