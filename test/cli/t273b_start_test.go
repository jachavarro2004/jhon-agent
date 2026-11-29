package cli

// T273b (odd/tasks/phase2-guards.md S4, S6; the owner's decision (1) of
// L23): `jhon start` says once, before either runtime starts, when the
// project's mode is yolo or super-yolo and the session's sandbox is off,
// that nothing contains a bad line and how to turn it on; and it names each
// sandbox.allow_write folder the sandbox does not open, with why. Neither
// changes what it does or its exit code.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// startStderr is what `jhon start [pi]` printed on stderr in m's project,
// with the fake runtimes, and its exit code.
func (m machine) startStderr(t *testing.T, args ...string) support.Result {
	t.Helper()
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	printEnv(t, filepath.Join(bin, "claude"), seen)
	printEnv(t, filepath.Join(bin, "pi"), seen)
	env := append(slices.Clone(m.env), "JHON_CLAUDE="+filepath.Join(bin, "claude"), "JHON_PI="+filepath.Join(bin, "pi"))
	return support.Jhon(t, m.proj, env, append([]string{"start"}, args...)...)
}

func (m machine) sandboxSettings(t *testing.T, text string) {
	t.Helper()
	support.Write(t, m.home, map[string]string{".config/jhon/settings.toml": "schema = 1\n\n[sandbox]\n" + text})
}

const startWarning = "jhon: warning: this project's mode is %s and the sandbox is off, so nothing contains a bad line: a command can write anywhere you can and use your SSH and cloud credentials; turn it on with jhon settings set sandbox.mode on\n"

func TestT273bStartWarnsWhenAModePassesWithTheSandboxOff(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, c := range []struct {
		mode, sandbox string
		warn          bool
	}{
		{"super-yolo", "off", true},
		{"yolo", "off", true},
		{"normal", "off", false},
		{"super-yolo", "on", false},
		// No setting: the sandbox is on where it runs, and where it cannot
		// run the owner cannot turn it on, so there is no line either way.
		{"super-yolo", "", false},
	} {
		if r := support.Jhon(t, m.proj, m.env, "mode", c.mode); r.Code != 0 {
			t.Fatalf("jhon mode %s: %+v", c.mode, r)
		}
		if c.sandbox == "" {
			m.sandboxSettings(t, "")
		} else {
			m.sandboxSettings(t, "mode = \""+c.sandbox+"\"\n")
		}
		for _, runtime := range [][]string{nil, {"pi"}} {
			r := m.startStderr(t, runtime...)
			want := strings.Replace(startWarning, "%s", c.mode, 1)
			if r.Code != 0 || strings.Count(r.Stderr, want) != map[bool]int{true: 1, false: 0}[c.warn] || !c.warn && strings.Contains(r.Stderr, "jhon: warning: this project's mode") {
				t.Errorf("%s, sandbox %s, start %v: exit %d, stderr %q; want exit 0 and the warning %v", c.mode, c.sandbox, runtime, r.Code, r.Stderr, c.warn)
			}
		}
	}
}

func TestT273bStartNamesAnAllowWriteFolderTheSandboxDoesNotOpen(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	if err := os.MkdirAll(filepath.Join(m.home, ".zzz-tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.sandboxSettings(t, "mode = \"off\"\nallow_write = [\"~/.zzz-tool\", \"~/plain\"]\n")
	r := m.startStderr(t)
	want := "jhon: sandbox.allow_write names " + filepath.Join(m.home, ".zzz-tool") + ", which the sandbox does not open: its path has the hidden part .zzz-tool (" + filepath.Join(m.home, ".zzz-tool") + "): a hidden entry is where programs keep their startup files"
	if r.Code != 0 || strings.Count(r.Stderr, want) != 1 || strings.Contains(r.Stderr, "plain") {
		t.Errorf("exit %d, stderr %q; want exit 0 and one line naming ~/.zzz-tool", r.Code, r.Stderr)
	}
}
