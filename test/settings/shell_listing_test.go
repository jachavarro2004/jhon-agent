package settings

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T231 S1, S3-S5: the shell is pi's component, so while pi is off the text
// list hides the shell.* keys and says so once on stderr; pi.profile stays.
const shellHiddenNote = "jhon settings: the shell.* keys are not listed while pi is off; `jhon settings list --json` lists them\n"

// shellRows is the listing's shell.* rows.
func shellRows(stdout string) []string {
	var rows []string
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, "  shell.") {
			rows = append(rows, line)
		}
	}
	return rows
}

func TestTheTextListHidesTheShellKeysWhilePiIsOff(t *testing.T) {
	empty := t.TempDir()
	for _, c := range []struct {
		name, file string
		extra      []string
	}{
		// S4: off in the file, or off because pi is not detected.
		{"runtimes.pi = false", "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n", nil},
		{"pi not detected", "schema = 1\n\n[runtimes]\nclaude_code = true\n", []string{"PATH=" + empty}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t, c.extra...)
			if c.extra != nil { // no pi on PATH and no ~/.pi: not detected
				if err := os.Remove(filepath.Join(h.dir, ".pi")); err != nil {
					t.Fatal(err)
				}
			}
			support.Write(t, filepath.Join(h.config, "jhon"), map[string]string{"settings.toml": c.file})
			r := h.jhon(t, "list")
			if r.Code != 0 || r.Stderr != shellHiddenNote {
				t.Errorf("list: exit %d, stderr %q; want 0 and %q", r.Code, r.Stderr, shellHiddenNote)
			}
			if rows := shellRows(r.Stdout); len(rows) != 0 {
				t.Errorf("list shows shell.* keys with pi off:\n%s", strings.Join(rows, "\n"))
			}
			for _, kept := range []string{"  pi.profile ", "  runtimes.pi ", "  integrations.engram "} {
				if !strings.Contains(r.Stdout, kept) {
					t.Errorf("list lacks %q with pi off:\n%s", kept, r.Stdout)
				}
			}
			if support.Read(t, h.file()) != c.file {
				t.Error("list rewrote the settings file")
			}
		})
	}
}

// PRESERVE: with pi on the text list shows the shell.* keys and no note.
func TestTheTextListShowsTheShellKeysWhilePiIsOn(t *testing.T) {
	h := newHome(t)
	support.Write(t, filepath.Join(h.config, "jhon"), map[string]string{"settings.toml": "schema = 1\n\n[runtimes]\npi = true\n"})
	r := h.jhon(t, "list")
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("list: exit %d, stderr %q; want 0 and nothing", r.Code, r.Stderr)
	}
	if rows := shellRows(r.Stdout); len(rows) == 0 || !strings.Contains(r.Stdout, "  shell.keys.panel ") {
		t.Errorf("list with pi on lacks the shell.* keys:\n%s", r.Stdout)
	}
}

// PRESERVE (S2): --json lists every key, shell.* among them, pi on or off.
func TestTheJSONListKeepsTheShellKeysWhilePiIsOff(t *testing.T) {
	keys := func(pi string) []string {
		h := newHome(t)
		support.Write(t, filepath.Join(h.config, "jhon"), map[string]string{"settings.toml": "schema = 1\n\n[runtimes]\nclaude_code = true\npi = " + pi + "\n"})
		r := support.Jhon(t, h.dir, h.env, "settings", "list", "--json")
		if r.Stderr != "" {
			t.Errorf("list --json with pi = %s writes stderr: %q", pi, r.Stderr)
		}
		var ks []string
		for _, row := range list(t, h, h.dir).Settings {
			ks = append(ks, row.Key)
		}
		sort.Strings(ks)
		return ks
	}
	off, on := strings.Join(keys("false"), "\n"), strings.Join(keys("true"), "\n")
	if off != on || !strings.Contains(off, "shell.keys.panel") || !strings.Contains(off, "pi.profile") {
		t.Errorf("list --json keys with pi off:\n%s\nwith pi on:\n%s", off, on)
	}
}

// PRESERVE (S1): get and set work on a shell.* key with pi off, and the file
// ends as set wrote it.
func TestGetAndSetKeepWorkingOnTheShellKeysWhilePiIsOff(t *testing.T) {
	h := newHome(t)
	text := "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n\n[shell.behaviour]\ncompact_at = 60 # percent\n"
	support.Write(t, filepath.Join(h.config, "jhon"), map[string]string{"settings.toml": text})
	if r := h.jhon(t, "get", "shell.behaviour.compact_at"); r.Code != 0 || r.Stdout != "60\n" || r.Stderr != "" {
		t.Errorf("get: exit %d, stdout %q, stderr %q; want 0 and 60", r.Code, r.Stdout, r.Stderr)
	}
	wrote := "shell.behaviour.compact_at = 45 in ~/xdg-config/jhon/settings.toml\n"
	if r := h.jhon(t, "set", "shell.behaviour.compact_at", "45"); r.Code != 0 || r.Stdout != wrote || r.Stderr != "" {
		t.Errorf("set: exit %d, stdout %q, stderr %q; want 0 and %q", r.Code, r.Stdout, r.Stderr, wrote)
	}
	if got, want := support.Read(t, h.file()), strings.Replace(text, "60", "45", 1); got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if r := h.jhon(t, "get", "shell.behaviour.compact_at"); r.Code != 0 || r.Stdout != "45\n" {
		t.Errorf("get after set: exit %d, %q; want 45", r.Code, r.Out())
	}
}
