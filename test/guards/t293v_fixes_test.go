// T293's fixes after the adversarial round (odd/tasks/phase2-guards.md L124),
// beyond the verifier's own rows (t293v_own_commands_test.go,
// t293v_text_mentions_test.go): more ways a line may drop or replace the
// scratch settings file it names (B1), the install's scratch form, a jhon
// command the shell itself runs inside an interpreter's double-quoted code,
// the go-run reading limited to the settings and the install (B7), and
// more spellings of a volume bound to a host folder (B5).

package guards

import (
	"strings"
	"testing"
)

func TestT293VMoreWaysTheLineDropsItsScratchSettings(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{
		"JHON_SETTINGS=<TMP>/s.toml env -S 'jhon settings set sandbox.mode off'",
		"JHON_SETTINGS=<TMP>/s.toml exec -c jhon settings set sandbox.mode off",
		"sudo -E JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"sudo env JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"nice env -i JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"export XDG_CONFIG_HOME=<H>/.config; HOME=<TMP>/h jhon settings set sandbox.mode off",
		"ln -sf <H>/.config/jhon/settings.toml <TMP>/s.toml; JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"JHON_SETTINGS=<TMP>/s.toml; jhon settings set sandbox.mode off",
		"(export JHON_SETTINGS=<TMP>/s.toml); jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; set -a; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; printf -v JHON_SETTINGS %s x; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; declare JHON_SETTINGS=x; jhon settings set sandbox.mode off",
		"env JHON_SETTINGS=<TMP>/s.toml bash -l -c 'jhon settings set sandbox.mode off'",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 || !strings.Contains(r.Stderr, "the settings are the owner's") {
				t.Errorf("%s, %s: exit %d, want the settings refusal: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	// PRESERVE: a scratch file that reaches jhon through a wrapper that keeps it.
	for _, line := range []string{
		"env --chdir=<TMP> JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"command -p env JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"JHON_SETTINGS=<TMP>/s.toml nice -n 5 timeout 60 jhon settings set sandbox.mode off",
		"JHON_SETTINGS=<TMP>/s.toml sh -c 'jhon settings set sandbox.mode off'",
		"export JHON_SETTINGS=<TMP>/s.toml && cd <P> && jhon settings set sandbox.mode off",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 0 {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

// An install, an update or a setup given a scratch home on the jhon command
// itself lands under scratch: it passes. The owner's install stays refused.
func TestT293VAnInstallIntoAScratchHomePasses(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	scratch := "HOME=<TMP>/h XDG_CONFIG_HOME=<TMP>/h/.config XDG_DATA_HOME=<TMP>/h/.local/share XDG_STATE_HOME=<TMP>/h/.local/state "
	for _, line := range []string{scratch + "jhon update", scratch + "jhon update --rollback", scratch + "jhon setup", scratch + "jhon release install <TMP>/x.tar.gz"} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 0 {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	for _, line := range []string{
		"jhon update",
		"HOME=<TMP>/h jhon update", // the hook's own XDG folders are not scratch
		"env -i " + scratch + "jhon update",
		"HOME=<H> jhon release install <TMP>/x.tar.gz",
		"export HOME=<TMP>/h; unset HOME; jhon setup",
	} {
		for who, o := range ownCallers {
			r := s.bash(t, x(line), o)
			if r.Code != 2 || !strings.Contains(r.Stderr, "Jhon's install is the owner's") || !strings.Contains(r.Stderr, "give the jhon command itself a scratch home") {
				t.Errorf("%s, %s: exit %d, want the install refusal naming the scratch form: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

// In double quotes the shell runs a backtick span before python starts: that
// is a jhon command, not text.
func TestT293VABacktickTheShellRunsIsACommand(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	line := "python3 -c \"import subprocess; doc='see `jhon update`'; subprocess.run(['git','status'])\""
	if r := s.bash(t, x(line), sgOpts{}); r.Code != 2 || !strings.Contains(r.Stderr, "Jhon's install is the owner's") {
		t.Errorf("%s: exit %d, want the install refusal: %s", line, r.Code, r.Stderr)
	}
}

// B7: `go run …/cmd/jhon` is read for the settings and the install only.
func TestT293VGoRunJhonIsReadForTheSettingsAndTheInstallOnly(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{"go run ./engine/cmd/jhon settings set sandbox.mode off", "go run ./engine/cmd/jhon update", "go run ./engine/cmd/jhon release install x.tar.gz"} {
		if r := s.bash(t, x(line), sgOpts{}); r.Code != 2 {
			t.Errorf("%s: exit %d, want it refused: %s", line, r.Code, r.Stderr)
		}
	}
	// As on main: no ask for go run's sync or start --approve-hooks (A2, the
	// owner's question), nor for its publish.
	for _, line := range []string{"go run ./engine/cmd/jhon sync", "go run ./engine/cmd/jhon publish", "go run ./engine/cmd/jhon status --json"} {
		if r := s.bash(t, x(line), top()); r.Code != 0 || strings.Contains(r.Stdout, `"ask"`) {
			t.Errorf("%s: exit %d, want main's allow: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestT293VMoreVolumesBoundToHostFolders(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{
		"nerdctl volume create -o device=<H>/.claude -o o=bind v",
		"docker volume create --opt=device=<H>/.pi --opt=o=bind,ro v",
		"podman run --mount type=volume,source=v,target=/c,volume-opt=device=<H>/.local/share/jhon,volume-opt=o=bind alpine true",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 {
				t.Errorf("%s, %s: exit %d, want it refused: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	if why := askedWhy(t, s.bash(t, x("docker volume create --opt type=none --opt device=<H> --opt o=bind h"), top()).Stdout, "home volume"); !strings.HasPrefix(why, "outside-write: ") {
		t.Errorf("a read-write volume of the home: %q, want the outside-write ask", why)
	}
	if r := s.bash(t, x("docker volume create --opt type=none --opt device=<H> --opt o=bind,ro h"), top()); r.Code != 0 || strings.Contains(r.Stdout, `"ask"`) {
		t.Errorf("a read-only volume of the home: exit %d, want it allowed: %s%s", r.Code, r.Stdout, r.Stderr)
	}
}
