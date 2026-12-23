package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
)

const rollbackChild = "JHON_TEST_ROLLBACK_CHILD"

// TestRollbackSubprocess runs real command dispatch in a fresh process,
// including for a retained binary's version command. Only the renderer
// and Engram are fixtures.
func TestRollbackSubprocess(t *testing.T) {
	if os.Getenv(rollbackChild) == "" {
		return
	}
	t.Setenv("JHON_SETTINGS", os.Getenv("ROLLBACK_OWNER_SETTINGS"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(os.Getenv("HOME"), "state"))
	version.Version, version.Commit = os.Getenv("ROLLBACK_VERSION"), os.Getenv("ROLLBACK_COMMIT")
	i := slices.Index(os.Args, "--")
	if i < 0 {
		t.Fatal("no CLI arguments")
	}
	code, err := Run(os.Args[i+1:])
	if err != nil {
		SayError(err)
	}
	os.Exit(code)
}

func TestRollbackSubprocessGuards(t *testing.T) {
	for _, name := range []string{"queue", "late writer", "terminated rollback", "null settings", "special settings file"} {
		t.Run(name, func(t *testing.T) {
			const choices = "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n"
			const key = "components.dashboard"
			const refusal = "jhon: cannot roll back to jhon 0.1.0: it does not recognize components.dashboard; the current installation was not changed\n"
			const busy = "jhon settings: settings are busy with another change or rollback; retry\n"
			settingsText := choices
			modern := name == "late writer"
			if name == "queue" || modern {
				settingsText += "[components]\ndashboard = false\n"
			}
			home := toolHome(t, settingsText, "0.2.0", "")
			setDashboardTestEnv(t, home)
			t.Setenv("TMPDIR", t.TempDir()) // owns the CLI child's TestMain scratch after os.Exit
			t.Setenv(rollbackChild, "1")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("ROLLBACK_VERSION", "0.2.0")
			t.Setenv("ROLLBACK_OWNER_SETTINGS", filepath.Join(home, "settings.toml"))
			if name == "null settings" {
				t.Setenv("ROLLBACK_OWNER_SETTINGS", os.DevNull)
			} else if name == "special settings file" {
				fifo := filepath.Join(home, "settings.pipe")
				must(t, syscall.Mkfifo(fifo, 0o600))
				t.Setenv("ROLLBACK_OWNER_SETTINGS", fifo)
			}
			repo := filepath.Join(home, "repo")
			if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v: %s", err, b)
			}
			var queued string
			var record []byte
			var recordInfo os.FileInfo
			if name == "queue" {
				queued = filepath.Join(repo, ".git", "jhon", "engram-queue", "20261123T120000.000000000Z-c1.json")
				record = fmt.Appendf(nil, "{\"title\":\"ldd state: c1\",\"topic\":\"ldd-state/c1\",\"content\":\"**What**: the LDD state of change c1, a synthetic record\",\"project\":%q}", repo)
				must(t, os.MkdirAll(filepath.Dir(queued), 0o700))
				must(t, os.WriteFile(queued, record, 0o600))
				var err error
				recordInfo, err = os.Stat(queued)
				must(t, err)
				engram := filepath.Join(home, "engram")
				must(t, os.WriteFile(engram, []byte("#!/bin/sh\necho saved >> \"$HOME/engram.calls\"\n"), 0o700))
				t.Setenv("JHON_ENGRAM", engram)
			}
			exe, err := os.Executable()
			must(t, err)
			t.Setenv("ROLLBACK_EXE", exe)
			paused := name == "late writer" || name == "terminated rollback"
			t.Setenv("ROLLBACK_PAUSE", fmt.Sprint(paused))
			t.Setenv("ROLLBACK_SUPPORTS_DASHBOARD", fmt.Sprint(modern))
			share := filepath.Join(home, ".local/share/jhon")
			previous := filepath.Join(share, "releases", strings.Repeat("a", 40))
			active := filepath.Join(share, "releases", strings.Repeat("b", 40))
			current := filepath.Join(share, "current")
			for dir, ver := range map[string]string{previous: "0.1.0", active: "0.2.0"} {
				bin := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(bin), 0o755))
				must(t, os.WriteFile(bin, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json)
    ROLLBACK_VERSION=%q ROLLBACK_COMMIT=%q exec "$ROLLBACK_EXE" -test.run='^TestRollbackSubprocess$' -- "$@";;
settings:get)
    if [ "$ROLLBACK_SUPPORTS_DASHBOARD" = true ]; then echo true; exit 0; fi
    echo 'jhon settings: components.dashboard: unknown key (jhon settings list shows every key)' >&2
    exit 2;;
render-engine:--preflight)
    if [ "$ROLLBACK_PAUSE" = true ]; then
        echo ready > "$HOME/preflight"
        n=0
        while [ ! -f "$HOME/proceed" ]; do
            sleep 0.02
            n=$((n+1))
            [ "$n" -lt 400 ] || exit 42
        done
    fi
    echo ready;;
render-engine:--install)
    # Model the retained renderer: after rejecting the unknown option it
    # falls back to detected Pi even though the owner set runtimes.pi=false.
    if [ "$ROLLBACK_SUPPORTS_DASHBOARD" != true ] && grep -q 'dashboard[[:space:]]*=' "$JHON_SETTINGS"; then
        echo projected > "$HOME/pi-projected"
    fi;;
*) exit 43;;
esac
`, ver, filepath.Base(dir)), 0o755))
			}
			must(t, os.Symlink(active, current))
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			child := func(args ...string) *exec.Cmd {
				cmd := exec.CommandContext(ctx, exe, append([]string{"-test.run=^TestRollbackSubprocess$", "--"}, args...)...)
				cmd.Dir = repo
				return cmd
			}
			rollback := child("update", "--rollback")
			var stdout, stderr bytes.Buffer
			rollback.Stdout, rollback.Stderr = &stdout, &stderr
			beforeHome, err := filepath.Glob(filepath.Join(home, "*"))
			must(t, err)
			beforeHidden, err := filepath.Glob(filepath.Join(home, ".*"))
			must(t, err)
			must(t, rollback.Start())
			proceed := filepath.Join(home, "proceed")
			t.Cleanup(func() {
				if rollback.ProcessState == nil {
					_ = os.WriteFile(proceed, nil, 0o600)
					_ = rollback.Wait()
				}
			})
			otherHome := t.TempDir()
			alias := filepath.Join(otherHome, "settings-alias.toml")
			must(t, os.Symlink(filepath.Join(home, "settings.toml"), alias))
			writerFor := func(path string, args ...string) *exec.Cmd {
				cmd := child(append([]string{"settings"}, args...)...)
				cmd.Env = append(os.Environ(), "HOME="+otherHome, "ROLLBACK_OWNER_SETTINGS="+path)
				return cmd
			}
			if paused {
				for !release.Exists(filepath.Join(home, "preflight")) {
					select {
					case <-ctx.Done():
						t.Fatal("rollback never reached preflight")
					case <-time.After(10 * time.Millisecond):
					}
				}
				for _, writer := range []*exec.Cmd{
					writerFor(alias, "set", `'components'."dashboard"`, "false"),
					writerFor(filepath.Join(home, "settings.toml"), "set", "runtimes.pi", "true"),
					writerFor(alias, "migrate"),
				} {
					var w, e bytes.Buffer
					writer.Stdout, writer.Stderr = &w, &e
					err := writer.Run()
					if writer.ProcessState == nil || writer.ProcessState.ExitCode() != 1 || w.Len() != 0 || e.String() != busy {
						t.Errorf("concurrent %v = (%v, %q, %q), want (exit 1, empty stdout, %q)", writer.Args[3:], err, w.String(), e.String(), busy)
					}
				}
				if got, err := os.Readlink(alias); err != nil || got != filepath.Join(home, "settings.toml") {
					t.Errorf("rejected writer changed the alias: %q (%v)", got, err)
				}
				otherSettings := filepath.Join(home, "other.toml")
				b, err := writerFor(otherSettings, "set", "runtimes.pi", "false").CombinedOutput()
				if err != nil || string(b) != "runtimes.pi = false in "+otherSettings+"\n" {
					t.Errorf("unrelated settings writer = %q (%v)", b, err)
				}
				if name == "terminated rollback" {
					must(t, rollback.Process.Kill())
				}
				must(t, os.WriteFile(proceed, nil, 0o600))
			}
			err = rollback.Wait()
			wantCurrent := previous
			if name == "terminated rollback" {
				wantCurrent = active
				if err == nil || rollback.ProcessState.Success() || stderr.Len() != 0 {
					t.Errorf("terminated rollback = (%v, %q, %q)", err, stdout.String(), stderr.String())
				}
			} else if name == "special settings file" {
				wantCurrent = active
				want := "jhon: cannot read the settings file for rollback to jhon 0.1.0; the current installation was not changed\n"
				if rollback.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.String() != want {
					t.Errorf("special file rollback = (%v, %q, %q), want (exit 1, empty stdout, %q)", err, stdout.String(), stderr.String(), want)
				}
			} else if name == "queue" {
				wantCurrent = active
				if rollback.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.String() != refusal {
					t.Errorf("rollback = (%v, %q, %q)", err, stdout.String(), stderr.String())
				}
				got, readErr := os.ReadFile(queued)
				after, statErr := os.Stat(queued)
				if readErr != nil || !bytes.Equal(got, record) || statErr != nil || after.Mode() != recordInfo.Mode() || !after.ModTime().Equal(recordInfo.ModTime()) {
					t.Errorf("queue changed on refusal: %v / %v", readErr, statErr)
				}
				afterHome, err := filepath.Glob(filepath.Join(home, "*"))
				must(t, err)
				afterHidden, err := filepath.Glob(filepath.Join(home, ".*"))
				must(t, err)
				if !slices.Equal(beforeHome, afterHome) || !slices.Equal(beforeHidden, afterHidden) {
					t.Errorf("refusal changed the home directory: %v, %v; was %v, %v", afterHome, afterHidden, beforeHome, beforeHidden)
				}
			} else if err != nil || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), "rolled back to jhon 0.1.0\n") {
				t.Errorf("rollback = (%v, %q, %q)", err, stdout.String(), stderr.String())
			}
			if got, err := os.Readlink(current); err != nil || got != wantCurrent {
				t.Errorf("current = %q (%v), want %q", got, err, wantCurrent)
			}
			if got, err := os.ReadFile(filepath.Join(home, "settings.toml")); err != nil || string(got) != settingsText {
				t.Errorf("owner settings changed: %q (%v)", got, err)
			}
			if release.Exists(filepath.Join(home, "pi-projected")) {
				t.Error("legacy renderer projected Pi through fallback")
			}
			if paused {
				b, err := writerFor(alias, "set", key, "false").CombinedOutput()
				if err != nil || string(b) != key+" = false in ~/settings-alias.toml\n" {
					t.Errorf("settings after rollback = %q (%v)", b, err)
				}
			}
		})
	}
}

func TestCompatibleRollbacksCannotRace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("read-only settings directories require an unprivileged user")
	}
	for _, distinct := range []bool{false, true} {
		name, busy := "existing settings lock after chmod", "jhon: settings are busy with another change or rollback; retry\n"
		if distinct {
			name, busy = "different read-only settings without sidecars", "jhon: installation is busy with another rollback; retry\n"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setDashboardTestEnv(t, home)
			t.Setenv("PATH", filepath.Join(home, "bin"))
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv(rollbackChild, "1")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("ROLLBACK_VERSION", "0.2.0")
			const owner = "schema = 1\n[components]\ndashboard = true\n"
			makeSettings := func(dir string) string {
				dir = filepath.Join(home, dir)
				must(t, os.Mkdir(dir, 0o700))
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
				path := filepath.Join(dir, "settings.toml")
				must(t, os.WriteFile(path, []byte(owner), 0o600))
				return path
			}
			first := makeSettings("first")
			second := first
			if distinct {
				second = makeSettings("second")
				must(t, os.Chmod(filepath.Dir(first), 0o500))
				must(t, os.Chmod(filepath.Dir(second), 0o500))
			}
			share := filepath.Join(home, ".local/share/jhon")
			kept := filepath.Join(share, "releases", strings.Repeat("a", 40))
			active := filepath.Join(share, "releases", strings.Repeat("b", 40))
			current := filepath.Join(share, "current")
			for dir, ver := range map[string]string{kept: "0.1.0", active: "0.2.0"} {
				bin := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(bin), 0o700))
				must(t, os.WriteFile(bin, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get) echo true;;
render-engine:--preflight)
    if [ "$ROLLBACK_PAUSE" = true ] && [ "$ROLLBACK_DISTINCT" = false ]; then
        echo ready > "$HOME/preflight"
        while [ ! -f "$HOME/proceed" ]; do /bin/sleep .02; done
    fi;;
render-engine:--install)
    if [ "$ROLLBACK_PAUSE" = true ] && [ "$ROLLBACK_DISTINCT" = true ]; then
        echo ready > "$HOME/install"
        while [ ! -f "$HOME/proceed" ]; do /bin/sleep .02; done
    fi
    echo projected >> "$HOME/projections";;
*) exit 43;;
esac
`, ver, filepath.Base(dir)), 0o700))
			}
			must(t, os.Symlink(active, current))
			exe, err := os.Executable()
			must(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			child := func(path string, pause bool) *exec.Cmd {
				cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRollbackSubprocess$", "--", "update", "--rollback")
				cmd.Dir = home
				cmd.Env = append(os.Environ(), "ROLLBACK_OWNER_SETTINGS="+path, "ROLLBACK_PAUSE="+fmt.Sprint(pause), "ROLLBACK_DISTINCT="+fmt.Sprint(distinct))
				return cmd
			}
			holder := child(first, true)
			var w1, e1 bytes.Buffer
			holder.Stdout, holder.Stderr = &w1, &e1
			must(t, holder.Start())
			proceed := filepath.Join(home, "proceed")
			t.Cleanup(func() {
				if holder.ProcessState == nil {
					_ = os.WriteFile(proceed, nil, 0o600)
					_ = holder.Wait()
				}
			})
			phase, wantCurrent := "preflight", active
			if distinct {
				phase, wantCurrent = "install", kept
			}
			for !release.Exists(filepath.Join(home, phase)) {
				select {
				case <-ctx.Done():
					t.Fatalf("holder did not reach renderer %s", phase)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if !distinct {
				must(t, os.Chmod(filepath.Dir(first), 0o500))
			}
			contender := child(second, false)
			var w2, e2 bytes.Buffer
			contender.Stdout, contender.Stderr = &w2, &e2
			err = contender.Run()
			if contender.ProcessState == nil || contender.ProcessState.ExitCode() != 1 || w2.Len() != 0 || e2.String() != busy {
				t.Errorf("contender = (%v, %q, %q), want (exit 1, empty stdout, %q)", err, w2.String(), e2.String(), busy)
			}
			if p, err := os.Readlink(current); err != nil || p != wantCurrent {
				t.Errorf("contender changed current: %q (%v), want %q", p, err, wantCurrent)
			}
			syncAbsent(t, filepath.Join(home, "projections"))
			syncContents(t, first, owner)
			syncContents(t, second, owner)
			must(t, os.WriteFile(proceed, nil, 0o600))
			if err := holder.Wait(); err != nil || e1.Len() != 0 || !strings.HasSuffix(w1.String(), "rolled back to jhon 0.1.0\n") {
				t.Errorf("holder = (%v, %q, %q), want a successful rollback", err, w1.String(), e1.String())
			}
			syncContents(t, filepath.Join(home, "projections"), "projected\n")
		})
	}
}

