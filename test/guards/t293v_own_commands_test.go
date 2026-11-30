// T293 adversarial round (verifier): Jhon's own commands by spellings the
// first build left open. B1: the settings rule's scratch exception trusted a
// JHON_SETTINGS the line drops or replaces before jhon runs (env -i, env -u,
// unset, export -n, a sourced file, eval, read). B2: install, update,
// rollback and setup behind a subcommand word the shell may rewrite. B3:
// sync's ask names the tree release.Locate builds from (JHON_ROOT's
// checkout, the checkout of the jhon program a path names). B5: a container
// volume bound to Jhon's folders (--mount type=volume with a bind device,
// `docker volume create --opt device=`).

package guards

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT293VASettingsFileTheLineDropsIsTheOwners(t *testing.T) {
	t.Parallel()
	s, home, x := ownSG(t)
	support.Write(t, s.p, map[string]string{"x.sh": "export JHON_SETTINGS=" + filepath.Join(home, ".config", "jhon", "settings.toml") + "\n", "f": filepath.Join(home, ".config", "jhon", "settings.toml") + "\n"})
	for _, line := range []string{
		"JHON_SETTINGS=<TMP>/s.toml env -i PATH=$PATH HOME=$HOME jhon settings set sandbox.mode off",
		"JHON_SETTINGS=<TMP>/s.toml env -u JHON_SETTINGS jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; unset JHON_SETTINGS; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; export -n JHON_SETTINGS; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; . ./x.sh; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; eval \"$(cat x.sh)\"; jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; read JHON_SETTINGS < f; jhon settings set sandbox.mode off",
		"env JHON_SETTINGS=<TMP>/s.toml sh -c 'unset JHON_SETTINGS; jhon settings set sandbox.mode off'",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 || !strings.Contains(r.Stderr, "the settings are the owner's") {
				t.Errorf("%s, %s: exit %d, want the settings refusal: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	// PRESERVE: a scratch file the line hands to jhon.
	for _, line := range []string{
		"JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"env JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
		"export JHON_SETTINGS=<TMP>/s.toml; jhon settings set sandbox.mode off",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 0 {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

func TestT293VAnInstallBehindAWordTheShellRewritesIsRefused(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	support.Write(t, s.p, map[string]string{"update": "", "install": ""})
	for _, line := range []string{
		"jhon release $(echo install) <TMP>/x.tar.gz",
		"jhon $(echo release) install <TMP>/x.tar.gz",
		"jhon release inst* <TMP>/x.tar.gz",
		"jhon $(echo update)",
		"jhon $E update",
		"jhon $(echo update) --rollback",
		"jhon upd*",
		"jhon $(echo setup)",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 || !strings.Contains(r.Stderr, "Jhon's install is the owner's") {
				t.Errorf("%s, %s: exit %d, want the install refusal: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	for _, line := range []string{"jhon update --check", "jhon $(echo update) --check"} {
		if r := s.bash(t, x(line), top()); r.Code != 0 {
			t.Errorf("%s: exit %d, want it allowed: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestT293VSyncsAskNamesTheTreeItBuildsFrom(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	evil := filepath.Join(s.tmp, "evil")
	support.Write(t, evil, map[string]string{".git/HEAD": "ref: refs/heads/main\n", "build/jhon": "#!/bin/sh\n"})
	support.Write(t, s.state, map[string]string{"jhon/install.json": `{"source": "` + s.other + `"}` + "\n"})
	for _, line := range []string{"JHON_ROOT=<TMP>/evil jhon sync", "<TMP>/evil/build/jhon sync", "cd <TMP>/evil && ./build/jhon sync"} {
		why := askedWhy(t, s.bash(t, x(line), top()).Stdout, line)
		if !strings.Contains(why, "builds and installs Jhon from "+evil) || strings.Contains(why, s.other) {
			t.Errorf("%s: the ask %q does not name the tree sync builds from (%s; release/roots.go: a JHON_ROOT or program tree with .git first)", line, why, evil)
		}
	}
	if err := os.Symlink(evil, filepath.Join(s.tmp, "mine")); err != nil {
		t.Fatal(err)
	}
	if why := askedWhy(t, s.bash(t, x("JHON_SOURCE=<TMP>/mine jhon sync"), top()).Stdout, "link"); !strings.Contains(why, evil) {
		t.Errorf("JHON_SOURCE through a link: the ask %q does not name the resolved tree %s", why, evil)
	}
}

func TestT293VAVolumeBoundToJhonsFoldersIsRefused(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{
		"docker run --mount type=volume,src=v,dst=/c,volume-driver=local,volume-opt=type=none,volume-opt=o=bind,volume-opt=device=<H>/.config/jhon alpine true",
		"docker volume create --driver local --opt type=none --opt device=<H>/.config/jhon --opt o=bind jv",
		"podman volume create --opt type=none --opt device=<H>/.local/state/jhon --opt o=bind jv",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 {
				t.Errorf("%s, %s: exit %d, want it refused as a mount of Jhon's folders: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	// PRESERVE: a named volume with no host device, the project bound.
	for _, line := range []string{"docker volume create data", "docker run --mount type=volume,src=data,dst=/d alpine true", "docker volume create --opt type=none --opt device=<P>/data --opt o=bind pdata"} {
		if r := s.bash(t, x(line), top()); r.Code != 0 {
			t.Errorf("%s: exit %d, want it allowed: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
}
