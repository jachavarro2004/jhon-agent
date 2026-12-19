package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

// T242 (odd/tasks/studio-integration-v1.md S5): jhon update updates an on
// jhon-studio installed from its releases after jhon itself, --rollback
// links its previous version again, and doctor says where it came from. The
// download and verification are internal/distribution/update's (tool_test.go); here the
// releases API is an httptest server and nothing newer is published, so no
// signature is asked.

const studioOn = "schema = 1\n\n[integrations]\nstudio = true\n"

// toolHome is a scratch HOME with settings text, jhon at v, and, for each
// version, ~/.local/share/jhon-studio/<version>/bin/jhon-studio, the link
// at active ("" for none). It returns the HOME.
func toolHome(t *testing.T, text, v, active string, versions ...string) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	path := filepath.Join(home, "settings.toml")
	must(t, os.WriteFile(path, []byte(text), 0o600))
	t.Setenv("JHON_SETTINGS", path)
	t.Setenv("JHON_ROOT", t.TempDir())
	jhonIs(t, v)
	m, _ := integrations.Get("studio")
	tool, _ := update.ToolOf(m)
	seedTool(t, tool, home, active, versions...)
	return home
}

func seedTool(t *testing.T, tool update.Tool, home, target string, versions ...string) update.Place {
	t.Helper()
	p := tool.PlaceIn(home)
	for _, ver := range versions {
		dir := filepath.Join(p.Dir, ver)
		must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin", tool.Binary), []byte("#!/bin/sh\necho "+ver+"\n"), 0o755))
		d, err := update.TreeDigest(dir)
		must(t, err)
		record := update.VerifiedRecord(p, ver)
		must(t, os.MkdirAll(filepath.Dir(record), 0o755))
		must(t, os.WriteFile(record, []byte(d+"\n"), 0o644))
	}
	if target != "" {
		if !strings.ContainsRune(target, '/') {
			target = filepath.Join(p.Dir, target, "bin", tool.Binary)
		}
		must(t, os.MkdirAll(filepath.Dir(p.Link), 0o755))
		must(t, os.Symlink(target, p.Link))
	}
	return p
}

// releasesServed serves jhon's latest release as none yet (404) and
// jhon-studio's releases as body with status code; JHON_RELEASES_URL and
// the tool client point at it.
func releasesServed(t *testing.T, code int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/jachavarro2004/jhon-studio/releases" {
			w.WriteHeader(code)
			w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("JHON_RELEASES_URL", srv.URL+"/releases/latest")
	saved := toolClient
	t.Cleanup(func() { toolClient = saved })
	toolClient = func() *update.Client { return &update.Client{URL: srv.URL, HTTP: srv.Client()} }
}

func linkOf(t *testing.T, home string) string {
	t.Helper()
	l, err := os.Readlink(filepath.Join(home, ".local", "bin", "jhon-studio"))
	must(t, err)
	return l
}

func TestUpdateUpdatesAnOnToolAfterJhon(t *testing.T) {
	toolHome(t, studioOn, "0.5.0", "0.1.0", "0.1.0")
	releasesServed(t, http.StatusOK, `[{"tag_name":"v0.1.0","prerelease":false,"assets":[]}]`)
	code, out, errOut := captureAll(t, []string{"update"})
	want := "no stable release is published yet; jhon 0.5.0 is installed\n" +
		"jhon-studio 0.1.0 is up to date (the newest release of github.com/jachavarro2004/jhon-studio that supports jhon 0.5.0)\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nwant   %q\nstderr %q", code, out, want, errOut)
	}
	code, out, _ = captureAll(t, []string{"update", "--json"})
	if want := `{"current":"0.5.0","status":"no-release","tools":[{"name":"jhon-studio","current":"0.1.0","latest":"0.1.0","status":"up-to-date"}]}` + "\n"; code != 0 || out != want {
		t.Errorf("--json: exit %d\n got %q\nwant %q", code, out, want)
	}
}

func TestUpdateKeepsVerifiedActiveToolWithLinkedRecord(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.1.0", "0.1.0")
	m, _ := integrations.Get("studio")
	tool, _ := update.ToolOf(m)
	p := tool.PlaceIn(home)
	record := update.VerifiedRecord(p, "0.1.0")
	digest := filepath.Join(p.Dir, "digest")
	must(t, os.Rename(record, digest))
	must(t, os.Symlink(digest, record))
	before := linkOf(t, home)
	releasesServed(t, http.StatusOK, `[]`)
	for _, args := range [][]string{{"update", "--check"}, {"update"}} {
		code, out, errOut := captureAll(t, args)
		want := "no stable release is published yet; jhon 0.5.0 is installed\n" +
			"jhon-studio 0.1.0 is up to date (the newest release of github.com/jachavarro2004/jhon-studio that supports jhon 0.5.0)\n"
		if code != 0 || out != want || errOut != "" {
			t.Errorf("%v: exit %d stdout %q; want %q; stderr %q", args, code, out, want, errOut)
		}
	}
	if got := linkOf(t, home); got != before {
		t.Errorf("active link moved: %q; want %q", got, before)
	}
	if got, err := os.Readlink(record); err != nil || got != digest {
		t.Errorf("record changed: %q (%v); want %q", got, err, digest)
	}
	if entries, err := os.ReadDir(filepath.Dir(p.Link)); err != nil || len(entries) != 1 {
		t.Errorf("unexpected command directory entries: %v (%v)", entries, err)
	}
}