func TestRollbackChecksDashboardCompatibility(t *testing.T) {
	const legacy = "cannot roll back to jhon 0.1.0: it does not recognize components.dashboard; the current installation was not changed"
	const unreadable = "cannot determine whether the settings file contains components.dashboard for jhon 0.1.0; the current installation was not changed"
	const unverified = "cannot verify that jhon 0.1.0 recognizes components.dashboard; the current installation was not changed"
	for _, tc := range []struct {
		name, extra, probe, refusal string
		interactive                 bool
	}{
		{"legacy true", "[components]\ndashboard = true\n", "legacy", legacy, false},
		{"legacy false", "\"components\".'dashboard' = false\n", "legacy", legacy, false},
		{"interactive legacy false", "[components]\ndashboard = false\n", "legacy", legacy, true},
		{"compatible false", "[components]\ndashboard = false\n", "modern", "", false},
		{"interactive compatible false", "[components]\ndashboard = false\n", "modern", "", true},
		{"compatible read-only directory", "[components]\ndashboard = true\n", "modern", "", false},
		{"compatible read-only directory absent switch", "", "modern", "", false},
		{"compatible hard link", "[components]\ndashboard = false\n", "modern", "", false},
		{"unverified hard link", "", "broken", "", false},
		{"absent", "# components.dashboard = false\n", "", "", false},
		{"unrelated invalid value", "[components]\ndashboard = false\n[shell.appearance]\nascii = 'invalid'\n", "legacy", legacy, false},
		{"invalid dashboard value", "[components]\ndashboard = 'off'\n", "legacy", legacy, false},
		{"malformed TOML", "[components]\ndashboard = false\n[broken\n", "legacy", unreadable, false},
		{"malformed components table", "[[components]]\ndashboard = false\n", "legacy", unreadable, false},
		{"compatible malformed TOML", "[broken\n", "modern", "", false},
		{"inconclusive probe", "[components]\ndashboard = false\n", "broken", unverified, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const choices = "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n[sandbox]\nmode = 'on'\n"
			text := choices + tc.extra
			if strings.HasPrefix(tc.extra, "\"components\"") {
				text = tc.extra + choices // a dotted key at the root of the document
			}
			home := toolHome(t, text, "0.2.0", "")
			fakeClaude(t)
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("JHON_IN_SANDBOX", "")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("FIXTURE_RENDERER", tc.probe)
			owner := filepath.Join(home, "settings.toml")
			hardlink := filepath.Join(home, "also-owner.toml")
			switch {
			case strings.HasPrefix(tc.name, "compatible read-only directory"):
				if os.Geteuid() == 0 {
					t.Skip("read-only settings directory case requires an unprivileged user")
				}
				dir := filepath.Join(home, "read-only")
				must(t, os.Mkdir(dir, 0o700))
				owner = filepath.Join(dir, "settings.toml")
				must(t, os.WriteFile(owner, []byte(text), 0o600))
				must(t, os.Chmod(dir, 0o500))
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			case strings.HasSuffix(tc.name, "hard link"):
				must(t, os.Link(owner, hardlink))
				if tc.name == "unverified hard link" {
					tc.refusal = "cannot lock settings " + owner + ": settings file has multiple hard links"
				}
			}
			t.Setenv("JHON_SETTINGS", owner)
			t.Setenv("FIXTURE_OWNER_SETTINGS", owner)
			legacyRecord := filepath.Join(home, session.LegacyInstallRecord)
			const record = `{"installed_at":"2026-09-25T01:19:40.000Z","commit":"old"}`
			must(t, os.MkdirAll(filepath.Dir(legacyRecord), 0o755))
			must(t, os.WriteFile(legacyRecord, []byte(record), 0o600))
			projection := filepath.Join(home, ".claude", "CLAUDE.md")
			must(t, os.MkdirAll(filepath.Dir(projection), 0o755))
			must(t, os.WriteFile(projection, []byte("prior\n"), 0o640))
			tool := update.Tool{Binary: "fixture"}
			place := seedTool(t, tool, home, "0.2.0", "0.1.0", "0.2.0")
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool { return []update.Tool{tool} }

			share := filepath.Join(home, ".local/share/jhon")
			var target, active string
			for i, ver := range []string{"0.1.0", "0.2.0"} {
				id := strings.Repeat(string("ab"[i]), 40)
				dir := filepath.Join(share, "releases", id)
				binary := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
				must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get)
    test "$3" = components.dashboard && test "$JHON_SETTINGS" = /dev/null || exit 9
    if [ -e "$XDG_STATE_HOME" ]; then echo migrated-before-probe >> "$HOME/calls"; fi
    echo probe >> "$HOME/calls"
    case "$FIXTURE_RENDERER" in
    modern) echo true;;
    legacy)
        echo 'jhon settings: components.dashboard: unknown key (jhon settings list shows every key)' >&2
        exit 2;;
    *) exit 7;;
    esac;;
