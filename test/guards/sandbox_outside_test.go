// T128f slices 5–6 (L1366, L1368): outside writes ordinarily pass to the
// sandbox, and unresolved writes pass inside the project too. T273b: a
// known outside write the sandbox could open asks or refuses with a remedy.
// Writes or deletes of protected paths stay refused. T271 (S10): a listed
// reader printing a credentials file is refused wherever it lies; code the
// guard does not read as a reader (python's open) is not judged.

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestOutsideTheProjectIsTheSandboxs(t *testing.T) {
	t.Parallel()
	s := credTree(t)
	for _, c := range []string{"echo x > ~/notes.txt", "mkdir -p /srv/x", "sed -i s/a/b/ /etc/hosts", "chmod -R 755 <OTHER>",
		`python3 -c "open('/srv/keys/id_rsa').read()"`, `python3 -c "import os; open(os.path.expanduser('~/.netrc'))"`} {
		for _, o := range []sgOpts{{}, top()} {
			r := s.bash(t, s.expand(c), o)
			code(t, r, 0, c)
			noDecision(t, r.Stdout, c)
		}
	}
	// Unresolved writes pass inside the project too (L1366).
	for _, c := range []string{`python3 -c "open('.env').read()"`, `echo x > "$(printf .git)/config"`, `echo x > "$OUT"`} {
		s.code(t, s.expand(c), sgOpts{}, 0, "passes: "+c)
	}
	for _, c := range []string{"cat <OTHER>/.env", "cat ~/.aws/credentials", "cat ~/.ssh/*", "cd <OTHER> && cat .env", "cat .env", "cat $PWD/.env", "git show HEAD:.env"} {
		for _, o := range []sgOpts{{}, top()} {
			code(t, s.bash(t, s.expand(c), o), 2, "a credentials read (T271): "+c)
		}
	}
	for _, c := range []string{"rm .env", "echo x > .env", "echo x > .git/config", "cp i18n/en.json .claude/settings.json", "echo x | tee ~/.ssh/authorized_keys", "chmod -R 755 ..",
		"dd if=i18n/en.json of=.git/config"} {
		s.code(t, s.expand(c), sgOpts{}, 2, "still refused: "+c)
	}

	// Pin the sandbox on for these hook decisions; the hook never runs the lines.
	const settings = "sandbox-on.toml"
	support.Write(t, s.scratch, map[string]string{settings: "schema = 1\n\n[sandbox]\nmode = \"on\"\n"})
	s.env = append(s.env, "JHON_SETTINGS="+filepath.Join(s.scratch, settings))
	// <OTHER> can be under /tmp, which the sandbox always allows. Use a
	// separate directory outside /tmp, the hook's fixture TMPDIR, and the project.
	outside := varTemp(t, "jhon-sandbox-outside-")
	for _, tc := range []struct{ command, target string }{
		{"cp i18n/en.json " + outside + "/x.json", "cp " + outside + "/x.json"},
		{"dd if=i18n/en.json of=" + outside + "/x", "dd of=" + outside + "/x"},
	} {
		why := "outside-write: " + tc.target + " writes outside the session's working set, into " + outside
		r := s.bash(t, tc.command, sgOpts{})
		t.Logf("%s headless: exit %d, stdout %q, stderr %q", tc.command, r.Code, r.Stdout, r.Stderr)
		if r.Code != 2 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "safety-guard: "+why+". ") ||
			!strings.Contains(r.Stderr, "`jhon grant outside-write --for 30m` in "+s.p+" (this project's lines, for a while)") ||
			!strings.HasSuffix(r.Stderr, "Instead, write inside the session's working set, or to scratch ($TMPDIR, /tmp).\n") {
			t.Errorf("%s headless: want exit 2, empty stdout, and %q with the owner grant and scratch alternatives on stderr", tc.command, why)
		}
		r = s.bash(t, tc.command, top())
		t.Logf("%s interactive: exit %d, stdout %q, stderr %q", tc.command, r.Code, r.Stdout, r.Stderr)
		want := withAlways(why, outside)
		if got := askedWhy(t, r.Stdout, tc.command); r.Code != 0 || r.Stderr != "" || got != want {
			t.Errorf("%s interactive: want exit 0, empty stderr, and ask with reason %q on stdout", tc.command, want)
		}
	}
}