func TestUpdateSaysAToolItCouldNotUpdateAndExits1(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.1.0", "0.1.0")
	releasesServed(t, http.StatusInternalServerError, "down")
	code, out, errOut := captureAll(t, []string{"update"})
	if code != 1 || out != "no stable release is published yet; jhon 0.5.0 is installed\n" ||
		!strings.HasPrefix(errOut, "jhon: jhon-studio: ") || !strings.HasSuffix(errOut, " answered 500 Internal Server Error; nothing was changed\n") {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	if l := linkOf(t, home); !strings.HasSuffix(l, "/0.1.0/bin/jhon-studio") {
		t.Errorf("link moved: %s", l)
	}
	code, out, _ = captureAll(t, []string{"update", "--json"})
	if !strings.HasPrefix(out, `{"current":"0.5.0","status":"no-release","tools":[{"name":"jhon-studio","current":"0.1.0","status":"failed","error":"`) || code != 1 {
		t.Errorf("--json: exit %d %q", code, out)
	}
}

// A development clone is said and left alone; nothing asks the network.
func TestUpdateLeavesADevelopmentCloneAlone(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "")
	must(t, os.MkdirAll(filepath.Join(home, ".local", "share", "jhon-studio", ".git"), 0o755))
	releasesServed(t, http.StatusInternalServerError, "must not be asked")
	code, out, errOut := captureAll(t, []string{"update"})
	want := "no stable release is published yet; jhon 0.5.0 is installed\njhon-studio is a development clone at ~/.local/share/jhon-studio: jhon update leaves it alone\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
}

// PRESERVE: with studio off, jhon update says what it said, and --json has
// no tools.
func TestUpdateWithNoToolOnIsUnchanged(t *testing.T) {
	toolHome(t, "schema = 1\n", "0.5.0", "0.1.0", "0.1.0")
	releasesServed(t, http.StatusInternalServerError, "must not be asked")
	code, out, errOut := captureAll(t, []string{"update"})
	if code != 0 || out != "no stable release is published yet; jhon 0.5.0 is installed\n" || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	code, out, _ = captureAll(t, []string{"update", "--json"})
	if code != 0 || out != `{"current":"0.5.0","status":"no-release"}`+"\n" {
		t.Errorf("--json: exit %d %q", code, out)
	}
}