render-engine:--preflight|render-engine:--install)
    echo "$2" >> "$HOME/calls"
    if [ "$FIXTURE_RENDERER" = legacy ] && grep -q 'dashboard.*=' "$JHON_SETTINGS"; then
        echo 'legacy renderer fell back to runtime detection'
        exit 0
    fi
    if [ "$FIXTURE_RENDERER" = legacy ] && [ "$JHON_SETTINGS" != "$FIXTURE_OWNER_SETTINGS" ]; then
        echo private-settings >> "$HOME/calls"
    else
        test "$JHON_SETTINGS" = "$FIXTURE_OWNER_SETTINGS" || exit 4
    fi
    grep -q 'pi[[:space:]]*=[[:space:]]*false' "$JHON_SETTINGS" || exit 5
    grep -q 'mode[[:space:]]*=' "$JHON_SETTINGS" || exit 6
    if [ "$2" = --preflight ]; then echo ready
    else echo 'skip: pi (runtimes.pi = false)'; echo projected > "$HOME/.claude/CLAUDE.md"; fi;;
dashboard:*) echo dashboard >> "$HOME/calls";;
*) exit 7;;
esac
`, ver, id), 0o755))
				if i == 0 {
					target = dir
				} else {
					active = dir
					must(t, os.Symlink(dir, filepath.Join(share, "current")))
				}
			}

			wantCurrent, wantProjection, wantTool := active, "prior\n", "0.2.0"
			wantCalls := ""
			if tc.probe != "" {
				wantCalls = "probe\n"
			}
			if tc.interactive {
				flushes := 0
				u := queuedTUIUpdater{&tuiUpdater{
					r: release.Roots{Share: share}, locate: release.Locate,
					flush: func() { flushes++ },
				}}
				if tc.refusal != "" {
					if err := u.Rollback("0.1.0"); err == nil || err.Error() != tc.refusal {
						t.Errorf("interactive rollback: %v, want %q", err, tc.refusal)
					}
					must(t, u.FinishUpdate(true))
					if flushes != 0 {
						t.Errorf("interactive refusal flushed Engram %d times", flushes)
					}
				} else {
					must(t, u.Rollback("0.1.0"))
					t.Cleanup(func() { _ = u.FinishUpdate(false) })
					if unlock, err := u.r.LockRollback(); unlock != nil || err == nil || err.Error() != "installation is busy with another rollback; retry" {
						if unlock != nil {
							unlock()
						}
						t.Errorf("provisional rollback installation lock: %v, want busy", err)
					}
					code, stdout, stderr, err := captureSync(t, func() (int, error) { return 0, u.FinishUpdate(true) })
					if code != 0 || err != nil || stderr != "" || stdout != "rolled back to jhon 0.1.0\nrolled back fixture 0.2.0 -> 0.1.0\n" || flushes != 1 {
						t.Errorf("accepted rollback: (%d, %q, %q, %v), queue flushes %d", code, stdout, stderr, err, flushes)
					}
					unlock, err := u.r.LockRollback()
					must(t, err)
					unlock()
					wantCurrent, wantProjection, wantTool = target, "projected\n", "0.1.0"
					wantCalls += "--preflight\n--install\n"
				}
			} else {
				code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
				wantCode, wantOut, wantErr := 1, "", "jhon: "+tc.refusal+"\n"
				if tc.refusal == "" {
					wantCode, wantErr = 0, ""
					wantOut = "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(target) +
						":\n  ready\n  ok    current -> " + release.Tilde(target) +
						"\nskip: pi (runtimes.pi = false)\n\nsessions:\n  installed old at 2026-09-25T01:19:40.000Z\n" +
						"  source: claude agents --json\n  no stale orchestrator session\n\n" +
						"activated jhon 0.1.0 from releases/aaaaaaa\nrolled back to jhon 0.1.0\n" +
						"rolled back fixture 0.2.0 -> 0.1.0\n"
					wantCurrent, wantProjection, wantTool = target, "projected\n", "0.1.0"
					wantCalls += "--preflight\n--install\n"
				}
				if code != wantCode || stdout != wantOut || stderr != wantErr {
					t.Errorf("rollback = (%d, %q, %q), want (%d, %q, %q)", code, stdout, stderr, wantCode, wantOut, wantErr)
				}
			}
			for path, want := range map[string]string{
				filepath.Join(share, "current"): wantCurrent,
				place.Link:                      filepath.Join(place.Dir, wantTool, "bin", tool.Binary),
			} {
				if got, err := os.Readlink(path); err != nil || got != want {
					t.Errorf("%s = %q (%v), want %q", path, got, err, want)
				}
			}
			for path, want := range map[string]string{
				legacyRecord:                 record,
				owner:                        text,
				projection:                   wantProjection,
				filepath.Join(home, "calls"): wantCalls,
			} {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Errorf("%s = %q (%v), want %q", path, got, err, want)
				}
			}
			if strings.HasSuffix(tc.name, "hard link") {
				a, err := os.Stat(owner)
				must(t, err)
				b, err := os.Stat(hardlink)
				must(t, err)
				if !os.SameFile(a, b) {
					t.Error("rollback broke the settings hard link")
				}
			}
			if strings.HasPrefix(tc.name, "compatible read-only directory") || tc.name == "compatible hard link" {
				locks, err := filepath.Glob(filepath.Join(filepath.Dir(owner), ".jhon-settings-*.lock"))
				must(t, err)
				if len(locks) != 0 {
					t.Errorf("read-only rollback created settings locks: %v", locks)
				}
			}
			if tc.refusal != "" {
				syncAbsent(t, filepath.Join(share, ".jhon-rollback.lock"))
			}
			if _, err := os.Stat(filepath.Join(home, "state")); tc.refusal != "" && !os.IsNotExist(err) {
				t.Errorf("refused rollback touched the install state: %v", err)
			} else if tc.refusal == "" && err != nil {
				t.Errorf("ordinary rollback did not migrate install state: %v", err)
			}
		})
	}
}

func TestRollbackNonRegularSettingsSource(t *testing.T) {
	const refusal = "cannot read the settings file for rollback to jhon 0.1.0; the current installation was not changed"
	for _, tc := range []struct {
		name, source, refusal string
		interactive           bool
	}{
		{"null device", os.DevNull, "", false},
		{"interactive null device", os.DevNull, "", true},
		{"directory", t.TempDir(), refusal, false},
		{"interactive directory", t.TempDir(), refusal, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := toolHome(t, "", "0.2.0", "")
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("JHON_IN_SANDBOX", "")
			t.Setenv("JHON_SETTINGS", tc.source)
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool { return nil }
			share := filepath.Join(home, ".local/share/jhon")
			dirs := map[string]string{}
			for ver, c := range map[string]string{"0.1.0": "a", "0.2.0": "b"} {
				id := strings.Repeat(c, 40)
				dirs[ver] = filepath.Join(share, "releases", id)
				binary := filepath.Join(dirs[ver], release.Binary)
				must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
				must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get) echo true;;
render-engine:*) test "$JHON_SETTINGS" = /dev/null || exit 4; echo ready;;
esac
`, ver, id), 0o755))
			}
			current := filepath.Join(share, "current")
			must(t, os.Symlink(dirs["0.2.0"], current))

			if tc.interactive {
				u := &tuiUpdater{r: release.Roots{Share: share}, locate: release.Locate}
				got := ""
				if err := u.Rollback("0.1.0"); err != nil {
					got = err.Error()
				}
				if got != tc.refusal {
					t.Errorf("interactive rollback = %q, want %q", got, tc.refusal)
				}
				must(t, u.FinishUpdate(true))
			} else {
				code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
				if tc.refusal != "" {
					if code != 1 || stdout != "" || stderr != "jhon: "+tc.refusal+"\n" {
						t.Errorf("rollback = (%d, %q, %q), want refusal %q", code, stdout, stderr, tc.refusal)
					}
				} else if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\nrolled back to jhon 0.1.0\n") {
					t.Errorf("rollback = (%d, %q, %q), want success", code, stdout, stderr)
				}
			}
			want := dirs["0.1.0"]
			if tc.refusal != "" {
				want = dirs["0.2.0"]
			}
			if got, err := os.Readlink(current); err != nil || got != want {
				t.Errorf("current = %q (%v), want %q", got, err, want)
			}
		})
	}
}

