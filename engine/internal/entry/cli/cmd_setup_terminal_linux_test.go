package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
)

func TestSetupProjectionTerminal(t *testing.T) {
	if mode := os.Getenv("SETUP_TERMINAL_CHILD"); mode != "" {
		// The CLI package's TestMain replaces these on every process start.
		// Point the child at the same synthetic settings and state as the PTY driver.
		home := os.Getenv("HOME")
		t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
		t.Setenv("JHON_SETTINGS", filepath.Join(home, "config", "jhon", "settings.toml"))
		version.Version = "0.3.0"
		var code int
		var err error
		if mode != "setup" {
			code, err = runUpdate(nil)
		} else {
			code, err = runSetup(nil)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
	if testing.Short() {
		t.Skip("opens a real pseudo-terminal")
	}
	for _, tc := range []struct {
		name, mode string
		retry      bool
	}{
		{name: "setup interrupted", mode: "setup"},
		{name: "setup retry", mode: "setup", retry: true},
		{name: "Change setup interrupted", mode: "Change setup"},
		{name: "Change setup retry", mode: "Change setup", retry: true},
		{name: "update only", mode: "update only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := syncHome(t)
			// An explicit CLI exit bypasses the child's TestMain cleanup. Keep
			// TestMain's scratch in a separate system-temp directory we own.
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("SETUP_TERMINAL_CHILD", tc.mode)
			t.Setenv("SETUP_TERMINAL_RETRY", fmt.Sprint(tc.retry))
			t.Setenv("TERM", "xterm-256color")
			srv := httptest.NewServer(http.NotFoundHandler())
			defer srv.Close()
			t.Setenv("JHON_RELEASES_URL", srv.URL+"/releases/latest")
			t.Setenv("JHON_TOOL_RELEASES_URL", srv.URL)
			for _, name := range []string{"git", "claude", "engram", "codegraph"} {
				name := filepath.Join(home, "bin", name)
				syncPut(t, name, "#!/bin/sh\nexit 0\n")
				must(t, os.Chmod(name, 0o700))
			}
			const prior = "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n\n[integrations]\ntelemetry = false\n"
			syncPut(t, settings.Path(), prior)
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			source := filepath.Join(home, "source")
			syncPut(t, filepath.Join(source, release.SourceMarker), "synthetic\n")
			legacyText := fmt.Sprintf(`{"installed_at":"2026-01-02T00:00:00.000Z","commit":"prior","source":%q}`+"\n", source)
			syncPut(t, legacy, legacyText)
			projection := filepath.Join(home, ".claude/settings.json")
			syncPut(t, projection, "{}\n")
			current := filepath.Join(home, ".local/share/jhon/current")
			commit := strings.Repeat("a", 40)
			target := filepath.Join("releases", commit)
			binary := filepath.Join(filepath.Dir(current), target, release.Binary)
			syncPut(t, binary, `#!/bin/sh
if [ "$1 $2" = 'version --json' ]; then
    printf '%s\n' '{"version":"0.4.0","commit":"`+commit+`"}'
    exit 0
fi
[ "$1 $2 $3" = 'render-engine --install --source' ] && [ "$4" = "$HOME/source" ] || exit 90
printf '{"changed":true}\n' > "$HOME/.claude/settings.json"
printf x >> "$HOME/installs"
if [ "$SETUP_TERMINAL_RETRY" = true ]; then
    if [ ! -f "$HOME/retry" ]; then
        : > "$HOME/retry"
        printf 'first synthetic install\n'
        exit 1
    fi
else
    i=0
    while [ "$i" -lt 250 ]; do
        [ ! -f "$HOME/gate" ] || exit 0
        /bin/sleep .02
        i=$((i+1))
    done
    exit 91
fi
`)
			must(t, os.Chmod(binary, 0o700))
			must(t, os.Symlink(target, current))

			master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
			if err != nil {
				t.Skipf("no pseudo-terminal: %v", err)
			}
			defer master.Close()
			must(t, unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0))
			pt, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
			must(t, err)
			slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", pt), os.O_RDWR|unix.O_NOCTTY, 0)
			must(t, err)
			defer slave.Close()
			must(t, unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 120}))
			executable, err := os.Executable()
			must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestSetupProjectionTerminal$")
			var stderr bytes.Buffer
			cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, &stderr
			must(t, cmd.Start())
			must(t, slave.Close()) // The master must see the child's terminal close.
			defer func() {
				cancel()
				if cmd.ProcessState == nil {
					_ = cmd.Wait()
				}
			}()
			deadline, _ := ctx.Deadline()
			must(t, master.SetReadDeadline(deadline))
			var stdout strings.Builder
			wait := func(want string) {
				t.Helper()
				var screen strings.Builder
				for !strings.Contains(screen.String(), want) {
					buf := make([]byte, 4096)
					n, err := master.Read(buf)
					screen.Write(buf[:n])
					stdout.Write(buf[:n])
					if err != nil {
						t.Fatalf("waiting for %q: %v\n%s", want, err, screen.String())
					}
				}
			}
			send := func(keys string) { _, err := master.WriteString(keys); must(t, err) }
			enter := func() { send("\r") }
			if tc.mode != "setup" {
				wait("Jhon 0.4.0 is installed; nothing changed.")
			}
			wantCode, wantErr, attempts := 0, "", "xx"
			if tc.mode == "update only" {
				send("q")
				var buf [4096]byte
				for {
					n, err := master.Read(buf[:])
					stdout.Write(buf[:n])
					if errors.Is(err, syscall.EIO) { // Linux PTY after the last slave closes.
						break
					}
					must(t, err)
				}
			} else {
				if tc.mode == "Change setup" {
					enter()
				}
				wait("Welcome to Jhon")
				syncAbsent(t, session.InstallPath(home))
				for _, screen := range []string{"Where will you work from?", "Required for now"} {
					enter()
					wait(screen)
				}
				send(" ") // Choose telemetry on instead of the saved off value.
				for _, screen := range []string{"all found", "Ready to install"} {
					enter()
					wait(screen)
				}
				enter()
			}
			switch {
			case tc.mode == "update only":
				attempts = ""
			case tc.retry:
				wait("Retry")
				syncContents(t, settings.Path(), prior)
				syncContents(t, projection, "{}\n")
				syncAbsent(t, session.InstallPath(home))
				enter()
				wait(" is installed")
				enter()
			default:
				for !release.Exists(filepath.Join(home, "installs")) && ctx.Err() == nil {
					time.Sleep(5 * time.Millisecond)
				}
				must(t, ctx.Err())
				must(t, cmd.Process.Signal(syscall.SIGTERM))
				wait("\x1b[?1049l") // Go on only after the terminal has exited.
				syncPut(t, filepath.Join(home, "gate"), "")
				wantCode, wantErr, attempts = 1, "\x1b[31mjhon:\x1b[0m setup stopped: cancelled after an install step; the steps after it did not run\n", "x"
			}
			_ = cmd.Wait()
			if tc.mode == "update only" && os.Getenv("SETUP_TERMINAL_COMPARE") == "1" {
				t.Logf("update-only transcript: exit=%d stdout=%q stderr=%q", cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
			}
			if cmd.ProcessState.ExitCode() != wantCode || stderr.String() != wantErr {
				t.Errorf("exit %d, stderr %q; want %d, %q", cmd.ProcessState.ExitCode(), stderr.String(), wantCode, wantErr)
			}
			if tc.retry {
				syncContents(t, projection, "{\"changed\":true}\n")
				modern, err := os.ReadFile(session.InstallPath(home))
				must(t, err)
				var got, want map[string]string
				must(t, json.Unmarshal(modern, &got))
				must(t, json.Unmarshal([]byte(legacyText), &want))
				if !maps.Equal(got, want) {
					t.Errorf("successful migration changed the record: got %v, want %v", got, want)
				}
				committed, err := os.ReadFile(settings.Path())
				must(t, err)
				for _, choice := range []string{"claude_code = true", "pi = false", "telemetry = true"} {
					if !bytes.Contains(committed, []byte(choice)) {
						t.Errorf("successful retry did not commit %q: %s", choice, committed)
					}
				}
			} else {
				syncContents(t, settings.Path(), prior)
				syncContents(t, projection, "{}\n")
				syncAbsent(t, session.InstallPath(home))
			}
			if attempts == "" {
				syncAbsent(t, filepath.Join(home, "installs"))
			} else {
				syncContents(t, filepath.Join(home, "installs"), attempts)
			}
			syncContents(t, legacy, legacyText)
			if got, err := os.Readlink(current); err != nil || got != target {
				t.Errorf("current = %q, %v", got, err)
			}
		})
	}
}
