//go:build !windows

package shells

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTypeRunsAvailableInterpreters(t *testing.T) {
	t.Run("default matrix", func(t *testing.T) {
		var installed []string
		for _, name := range []string{"fish", "bash", "zsh", "sh"} {
			if _, err := exec.LookPath(name); err == nil {
				installed = append(installed, name)
			}
		}
		checkTypedInterpreters(t, Options{}, installed)
	})

	for _, required := range []bool{false, true} {
		name, value, options := "local PATH without fish and zsh", "", Options{}
		if required {
			name, value, options = "required POSIX subset", "1", Options{Shells: []string{"bash", "sh"}}
		}
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			want := []string{"bash", "sh"}
			for _, shell := range want {
				path, err := exec.LookPath(shell)
				if err != nil {
					t.Skipf("need %s to exercise the helper with a partial PATH: %v", shell, err)
				}
				if err := os.Symlink(path, filepath.Join(bin, shell)); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			t.Setenv("JHON_REQUIRE_TEST_SHELLS", value)
			checkTypedInterpreters(t, options, want)
		})
	}
}

func checkTypedInterpreters(t *testing.T, options Options, names []string) {
	t.Helper()
	var want []Typed
	for _, name := range names {
		want = append(want, Typed{Shell: name, Stdout: "synthetic line\n"})
	}
	got := Type(t, "printf '%s\\n' 'synthetic line'", options)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Type returned %+v, want %+v", got, want)
	}
	t.Logf("typed in %v", names)
}

func TestTypeWithMissingInterpreters(t *testing.T) {
	// Use a child test so Fatal/Skip go through the real testing.T API.
	const probe = "JHON_TEST_MISSING_INTERPRETER_PROBE"
	if selection := os.Getenv(probe); selection != "" {
		var options Options
		if selection != "all" {
			options.Shells = []string{selection}
		}
		Type(t, "echo 'synthetic line'", options)
		t.Fatal("Type returned without an interpreter on PATH")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	location := regexp.MustCompile(`(?m)^    [\w.]+\.go:\d+: (.*)$`)
	check := func(t *testing.T, selection, required string, code int, status string, want []string) {
		t.Helper()
		cmd := exec.Command(exe, "-test.run=^TestTypeWithMissingInterpreters$", "-test.v")
		cmd.Env = append(os.Environ(), probe+"="+selection, "PATH="+t.TempDir(), "JHON_REQUIRE_TEST_SHELLS="+required)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		if cmd.ProcessState == nil {
			t.Fatalf("start child test: %v", err)
		}
		var messages []string
		for _, match := range location.FindAllStringSubmatch(string(stdout), -1) {
			messages = append(messages, match[1])
		}
		if cmd.ProcessState.ExitCode() != code || stderr.Len() != 0 ||
			!strings.Contains(string(stdout), "--- "+status+": TestTypeWithMissingInterpreters (") || !slices.Equal(messages, want) {
			t.Fatalf("child exit=%d, stdout=%q, stderr=%q; want exit=%d, %s with %q and empty stderr",
				cmd.ProcessState.ExitCode(), stdout, stderr.String(), code, status, want)
		}
		t.Logf("child exit=%d (%s): %q", code, status, messages)
	}

	names := []string{"fish", "bash", "zsh", "sh"}
	t.Run("local PATH with no interpreters", func(t *testing.T) {
		var want []string
		for _, name := range names {
			want = append(want, "SKIPPED SHELL: "+name+" is not installed, so no line is typed in it")
		}
		want = append(want, "no shell is installed to type the line in")
		check(t, "all", "", 0, "SKIP", want)
	})
	for _, name := range names {
		t.Run("required "+name, func(t *testing.T) {
			want := []string{"required shell " + name + " is not available on PATH (JHON_REQUIRE_TEST_SHELLS=1); install " + name + " or add it to PATH"}
			check(t, name, "1", 1, "FAIL", want)
		})
	}
}
