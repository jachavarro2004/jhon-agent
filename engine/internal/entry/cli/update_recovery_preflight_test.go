package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

func TestRollbackInstallationLockFollowsPreflight(t *testing.T) {
	for _, scenario := range []string{"no target", "preflight failure", "parallel preflight", "edited settings"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			setDashboardTestEnv(t, home)
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("PATH", filepath.Join(home, "bin"))
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("JHON_IN_SANDBOX", "")
			t.Setenv(rollbackChild, "1")
			t.Setenv("ROLLBACK_VERSION", "0.2.0")
			t.Setenv("NO_COLOR", "1")
			const choices = "schema = 1\n[runtimes]\nclaude_code = false\npi = false\n"
			firstSettings, secondSettings := filepath.Join(home, "one.toml"), filepath.Join(home, "two.toml")
			syncPut(t, firstSettings, choices)
			syncPut(t, secondSettings, choices)
			share := filepath.Join(home, ".local", "share", "jhon")
			active, kept := filepath.Join(share, "releases", strings.Repeat("b", 40)), filepath.Join(share, "releases", strings.Repeat("a", 40))
			current, lock := filepath.Join(share, "current"), filepath.Join(share, ".jhon-rollback.lock")
			projection := filepath.Join(home, "projections")
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			modern := filepath.Join(home, "state", "jhon", "install.json")
			source := filepath.Join(home, "recorded-source")
			syncPut(t, filepath.Join(source, release.SourceMarker), "fixture\n")
			record := fmt.Sprintf(`{"installed_at":"2026-09-25T01:19:40.000Z","commit":"old","source":%q}`, source)
			syncPut(t, legacy, record)
			for dir, version := range map[string]string{active: "0.2.0", kept: "0.1.0"} {
				if dir == kept && scenario == "no target" {
					continue
				}
				bin := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(bin), 0o700))
				must(t, os.WriteFile(bin, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
render-engine:--preflight)
    [ "$4" = "$HOME/recorded-source" ] || { echo 'wrong source' >&2; exit 43; }
    if [ "$JHON_IN_SANDBOX" != 1 ]; then
        /bin/mkdir -p "$XDG_STATE_HOME/jhon"
        /bin/cp "$HOME/.cache/jhon/install.json" "$XDG_STATE_HOME/jhon/install.json"
    fi
    case "$ROLLBACK_PHASE" in
    fail) echo synthetic-refusal >&2; exit 31;;
    first|second)
        echo entered > "$HOME/entered-$ROLLBACK_PHASE"
        while [ ! -f "$HOME/proceed-$ROLLBACK_PHASE" ]; do /bin/sleep .02; done;;
    esac
    echo ready;;
render-engine:--install) echo projected >> "$HOME/projections";;
*) exit 43;;
esac
`, version, filepath.Base(dir)), 0o700))
			}
			must(t, os.Symlink(active, current))
			exe, err := os.Executable()
			must(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			type rollbackRun struct {
				cmd      *exec.Cmd
				out, err bytes.Buffer
			}
			start := func(phase, path string) *rollbackRun {
				r := &rollbackRun{cmd: exec.CommandContext(ctx, exe, "-test.run=^TestRollbackSubprocess$", "--", "update", "--rollback")}
				r.cmd.Dir = home
				r.cmd.Env = append(os.Environ(), "ROLLBACK_OWNER_SETTINGS="+path, "ROLLBACK_PHASE="+phase)
				r.cmd.Stdout, r.cmd.Stderr = &r.out, &r.err
				must(t, r.cmd.Start())
				t.Cleanup(func() {
					if r.cmd.ProcessState == nil {
						_ = r.cmd.Process.Kill()
						_ = r.cmd.Wait()
					}
				})
				return r
			}
			allow := func(phase string) { syncPut(t, filepath.Join(home, "proceed-"+phase), "yes") }
			entered := func(phase string, r *rollbackRun) {
				t.Cleanup(func() { allow(phase) }) // release a renderer even if the test fails
				for !release.Exists(filepath.Join(home, "entered-"+phase)) {
					select {
					case <-ctx.Done():
						allow(phase)
						_ = r.cmd.Wait()
						t.Fatalf("%s did not reach preflight: stdout=%q stderr=%q", phase, r.out.String(), r.err.String())
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			check := func(r *rollbackRun, code int, stdout, stderr string) {
				t.Helper()
				err := r.cmd.Wait()
				if r.cmd.ProcessState == nil || r.cmd.ProcessState.ExitCode() != code || r.out.String() != stdout || r.err.String() != stderr {
					t.Errorf("rollback = (%v, %q, %q), want (%d, %q, %q)", err, r.out.String(), r.err.String(), code, stdout, stderr)
				}
			}
			checkCurrent := func(want string) {
				t.Helper()
				if got, err := os.Readlink(current); err != nil || got != want {
					t.Errorf("current = %q (%v), want %q", got, err, want)
				}
			}
			unchanged := func() {
				checkCurrent(active)
				for _, path := range []string{lock, modern, projection} {
					syncAbsent(t, path)
				}
			}
			wantFirst := choices
			switch scenario {
			case "no target":
				check(start("", firstSettings), 1, "", "jhon: no release older than jhon 0.2.0 is kept; nothing was changed\n")
				unchanged()
			case "preflight failure":
				check(start("fail", firstSettings), 1, "rolling back jhon 0.2.0 -> 0.1.0\nrelease "+release.Tilde(kept)+":\n", "synthetic-refusal\njhon: release "+filepath.Base(kept)+" failed the preflight; nothing was activated\n")
				unchanged()
			case "parallel preflight", "edited settings":
				first := start("first", firstSettings)
				entered("first", first)
				unchanged()
				if scenario == "parallel preflight" {
					second := start("second", secondSettings)
					entered("second", second)
					unchanged()
					allow("second")
					want := "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(kept) +
						":\n  ready\n  ok    current -> " + release.Tilde(kept) +
						"\n\nsessions:\n  installed old at 2026-09-25T01:19:40.000Z\n  source: transcripts\n" +
						"  note: `claude agents --json` is unavailable (claude: command not found); reading transcripts only: a session counts as active when its transcript recorded activity within the last 12h\n" +
						"  no stale orchestrator session\n\nactivated jhon 0.1.0 from releases/aaaaaaa\nrolled back to jhon 0.1.0\n"
					check(second, 0, want, "")
					before, err := os.Stat(lock)
					must(t, err)
					allow("first")
					check(first, 1, "", "jhon: the active release changed while preparing rollback; retry\n")
					checkCurrent(kept)
					syncContents(t, projection, "projected\n")
					after, err := os.Stat(lock)
					must(t, err)
					if !os.SameFile(before, after) {
						t.Error("the refused rollback replaced the installation lock")
					}
				} else {
					wantFirst += "[components]\ndashboard = false\n"
					syncPut(t, firstSettings, wantFirst)
					allow("first")
					check(first, 1, "", "jhon: the settings file changed while preparing rollback; retry\n")
					checkCurrent(active)
					syncAbsent(t, modern)
					syncAbsent(t, projection)
				}
			}
			syncContents(t, firstSettings, wantFirst)
			syncContents(t, secondSettings, choices)
			syncContents(t, legacy, record)
		})
	}
}