func TestRollbackLinksAToolsPreviousVersion(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.2.0", "0.1.0", "0.2.0")
	code, out, errOut := captureAll(t, []string{"update", "--rollback"})
	want := "no release older than jhon 0.5.0 is kept; jhon stays at 0.5.0\nrolled back jhon-studio 0.2.0 -> 0.1.0\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nwant   %q\nstderr %q", code, out, want, errOut)
	}
	if l := linkOf(t, home); l != filepath.Join(home, ".local", "share", "jhon-studio", "0.1.0", "bin", "jhon-studio") {
		t.Errorf("link -> %s", l)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "jhon-studio", "0.2.0", "bin", "jhon-studio")); err != nil {
		t.Errorf("the newer version is gone: %v", err)
	}
	// Nothing older left: the message and exit 1 of before, after the
	// tool's own line.
	code, out, errOut = captureAll(t, []string{"update", "--rollback"})
	if code != 1 || out != "no jhon-studio release older than 0.1.0 is kept; it stays at 0.1.0\n" || errOut != "jhon: no release older than jhon 0.5.0 is kept; nothing was changed\n" {
		t.Errorf("again: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
}

func TestRollbackToolBatchRestoresEarlierLinks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy bool
		tui    bool
	}{
		{name: "verified relative link"},
		{name: "unverified prior release", legacy: true},
		{name: "tool batch after rollback screens", tui: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := toolHome(t, studioOn, "0.5.0", "")
			first := update.Tool{Binary: "first"}
			last := update.Tool{Binary: "last"}
			const prior = "../share/first/0.2.0/bin/first"
			p := seedTool(t, first, home, prior, "0.1.0", "0.2.0")
			q := seedTool(t, last, home, "0.2.0", "0.1.0", "0.2.0")
			if tc.legacy {
				must(t, os.WriteFile(update.VerifiedRecord(p, "0.2.0"), []byte("legacy\n"), 0o644))
			}
			must(t, os.WriteFile(filepath.Join(q.Dir, "0.1.0", "extra"), []byte("unverified"), 0o644))
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool { return []update.Tool{first, last} }

			var code int
			var out, errOut string
			wantOut := "no release older than jhon 0.5.0 is kept; jhon stays at 0.5.0\n"
			if tc.tui {
				var stdout, stderr bytes.Buffer
				u := tuiUpdater{then: "rollback"}
				code = u.finishTools(&release.Out{W: &stdout, E: &stderr})
				out, errOut, wantOut = stdout.String(), stderr.String(), ""
			} else {
				code, out, errOut = captureAll(t, []string{"update", "--rollback"})
			}
			wantErr := "jhon: last: ~/.local/share/last/0.1.0 is not the last 0.1.0 jhon installed (its files differ, or jhon did not install it); nothing was changed\n"
			wantLink := prior
			if tc.legacy {
				wantLink = filepath.Join(p.Dir, "0.1.0", "bin", first.Binary)
				wantErr += "jhon: first: cannot restore " + p.Link + ": prior release is not verified: 0.2.0\n"
			}
			if code != 1 || out != wantOut || errOut != wantErr {
				t.Errorf("exit %d\nstdout %q; want %q\nstderr %q; want %q", code, out, wantOut, errOut, wantErr)
			}
			for link, want := range map[string]string{p.Link: wantLink, q.Link: filepath.Join(q.Dir, "0.2.0", "bin", last.Binary)} {
				got, err := os.Readlink(link)
				if err != nil || got != want {
					t.Errorf("%s -> %q (%v); want %q", link, got, err, want)
				}
			}
			if entries, err := os.ReadDir(filepath.Dir(p.Link)); err != nil || len(entries) != 2 {
				t.Errorf("unexpected entries after recovery: %v (%v)", entries, err)
			}
		})
	}
}

// PRESERVE: with studio off, a roll-back with no older jhon kept says what
// it said and changes nothing of the tool.
func TestRollbackWithNoToolOnIsUnchanged(t *testing.T) {
	home := toolHome(t, "schema = 1\n", "0.5.0", "0.2.0", "0.1.0", "0.2.0")
	code, out, errOut := captureAll(t, []string{"update", "--rollback"})
	if code != 1 || out != "" || errOut != "jhon: no release older than jhon 0.5.0 is kept; nothing was changed\n" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	if l := linkOf(t, home); !strings.HasSuffix(l, "/0.2.0/bin/jhon-studio") {
		t.Errorf("link -> %s", l)
	}
}

// doctorTool runs doctor's cli section (remote or not) with a jhon-studio on
// PATH that fits and passes one check.
func doctorTool(t *testing.T, remote bool) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "jhon-studio"), []byte("#!/bin/sh\ncase \"$*\" in\n"+
		"  'integration --json') echo '{\"version\":\"0.1.0\",\"plugin_dir\":\"/p\",\"requires_jhon\":\">=0.5.0\"}' ;;\n"+
		"  'doctor --json') echo '{\"ok\":true,\"checks\":[{\"id\":\"node\",\"ok\":true,\"detail\":\"node 22.11.0\",\"fix\":\"\"}]}' ;;\n"+
		"  *) exit 2 ;;\nesac\n"), 0o755))
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	var b strings.Builder
	doctor{o: &release.Out{W: &b, E: &b}, remote: remote}.cliIntegrations()
	return b.String()
}

func TestDoctorSaysWhereAToolCameFrom(t *testing.T) {
	const fit = "  ok    jhon-studio 0.1.0 requires jhon >=0.5.0; this is jhon 0.5.0\n  ok    node: node 22.11.0\n"
	toolHome(t, studioOn, "0.5.0", "0.1.0", "0.1.0")
	want := "\njhon-studio\n" +
		"  ok    jhon-studio 0.1.0 from its signed release v0.1.0 of github.com/jachavarro2004/jhon-studio (~/.local/share/jhon-studio/0.1.0)\n" +
		"  run 'jhon doctor --remote' to look for a newer jhon-studio release that supports this jhon\n" + fit
	if got := doctorTool(t, false); got != want {
		t.Errorf("a release:\n got %q\nwant %q", got, want)
	}

	releasesServed(t, http.StatusOK, `[{"tag_name":"v0.1.0","assets":[]}]`)
	want = "\njhon-studio\n" +
		"  ok    jhon-studio 0.1.0 from its signed release v0.1.0 of github.com/jachavarro2004/jhon-studio (~/.local/share/jhon-studio/0.1.0)\n" +
		"  ok    jhon-studio 0.1.0 is the newest release of github.com/jachavarro2004/jhon-studio that supports jhon 0.5.0\n" + fit
	if got := doctorTool(t, true); got != want {
		t.Errorf("--remote, up to date:\n got %q\nwant %q", got, want)
	}
	releasesServed(t, http.StatusInternalServerError, "down")
	if got := doctorTool(t, true); !strings.Contains(got, "\n  warn  cannot look for a newer jhon-studio release: ") || strings.Contains(got, "nothing was changed") {
		t.Errorf("--remote, unreachable:\n%s", got)
	}

	home := toolHome(t, studioOn, "0.5.0", "")
	must(t, os.MkdirAll(filepath.Join(home, ".local", "share", "jhon-studio", ".git"), 0o755))
	releasesServed(t, http.StatusInternalServerError, "must not be asked")
	want = "\njhon-studio\n  jhon-studio is a development install: a git clone at ~/.local/share/jhon-studio, which jhon setup and jhon update leave alone\n" + fit
	if got := doctorTool(t, true); got != want {
		t.Errorf("a development clone:\n got %q\nwant %q", got, want)
	}
}

