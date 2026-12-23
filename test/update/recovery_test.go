package update

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	priorCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	nextCommit  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	legacyFile  = ".cache/jhon/install.json"
	modernFile  = ".local/state/jhon/install.json"
	oldRecord   = `{"installed_at":"2026-08-01T00:00:00Z","commit":"prior"}` + "\n"
	ownerMD     = "owner text\n<!-- jhon:start -->\nprior\n<!-- jhon:end -->\n"
)

// A synthetic release exercises the real verifier/activation without building
// or running a second Jhon, renderer, runtime or dashboard.
func recoveryRelease(t *testing.T, dir, version, commit string) {
	t.Helper()
	support.Write(t, dir, map[string]string{
		"build/jhon": fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
render-engine:--preflight) echo ready;;
render-engine:--install)
  echo incoming > "$HOME/.claude/CLAUDE.md"
  echo incoming > "$HOME/.cache/jhon/install.json"
  # As the real installer does: a rollback no longer migrates the install
  # record, and so its folder, before the installer runs.
  mkdir -p "$HOME/.local/state/jhon"
  echo incoming > "$HOME/.local/state/jhon/install.json"
  if [ -d "$HOME/.pi/jhon" ]; then echo incoming > "$HOME/.pi/jhon/settings.json"; fi;;
esac
`, version, commit),
		"shell/package.json": fmt.Sprintf("{\n  \"name\": \"jhon-shell\",\n  \"version\": %q\n}\n", version),
	})
	if err := os.Chmod(filepath.Join(dir, "build/jhon"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// sameSnapshotPlusRollbackLock is sameSnapshot after a rollback whose
// preflight passed: the only new path is the persistent rollback lock, a
// regular, empty file with mode 0600.
func sameSnapshotPlusRollbackLock(t *testing.T, home string, got, want map[string]string) {
	t.Helper()
	lock := filepath.Join(share(home), ".jhon-rollback.lock")
	if _, ok := want[lock]; ok {
		t.Fatalf("%s existed before the rollback", lock)
	}
	if _, ok := got[lock]; !ok {
		t.Fatalf("%s is missing after the rollback", lock)
	}
	info, err := os.Lstat(lock)
	if err != nil {
		t.Fatal(err)
	}
	// The whole mode is compared, so a link, directory or special file fails.
	if info.Mode() != 0o600 || info.Size() != 0 {
		t.Fatalf("%s is %v with %d bytes; want an empty regular file with mode 0600", lock, info.Mode(), info.Size())
	}
	rest := maps.Clone(got)
	delete(rest, lock)
	sameSnapshot(t, rest, want)
}

func TestUpdateJointRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the CLI with signed synthetic artifacts")
	}
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	trusted := trustedRoot(t, vs)
	jhon := cli(t, "0.1.0")
	stage, archive := temp(t), filepath.Join(temp(t), name("0.2.0"))
	recoveryRelease(t, stage, "0.2.0", nextCommit)
	if b, err := exec.Command("tar", "-czf", archive, "-C", stage, "build", "shell").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	body := []byte(support.Read(t, archive))
	for _, tc := range []struct {
		name         string
		args         []string
		pi, replaced bool
	}{
		{"plain", []string{"update"}, false, false},
		{"json legacy paired core", []string{"update", "--json"}, true, false},
		{"rollback with pi", []string{"update", "--rollback"}, true, false},
		{"check legacy record", []string{"update", "--check"}, false, false},
		{"check json legacy record", []string{"update", "--check", "--json"}, false, false},
		{"incomplete recovery preserves replacement", []string{"update"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := scratch(t, trusted)
			settings := fmt.Sprintf("schema = 1\n\n[runtimes]\nclaude_code = true\npi = %t\n\n[integrations]\nstudio = true\n", tc.pi)
			before := map[string]string{legacyFile: oldRecord, ".claude/CLAUDE.md": ownerMD, "settings.toml": settings}
			if tc.pi {
				before[".pi/jhon/settings.json"] = "owner pi settings\n"
			}
			support.Write(t, e.home, before)
			root := share(e.home)
			recoveryRelease(t, filepath.Join(root, "releases", priorCommit), "0.1.0", priorCommit)
			rollback := len(tc.args) > 1 && tc.args[1] == "--rollback"
			from, to := priorCommit, nextCommit
			if rollback {
				from, to = nextCommit, priorCommit
				recoveryRelease(t, filepath.Join(root, "releases", nextCommit), "0.2.0", nextCommit)
			}
			current := filepath.Join(root, "current")
			if err := os.Symlink("releases/"+from, current); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(e.home, ".local/bin")
			tool := ".local/share/jhon-studio"
			support.Write(t, e.home, map[string]string{tool + "/0.1.0/bin/jhon-studio": "prior tool\n", tool + "/0.2.0/bin/jhon-studio": "active tool\n"})
			activeTool := "../share/jhon-studio/0.2.0/bin/jhon-studio"
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(bin, "jhon-studio")
			if err := os.Symlink(activeTool, link); err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{"0.1.0", "0.2.0"} {
				if err := os.Chmod(filepath.Join(e.home, tool, v, "bin/jhon-studio"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			check := len(tc.args) > 1 && tc.args[1] == "--check"
			state := snapshot(t, e.home)
			rel := &releases{}
			n := name("0.2.0")
			rel.set("v0.2.0", map[string][]byte{n: body, n + ".sha256": fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(body), n), n + ".sigstore.json": signBundle(t, vs, workflow, body)})
			var base string
			toolPath := "/repos/jachavarro2004/jhon-studio/releases"
			handler := rel.handler(&base)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == toolPath {
					got, _ := os.Readlink(current)
					want := filepath.Join(root, "releases", to)
					if check {
						want = "releases/" + from
					}
					if got != want {
						t.Errorf("current during tool lookup = %q; want %q", got, want)
					}
					if tc.replaced {
						p := filepath.Join(e.home, "replacement")
						if err := os.Symlink(want, p); err != nil {
							t.Error(err)
						} else if err := os.Rename(p, current); err != nil {
							t.Error(err)
						}
					}
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			base = srv.URL
			r := e.run(t, jhon, tc.args, "JHON_RELEASES_URL="+base+"/latest", "JHON_TOOL_RELEASES_URL="+base,
				"JHON_ROOT="+current, "JHON_SOURCE=", "JHON_SETTINGS="+filepath.Join(e.home, "settings.toml"),
				"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "https_proxy=http://127.0.0.1:1", "http_proxy=http://127.0.0.1:1")
			wantCode(t, r, 1)
			reason := "jhon-studio: " + base + toolPath + "?per_page=30 answered 500 Internal Server Error; nothing was changed"
			switch {
			case rollback:
				reason = "jhon-studio: ~/.local/share/jhon-studio/0.1.0 is not the jhon-studio 0.1.0 jhon installed (its files differ, or jhon did not install it); nothing was changed"
				equal(t, r.Stdout, "rolling back jhon 0.2.0 -> 0.1.0\n")
			case tc.args[len(tc.args)-1] == "--json":
				status, topError, stderrPrefix := "failed", reason, "  ok    sha256 and signature verified: signed by "+workflow+"\n"
				if check {
					status, topError, stderrPrefix = "available", "", ""
				}
				quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
				field := ""
				if topError != "" {
					field = `,"error":` + quote(topError)
				}
				equal(t, r.Stdout, `{"current":"0.1.0","latest":"0.2.0","status":`+quote(status)+field+
					`,"tools":[{"name":"jhon-studio","current":"0.2.0","status":"failed","error":`+quote(strings.TrimPrefix(reason, "jhon-studio: "))+"}]}\n")
				reason = strings.TrimSuffix(stderrPrefix+"jhon: "+reason, "\n")
			default:
				want := "update available: jhon 0.1.0 -> 0.2.0 (released 2026-11-01)\n"
				if check {
					want += "run 'jhon update' to install it\n"
				} else {
					want += "  ok    sha256 and signature verified: signed by " + workflow + "\n"
				}
				equal(t, r.Stdout, want)
			}
			if tc.args[len(tc.args)-1] != "--json" {
				reason = "jhon: " + reason
			}
			after := snapshot(t, e.home)
			if tc.replaced {
				reason += "\njhon: activation recovery incomplete: cannot restore " + current + ": current changed after activation"
				selected := filepath.Join(root, "releases", to)
				equal(t, after[current], "-> "+selected)
				equal(t, support.Read(t, filepath.Join(selected, "build/jhon")), support.Read(t, filepath.Join(stage, "build/jhon")))
				for p := range after {
					if p == selected || strings.HasPrefix(p, selected+"/") {
						delete(after, p)
					}
				}
				after[current] = state[current]
			}
			equal(t, r.Stderr, reason+"\n")
			if rollback {
				sameSnapshotPlusRollbackLock(t, e.home, after, state)
			} else {
				sameSnapshot(t, after, state)
			}
			for file, want := range before {
				equal(t, support.Read(t, filepath.Join(e.home, file)), want)
			}
			if _, err := os.Lstat(filepath.Join(e.home, modernFile)); !os.IsNotExist(err) {
				t.Errorf("modern record should still be absent: %v", err)
			}
		})
	}
}