func TestInteractiveRollbackRecoversWhenToolRefuses(t *testing.T) {
	home := toolHome(t, "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n", "0.2.0", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local/state"))
	share := filepath.Join(home, ".local/share/jhon")
	const before = "releases/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	current := filepath.Join(share, "current")
	md := filepath.Join(home, ".claude/CLAUDE.md")
	const text = "owner content\n<!-- jhon:start -->\nprior\n<!-- jhon:end -->\n"
	must(t, os.MkdirAll(filepath.Dir(md), 0o755))
	must(t, os.WriteFile(md, []byte(text), 0o640))
	for _, ver := range []string{"0.1.0", "0.2.0"} {
		commit := strings.Repeat(map[string]string{"0.1.0": "a", "0.2.0": "b"}[ver], 40)
		binary := filepath.Join(share, "releases", commit, release.Binary)
		must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
		must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
render-engine:--preflight) echo ready;;
render-engine:--install) echo incoming > "$HOME/.claude/CLAUDE.md";;
esac
`, ver, commit), 0o755))
	}
	must(t, os.Symlink(before, current))
	first, last := update.Tool{Binary: "first"}, update.Tool{Binary: "last"}
	const prior = "../share/first/0.2.0/bin/first"
	p := seedTool(t, first, home, prior, "0.1.0", "0.2.0")
	q := seedTool(t, last, home, "0.2.0", "0.1.0", "0.2.0")
	must(t, os.WriteFile(filepath.Join(q.Dir, "0.1.0", "extra"), []byte("unverified"), 0o644))
	saved := updateToolList
	t.Cleanup(func() { updateToolList = saved })
	updateToolList = func() []update.Tool { return []update.Tool{first, last} }
	u := &tuiUpdater{r: release.Roots{Share: share}}
	const want = "last: ~/.local/share/last/0.1.0 is not the last 0.1.0 jhon installed (its files differ, or jhon did not install it); nothing was changed"
	if err := u.Rollback("0.1.0"); err == nil || err.Error() != want {
		t.Errorf("rollback error = %v; want %s", err, want)
	}
	assertRestored := func(t *testing.T) {
		t.Helper()
		for path, want := range map[string]string{current: before, p.Link: prior, q.Link: filepath.Join(q.Dir, "0.2.0/bin/last")} {
			if got, err := os.Readlink(path); err != nil || got != want {
				t.Errorf("%s = %q (%v); want %s", path, got, err, want)
			}
		}
		if got, err := os.ReadFile(md); err != nil || string(got) != text {
			t.Errorf("generated projection = %q (%v); want %q", got, err, text)
		}
		if entries, err := os.ReadDir(filepath.Dir(p.Link)); err != nil || len(entries) != 2 {
			t.Errorf("tool receipt residue: %v (%v)", entries, err)
		}
	}
	assertRestored(t)
	must(t, os.Rename(filepath.Join(q.Dir, "0.1.0", "extra"), filepath.Join(home, "retained-extra")))
	must(t, u.Rollback("0.1.0"))
	if got, err := os.Readlink(p.Link); err != nil || got != filepath.Join(p.Dir, "0.1.0/bin/first") {
		t.Errorf("retry did not stage the requested rollback: %q (%v)", got, err)
	}
	must(t, u.FinishUpdate(false))
	assertRestored(t)
}

// A rollback refused because no older release is kept says nothing was
// changed, so the Engram queue must still be there and Engram is not called.
func TestRollbackWithoutTargetKeepsQueue(t *testing.T) {
	home := toolHome(t, "schema = 1\n", "0.2.0", "")
	setDashboardTestEnv(t, home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv(rollbackChild, "1")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("ROLLBACK_VERSION", "0.2.0")
	t.Setenv("ROLLBACK_OWNER_SETTINGS", filepath.Join(home, "settings.toml"))
	repo := filepath.Join(home, "repo")
	if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, b)
	}
	queued := filepath.Join(repo, ".git", "jhon", "engram-queue", "20261123T120000.000000000Z-c1.json")
	record := fmt.Sprintf(`{"title":"ldd state: c1","topic":"ldd-state/c1","content":"**What**: the LDD state of change c1, a synthetic record","project":%q}`, repo)
	syncPut(t, queued, record)
	engram := filepath.Join(home, "engram")
	syncPut(t, engram, "#!/bin/sh\necho saved >> \"$HOME/engram.calls\"\n")
	must(t, os.Chmod(engram, 0o700))
	t.Setenv("JHON_ENGRAM", engram)
	active := filepath.Join(home, ".local/share/jhon/releases", strings.Repeat("b", 40))
	bin := filepath.Join(active, release.Binary)
	syncPut(t, bin, fmt.Sprintf("#!/bin/sh\necho '{\"version\":\"0.2.0\",\"commit\":%q}'\n", filepath.Base(active)))
	must(t, os.Chmod(bin, 0o700))
	must(t, os.Symlink(active, filepath.Join(home, ".local/share/jhon/current")))
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.Command(exe, "-test.run=^TestRollbackSubprocess$", "--", "update", "--rollback")
	cmd.Dir = repo
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	_ = cmd.Run()
	if want := "jhon: no release older than jhon 0.2.0 is kept; nothing was changed\n"; cmd.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.String() != want {
		t.Errorf("rollback = (%d, %q, %q), want (1, empty, %q)", cmd.ProcessState.ExitCode(), stdout.String(), stderr.String(), want)
	}
	syncContents(t, queued, record)
	syncAbsent(t, filepath.Join(home, "engram.calls"))
}

// PRESERVE: a rollback with no older jhon that does roll a tool back still
// delivers the queued Engram records, once.
func TestRollbackThatRollsAToolBackStillFlushesTheQueue(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.2.0", "0.1.0", "0.2.0")
	repo := filepath.Join(home, "repo")
	if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, b)
	}
	queued := filepath.Join(repo, ".git", "jhon", "engram-queue", "20261123T120000.000000000Z-c1.json")
	syncPut(t, queued, fmt.Sprintf(`{"title":"ldd state: c1","topic":"ldd-state/c1","content":"**What**: the LDD state of change c1, a synthetic record","project":%q}`, repo))
	engram := filepath.Join(home, "engram")
	syncPut(t, engram, "#!/bin/sh\necho saved >> \"$HOME/engram.calls\"\n")
	must(t, os.Chmod(engram, 0o700))
	t.Setenv("JHON_ENGRAM", engram)
	t.Chdir(repo)
	code, out, errOut := captureAll(t, []string{"update", "--rollback"})
	want := "no release older than jhon 0.5.0 is kept; jhon stays at 0.5.0\nrolled back jhon-studio 0.2.0 -> 0.1.0\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("rollback = (%d, %q, %q), want (0, %q, empty)", code, out, errOut, want)
	}
	syncAbsent(t, queued)
	syncContents(t, filepath.Join(home, "engram.calls"), "saved\n")
}

// queuedRecord queues one Engram record in home/repo, makes that repository
// the working directory, and installs an Engram that notes each call.
func queuedRecord(t *testing.T, home string) (queued, calls string) {
	t.Helper()
	repo := filepath.Join(home, "repo")
	if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, b)
	}
	queued = filepath.Join(repo, ".git", "jhon", "engram-queue", "20261123T120000.000000000Z-c1.json")
	syncPut(t, queued, fmt.Sprintf(`{"title":"ldd state: c1","topic":"ldd-state/c1","content":"**What**: the LDD state of change c1, a synthetic record","project":%q}`, repo))
	engram := filepath.Join(home, "engram")
	calls = filepath.Join(home, "engram.calls")
	syncPut(t, engram, "#!/bin/sh\necho saved >> \"$HOME/engram.calls\"\n")
	must(t, os.Chmod(engram, 0o700))
	t.Setenv("JHON_ENGRAM", engram)
	t.Chdir(repo)
	return queued, calls
}

// A tool whose older version cannot be linked again is refused and nothing
// is changed, so the queue stays as it was.
func TestRollbackThatRefusesItsToolKeepsTheQueue(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.2.0", "0.1.0", "0.2.0")
	link := filepath.Join(home, ".local/bin/jhon-studio")
	must(t, os.WriteFile(filepath.Join(home, ".local/share/jhon-studio/0.1.0/extra"), []byte("edited"), 0o644))
	queued, calls := queuedRecord(t, home)
	before, err := os.Readlink(link)
	must(t, err)
	code, _, errOut := captureAll(t, []string{"update", "--rollback"})
	if code != 1 || !strings.HasSuffix(errOut, "nothing was changed\n") {
		t.Errorf("rollback = (%d, %q), want exit 1 saying nothing was changed", code, errOut)
	}
	if after, err := os.Readlink(link); err != nil || after != before {
		t.Errorf("the tool link moved: %q (%v), want %q", after, err, before)
	}
	if _, err := os.Lstat(queued); err != nil {
		t.Errorf("the queued record is gone: %v", err)
	}
	syncAbsent(t, calls)
}

// PRESERVE: a rollback to a kept older release delivers the queue once.
func TestRetainedRollbackFlushesTheQueueOnce(t *testing.T) {
	home := toolHome(t, "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n", "0.2.0", "")
	setDashboardTestEnv(t, home)
	t.Setenv("PATH", "/usr/bin:/bin")
	share := filepath.Join(home, ".local/share/jhon")
	kept, active := filepath.Join(share, "releases", strings.Repeat("a", 40)), filepath.Join(share, "releases", strings.Repeat("b", 40))
	for dir, v := range map[string]string{kept: "0.1.0", active: "0.2.0"} {
		bin := filepath.Join(dir, release.Binary)
		syncPut(t, bin, fmt.Sprintf("#!/bin/sh\ncase \"$1:$2\" in\nversion:--json) echo '{\"version\":%q,\"commit\":%q}';;\nsettings:get) echo true;;\nrender-engine:*) echo ready;;\n*) exit 0;;\nesac\n", v, filepath.Base(dir)))
		must(t, os.Chmod(bin, 0o700))
	}
	must(t, os.Symlink(active, filepath.Join(share, "current")))
	queued, calls := queuedRecord(t, home)
	code, out, _ := captureAll(t, []string{"update", "--rollback"})
	if code != 0 || !strings.Contains(out, "rolled back to jhon 0.1.0\n") {
		t.Errorf("rollback = (%d, %q)", code, out)
	}
	syncAbsent(t, queued)
	syncContents(t, calls, "saved\n")
}