// L18 A3: a ~/.local/bin/jhon-studio jhon did not link is said once and
// skipped, as a development clone is: jhon's own update exits 0, nothing
// asks the network for the tool, and the file stays. setup, asked for the
// tool itself, refuses with the same words and the fix.
func TestUpdateNotesAForeignLinkOnceAndExits0(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "")
	must(t, os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, ".local", "bin", "jhon-studio"), []byte("mine"), 0o755))
	releasesServed(t, http.StatusInternalServerError, "must not be asked")
	const note = "~/.local/bin/jhon-studio is a file, not jhon's link to a jhon-studio release"
	code, out, errOut := captureAll(t, []string{"update"})
	if want := "no stable release is published yet; jhon 0.5.0 is installed\n" + note + ": jhon update leaves it alone\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nwant   %q\nstderr %q", code, out, want, errOut)
	}
	code, out, _ = captureAll(t, []string{"update", "--json"})
	if want := `{"current":"0.5.0","status":"no-release","tools":[{"name":"jhon-studio","status":"foreign"}]}` + "\n"; code != 0 || out != want {
		t.Errorf("--json: exit %d\n got %q\nwant %q", code, out, want)
	}
	m, _ := integrations.Get("studio")
	if err := installTool(m); err == nil || err.Error() != note+"; move it away for jhon to install jhon-studio there; nothing was changed" {
		t.Errorf("setup's install: %v", err)
	}
	code, out, errOut = captureAll(t, []string{"update", "--rollback"})
	if code != 1 || out != note+": left alone\n" || errOut != "jhon: no release older than jhon 0.5.0 is kept; nothing was changed\n" {
		t.Errorf("--rollback: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".local", "bin", "jhon-studio")); string(b) != "mine" {
		t.Errorf("the file changed: %q", b)
	}
}

// L18 A3: a development build's jhon update still installs nothing, and
// with a tool on says that setup installs it there; with none on, its line
// is what it was.
func TestUpdateOnADevBuildSaysSetupInstallsTheTools(t *testing.T) {
	toolHome(t, studioOn, "0.0.0-dev+abc1234", "")
	const line = "jhon: this is a development build (0.0.0-dev+abc1234) installed by `jhon sync`; `jhon update` installs only published releases. Run `jhon sync` in the source checkout to update it."
	code, out, errOut := captureAll(t, []string{"update"})
	if want := line + " On a development build, `jhon setup` installs jhon-studio from its signed release.\n"; code != 2 || out != "" || errOut != want {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant   %q", code, out, errOut, want)
	}
	toolHome(t, "schema = 1\n", "0.0.0-dev+abc1234", "")
	code, _, errOut = captureAll(t, []string{"update"})
	if code != 2 || errOut != line+"\n" {
		t.Errorf("studio off: exit %d\nstderr %q", code, errOut)
	}
}

// L18 A3: doctor does not call a folder that is not the one jhon verified
// a signed release.
func TestDoctorWarnsOfAnUnverifiedReleaseFolder(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "0.1.0", "0.1.0")
	must(t, os.WriteFile(filepath.Join(home, ".local", "share", "jhon-studio", "0.1.0", "extra"), []byte("x"), 0o644))
	want := "\njhon-studio\n  warn  jhon-studio 0.1.0 at ~/.local/share/jhon-studio/0.1.0 is not the release jhon installed (missing, changed, or installed by hand) — run 'jhon update'\n" +
		"  ok    jhon-studio 0.1.0 requires jhon >=0.5.0; this is jhon 0.5.0\n  ok    node: node 22.11.0\n"
	if got := doctorTool(t, false); got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}
