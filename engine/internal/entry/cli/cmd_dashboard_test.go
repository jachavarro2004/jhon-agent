package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func dashboardTestEnv(home string) map[string]string {
	return map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"),
		"XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"),
		"JHON_SETTINGS": filepath.Join(home, "settings.toml"), "JHON_TELEMETRY": "off",
		"JHON_ENGRAM": "/dev/null/engram", "JHON_ROOT": home, "JHON_SOURCE": home,
	}
}

func setDashboardTestEnv(t *testing.T, home string) {
	t.Helper()
	for k, v := range dashboardTestEnv(home) {
		t.Setenv(k, v)
	}
}

func dashboardTestChild(ctx context.Context, bin, home string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "JHON_DASHBOARD_TEST_HOME="+home)
	return cmd
}

func TestDashboardSettingCLI(t *testing.T) {
	home := t.TempDir()
	setDashboardTestEnv(t, home)
	t.Chdir(home)
	const key = "components.dashboard"
	check := func(args []string, wantCode int, wantOut, wantErr string) {
		t.Helper()
		code, out, stderr := captureAll(t, append([]string{"settings"}, args...))
		if code != wantCode || out != wantOut || stderr != wantErr {
			t.Errorf("settings %v = (%d, %q, %q), want (%d, %q, %q)", args, code, out, stderr, wantCode, wantOut, wantErr)
		}
	}
	path := filepath.Join(home, "settings.toml")
	if err := os.WriteFile(path, []byte("schema = 1\n\n[shell.appearance]\n# Keep my choice\nascii = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check([]string{"get", key}, 0, "true\n", "")
	check([]string{"set", key, "false"}, 0, key+" = false in ~/settings.toml\n", "")
	check([]string{"get", key}, 0, "false\n", "")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	check([]string{"set", key, "off"}, 2, "", "jhon settings: components.dashboard: \"off\" is not accepted (accepted: true, false)\n")
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("invalid value changed the settings file: %q (%v)", after, err)
	}
	check([]string{"get", key}, 0, "false\n", "")
	check([]string{"set", key, "true"}, 0, key+" = true in ~/settings.toml\n", "")
	check([]string{"get", key}, 0, "true\n", "")
	check([]string{"get", "shell.appearance.ascii"}, 0, "true\n", "")
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(got, []byte("# Keep my choice\nascii = true\n")) {
		t.Errorf("unrelated settings or comment changed: %q (%v)", got, err)
	}
}

func TestDashboardLaunchPolicy(t *testing.T) {
	home := t.TempDir()
	setDashboardTestEnv(t, home)
	t.Chdir(home)
	share := filepath.Join(home, ".local", "share", "jhon")
	old := filepath.Join(share, "releases", "old", "build", "jhon")
	current := filepath.Join(share, "releases", "current")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.MkdirAll(filepath.Dir(old), 0o755))
	check(os.MkdirAll(current, 0o755))
	check(os.Symlink(current, filepath.Join(share, "current")))
	self, err := os.Executable()
	check(err)
	exe, err := os.ReadFile(self)
	check(err)
	check(os.WriteFile(old, exe, 0o755))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	check(ln.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := func(t *testing.T) (*exec.Cmd, *bufio.Scanner, *bytes.Buffer) {
		t.Helper()
		server := dashboardTestChild(ctx, old, home, "dashboard", "--port", port)
		serverErr := new(bytes.Buffer)
		server.Stderr = serverErr
		stdout, err := server.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if server.ProcessState == nil {
				_ = server.Process.Kill()
				_ = server.Wait()
			}
		})
		lines := bufio.NewScanner(stdout)
		if !lines.Scan() || lines.Text() != "jhon dashboard: http://127.0.0.1:"+port+"/  (Ctrl-C stops it)" {
			t.Fatalf("dashboard readiness = %q (%v)", lines.Text(), lines.Err())
		}
		return server, lines, serverErr
	}
	checkRunning := func(t *testing.T, server *exec.Cmd) {
		t.Helper()
		client := http.Client{Timeout: time.Second}
		res, err := client.Get("http://127.0.0.1:" + port + "/api/version")
		if err != nil {
			t.Errorf("running dashboard was stopped: %v", err)
			return
		}
		defer res.Body.Close()
		var v struct{ Pid int }
		if err := json.NewDecoder(res.Body).Decode(&v); err != nil || res.StatusCode != 200 || v.Pid != server.Process.Pid {
			t.Errorf("dashboard version was replaced: HTTP %d, body %+v, error %v", res.StatusCode, v, err)
		}
	}
	server, lines, serverErr := start(t)
	checkRunning(t, server) // Missing settings: on by default.
	path := filepath.Join(home, "settings.toml")
	writeSettings := func(t *testing.T, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const off = "schema = 1\n[components]\ndashboard = false\n"
	writeSettings(t, off)
	const disabled = "jhon: dashboard is disabled by components.dashboard; enable it with 'jhon settings set components.dashboard true'\n"
	invoke := func(t *testing.T, bin string, wantCode int, wantErr string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		cmd := dashboardTestChild(ctx, bin, home, append([]string{"dashboard"}, args...)...)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode || out.Len() != 0 || stderr.String() != wantErr {
			t.Errorf("dashboard = (%v, %q, %q), want (exit %d, empty stdout, %q)", err, out.String(), stderr.String(), wantCode, wantErr)
		}
	}
	t.Run("disabled invocation leaves the running dashboard alone", func(t *testing.T) {
		invoke(t, old, 1, disabled, "--port", port)
		checkRunning(t, server)
	})
	t.Run("bad arguments are still usage errors", func(t *testing.T) {
		invoke(t, old, 2, "usage: jhon dashboard [--port <n>]   (127.0.0.1 only; read-only)\n", "--port", "oops")
	})
	t.Run("an already running dashboard can still stop", func(t *testing.T) {
		if err := server.Process.Signal(syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if lines.Scan() || lines.Err() != nil {
			t.Errorf("unexpected output after stop: %q (%v)", lines.Text(), lines.Err())
		}
		if err := server.Wait(); err != nil || serverErr.Len() != 0 {
			t.Errorf("stop = (%v, %q), want exit 0 and empty stderr", err, serverErr.String())
		}
	})
	checkPortFree := func(t *testing.T) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		if err := ln.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("disabled fresh start leaves the port free", func(t *testing.T) {
		invoke(t, old, 1, disabled, "--port", port)
		checkPortFree(t)
	})
	t.Run("invalid settings explain why the dashboard cannot start", func(t *testing.T) {
		writeSettings(t, "[components]\ndashboard = \"off\"\n")
		invoke(t, old, 1, "jhon: dashboard: "+path+": components.dashboard: \"off\" is not accepted (accepted: true, false)\n", "--port", port)
		checkPortFree(t)
	})
	t.Run("unrelated invalid settings do not govern dashboard launches", func(t *testing.T) {
		const unrelated = "schema = 1\n[shell.appearance]\nascii = \"yes\"\n"
		writeSettings(t, unrelated)
		child, output, stderr := start(t)
		checkRunning(t, child)
		if err := child.Process.Signal(syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if output.Scan() || output.Err() != nil {
			t.Errorf("unexpected output after stop: %q (%v)", output.Text(), output.Err())
		}
		if err := child.Wait(); err != nil || stderr.Len() != 0 {
			t.Errorf("stop = (%v, %q), want exit 0 and empty stderr", err, stderr.String())
		}
		for _, value := range []string{"false", "\"off\""} {
			content := unrelated + "[components]\ndashboard = " + value + "\n"
			writeSettings(t, content)
			want := disabled
			if value == "\"off\"" {
				want = "jhon: dashboard: " + path + ": components.dashboard: \"off\" is not accepted (accepted: true, false)\n"
			}
			invoke(t, old, 1, want, "--port", port)
			checkPortFree(t)
			if got, err := os.ReadFile(path); err != nil || string(got) != content {
				t.Errorf("settings changed: %q (%v)", got, err)
			}
		}
	})
	t.Run("disabled activation skips automatic restart", func(t *testing.T) {
		writeSettings(t, "[components]\ndashboard = true\n")
		server, _, _ := start(t)
		checkRunning(t, server) // Explicitly re-enabled.
		writeSettings(t, off)
		// Sync, terminal update/rollback, and wizard settlement all call
		// this helper. The scratch current has no executable: even trying
		// a replacement would stop the old process and report a failure.
		var out bytes.Buffer
		restartDashboards(&out)
		if out.Len() != 0 {
			t.Errorf("automatic restart said %q", out.String())
		}
		checkRunning(t, server)
		invoke(t, self, 1, disabled, "--port", port) // Different executable cannot replace it either.
		checkRunning(t, server)
	})
}
