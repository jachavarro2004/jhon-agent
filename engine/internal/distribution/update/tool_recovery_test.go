package update

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolRecoveryRollback(t *testing.T) {
	for _, tt := range []struct {
		name, prior, change, want, err string
	}{
		{"exact relative link", "verified", "", "prior", ""},
		{"legacy link without record", "legacy", "", "older", "prior release is not verified"},
		{"changed prior files", "verified", "prior files", "older", "prior release is not verified"},
		{"replaced prior record", "verified", "rewrite record", "older", "prior release is not verified"},
		{"symlink as prior record", "verified", "link record", "older", "prior release is not verified"},
		{"same target replacement", "verified", "same target", "older", "link changed"},
		{"same target replacement after witness cleanup", "verified", "after cleanup", "older", "link changed"},
		{"replacement at guarded swap", "verified", "at swap", "older", "link changed"},
		{"ordinary rollback keeps predecessor active", "verified", "ordinary", "older", ""},
		{"foreign replacement", "verified", "foreign", "foreign", "link changed"},
		{"clone after rollback", "verified", "clone", "older", "development clone"},
		{"failed rollback leaves state alone", "verified", "before", "prior", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tool := Tool{Binary: "synthetic"}
			p := tool.PlaceIn(t.TempDir())
			older := recoveryVersion(t, tool, p, "1.0.0", true)
			prior := recoveryVersion(t, tool, p, "2.0.0", tt.prior == "verified")
			rel, err := filepath.Rel(filepath.Dir(p.Link), prior)
			mustRecovery(t, err)
			mustRecovery(t, os.MkdirAll(filepath.Dir(p.Link), 0o755))
			mustRecovery(t, os.Symlink(rel, p.Link))
			data := filepath.Join(p.Dir, "settings")
			mustRecovery(t, os.WriteFile(data, []byte("keep"), 0o600))
			r, err := CaptureToolRecovery(tool, p)
			mustRecovery(t, err)
			defer func() { mustRecovery(t, r.Close()) }()
			if tt.change == "before" {
				mustRecovery(t, os.Remove(VerifiedRecord(p, "1.0.0")))
				if _, _, err := r.RollbackTool(); err == nil {
					t.Fatal("unverified rollback succeeded")
				}
			} else {
				var from, to string
				var err error
				if tt.change == "ordinary" {
					from, to, err = RollbackTool(tool, p)
				} else {
					from, to, err = r.RollbackTool()
				}
				if err != nil || from != "2.0.0" || to != "1.0.0" {
					t.Fatalf("rollback = %q, %q, %v", from, to, err)
				}
				assertRecoveryLink(t, p.Link, older)
			}
			var replacement os.FileInfo
			switch tt.change {
			case "prior files", "rewrite record":
				mustRecovery(t, os.WriteFile(prior, []byte("changed"), 0o755))
				if tt.change == "rewrite record" {
					recoveryRecord(t, p, "2.0.0")
				}
			case "link record":
				record := VerifiedRecord(p, "2.0.0")
				mustRecovery(t, os.Rename(record, record+".saved"))
				mustRecovery(t, os.Symlink(record+".saved", record))
			case "same target", "foreign", "after cleanup":
				if tt.change == "after cleanup" {
					mustRecovery(t, r.Cleanup())
				}
				published, err := os.Lstat(p.Link)
				mustRecovery(t, err)
				target, attempts := "unmanaged", 1
				if tt.change != "foreign" {
					target, attempts = older, 64
				}
				for range attempts {
					mustRecovery(t, os.Remove(p.Link))
					mustRecovery(t, os.Symlink(target, p.Link))
					replacement, err = os.Lstat(p.Link)
					mustRecovery(t, err)
					if os.SameFile(published, replacement) {
						t.Fatal("publication inode was reused while receipt was live")
					}
				}
			case "at swap":
				hookBeforeLink = func() {
					mustRecovery(t, os.Remove(p.Link))
					mustRecovery(t, os.Symlink(older, p.Link))
					replacement, err = os.Lstat(p.Link)
					mustRecovery(t, err)
				}
				t.Cleanup(func() { hookBeforeLink = nil })
			case "clone":
				mustRecovery(t, os.Mkdir(filepath.Join(p.Dir, ".git"), 0o755))
			}
			err = r.Restore()
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Fatalf("restore error = %v, want %q", err, tt.err)
			}
			assertRecoveryLink(t, p.Link, map[string]string{"prior": rel, "older": older, "foreign": "unmanaged"}[tt.want])
			if replacement != nil {
				got, err := os.Lstat(p.Link)
				mustRecovery(t, err)
				if !os.SameFile(replacement, got) {
					t.Fatal("replacement was modified")
				}
			}
			if got, err := os.ReadFile(data); err != nil || string(got) != "keep" {
				t.Fatalf("settings = %q, %v", got, err)
			}
			mustRecovery(t, r.Close())
			entries, err := os.ReadDir(filepath.Dir(p.Link))
			mustRecovery(t, err)
			if len(entries) != 1 || entries[0].Name() != tool.Binary {
				t.Fatalf("unexpected bin entries: %v", entries)
			}
		})
	}
}

func assertRecoveryLink(t *testing.T, link, want string) {
	t.Helper()
	if got, err := os.Readlink(link); got != want || err != nil {
		t.Fatalf("link = %q, %v; want %q", got, err, want)
	}
}

func mustRecovery(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func recoveryVersion(t *testing.T, tool Tool, p Place, v string, verified bool) string {
	t.Helper()
	program := filepath.Join(p.Dir, v, "bin", tool.Binary)
	mustRecovery(t, os.MkdirAll(filepath.Dir(program), 0o755))
	mustRecovery(t, os.WriteFile(program, []byte(v), 0o755))
	if verified {
		recoveryRecord(t, p, v)
	}
	return program
}

func recoveryRecord(t *testing.T, p Place, v string) {
	t.Helper()
	digest, err := TreeDigest(filepath.Join(p.Dir, v))
	mustRecovery(t, err)
	record := VerifiedRecord(p, v)
	mustRecovery(t, os.MkdirAll(filepath.Dir(record), 0o755))
	mustRecovery(t, os.WriteFile(record, []byte(digest+"\n"), 0o644))
}

func TestToolRecoveryFirstInstall(t *testing.T) {
	for _, scenario := range []string{"restore absence", "restore absence after cleanup", "keep success", "ordinary install", "foreign", "clone", "failure before publication", "changed at publication"} {
		t.Run(scenario, func(t *testing.T) {
			tool, vs := studioTool(t), virtual(t)
			p := home(t, tool)
			rel := signedTool(t, vs, "1.0.0", studioTar(t, "1.0.0", ""), "")
			c := &Client{URL: "https://tool.test", HTTPSOnly: true, trust: func() (Trust, error) { return Trust{Material: vs}, nil }}
			hits := 0
			c.HTTP = &http.Client{Transport: recoveryTransport(func(req *http.Request) (*http.Response, error) {
				hits++
				w := httptest.NewRecorder()
				switch {
				case scenario == "failure before publication":
					return nil, errors.New("synthetic release failure")
				case req.URL.Path == "/repos/"+tool.Owner+"/"+tool.Repo+"/releases":
					var assets []map[string]string
					for name := range rel.assets {
						assets = append(assets, map[string]string{"name": name, "browser_download_url": c.URL + "/dl/" + name})
					}
					mustRecovery(t, json.NewEncoder(w).Encode([]map[string]any{{"tag_name": rel.tag, "assets": assets}}))
				case strings.HasPrefix(req.URL.Path, "/dl/"):
					_, err := w.Write(rel.assets[strings.TrimPrefix(req.URL.Path, "/dl/")])
					mustRecovery(t, err)
				default:
					http.NotFound(w, req)
				}
				return w.Result(), nil
			})}
			switch scenario {
			case "foreign":
				mustRecovery(t, os.MkdirAll(filepath.Dir(p.Link), 0o755))
				mustRecovery(t, os.Symlink("unmanaged", p.Link))
			case "clone":
				mustRecovery(t, os.MkdirAll(filepath.Join(p.Dir, ".git"), 0o755))
			case "changed at publication":
				hookBeforeLink = func() {
					program := filepath.Join(p.Dir, "1.0.0", "bin", tool.Binary)
					mustRecovery(t, os.WriteFile(program, []byte("edited before publication"), 0o755))
					recoveryRecord(t, p, "1.0.0")
				}
				t.Cleanup(func() { hookBeforeLink = nil })
			}
			r, err := CaptureToolRecovery(tool, p)
			mustRecovery(t, err)
			defer func() { mustRecovery(t, r.Close()) }()
			var res ToolResult
			if scenario == "ordinary install" {
				res, err = c.InstallTool(context.Background(), tool, p, "1.0.0", false)
			} else {
				res, err = r.InstallTool(context.Background(), c, "1.0.0")
			}
			switch scenario {
			case "failure before publication":
				if err == nil || !strings.Contains(err.Error(), "synthetic release failure") {
					t.Fatalf("install error = %v", err)
				}
			case "changed at publication":
				if err == nil || !strings.Contains(err.Error(), "release is not verified") {
					t.Fatalf("install error = %v, want verification refusal", err)
				}
			default:
				mustRecovery(t, err)
				want := map[string]ToolStatus{"foreign": ToolForeign, "clone": ToolDevelopment}[scenario]
				if want == "" {
					want = ToolInstalled
				}
				if res.Status != want {
					t.Fatalf("install status = %q, want %q", res.Status, want)
				}
			}
			if scenario == "restore absence after cleanup" {
				mustRecovery(t, r.Cleanup())
			}
			if scenario != "keep success" {
				mustRecovery(t, r.Restore())
			}
			mustRecovery(t, r.Close())
			switch scenario {
			case "foreign":
				assertRecoveryLink(t, p.Link, "unmanaged")
			case "keep success", "ordinary install":
				assertRecoveryLink(t, p.Link, filepath.Join(p.Dir, "1.0.0", "bin", tool.Binary))
			default:
				if _, err := os.Lstat(p.Link); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected absent link, got %v", err)
				}
			}
			in := tool.Installed(p)
			if (scenario == "foreign" || scenario == "clone") && hits != 0 {
				t.Fatalf("unowned tool requested %d releases/assets", hits)
			}
			if scenario == "clone" && !in.Dev || (scenario == "keep success" || scenario == "ordinary install") && !in.Verified ||
				strings.HasPrefix(scenario, "restore absence") && (len(in.Kept) != 1 || in.Kept[0] != "1.0.0") {
				t.Fatalf("installation state = %+v", in)
			}
		})
	}
}

type recoveryTransport func(*http.Request) (*http.Response, error)

func (f recoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestToolRecoveryRevalidatesAtPublication(t *testing.T) {
	for _, phase := range []string{"rollback", "restore"} {
		t.Run(phase, func(t *testing.T) {
			tool := Tool{Binary: "fixture"}
			p := tool.PlaceIn(t.TempDir())
			older := recoveryVersion(t, tool, p, "1.0.0", true)
			prior := recoveryVersion(t, tool, p, "2.0.0", true)
			bin := filepath.Dir(p.Link)
			mustRecovery(t, os.MkdirAll(bin, 0o755))
			mustRecovery(t, os.Symlink(prior, p.Link))
			r, err := CaptureToolRecovery(tool, p)
			mustRecovery(t, err)
			defer func() { mustRecovery(t, r.Close()) }()

			target, version, active := older, "1.0.0", prior
			if phase == "restore" {
				_, _, err := r.RollbackTool()
				mustRecovery(t, err)
				target, version, active = prior, "2.0.0", older
			}
			hookBeforeLink = func() {
				mustRecovery(t, os.WriteFile(target, []byte("edited before publication"), 0o755))
				// A matching replacement record does not authorize this change.
				recoveryRecord(t, p, version)
			}
			t.Cleanup(func() { hookBeforeLink = nil })
			if phase == "restore" {
				err = r.Restore()
				want := "cannot restore " + p.Link + ": prior release is not verified: 2.0.0"
				if err == nil || err.Error() != want {
					t.Fatalf("restore = %v, want %q", err, want)
				}
			} else {
				_, _, err = r.RollbackTool()
				if err == nil || !strings.Contains(err.Error(), "release is not verified") {
					t.Fatalf("rollback = %v, want verification refusal", err)
				}
				mustRecovery(t, r.Restore()) // No link was published.
			}
			assertRecoveryLink(t, p.Link, active)
			mustRecovery(t, r.Close())
			entries, err := os.ReadDir(bin)
			mustRecovery(t, err)
			if len(entries) != 1 {
				t.Fatalf("unexpected bin entries: %v", entries)
			}
		})
	}
}

func TestToolRecoveryReportsOwnedCleanupFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires effective permission restrictions")
	}
	tool := Tool{Binary: "fixture"}
	p := tool.PlaceIn(t.TempDir())
	recoveryVersion(t, tool, p, "1.0.0", true)
	prior := recoveryVersion(t, tool, p, "2.0.0", true)
	bin := filepath.Dir(p.Link)
	mustRecovery(t, os.MkdirAll(bin, 0o755))
	mustRecovery(t, os.Symlink(prior, p.Link))
	r, err := CaptureToolRecovery(tool, p)
	mustRecovery(t, err)
	defer func() { mustRecovery(t, r.Close()) }()
	hookBeforeLink = func() { mustRecovery(t, os.Chmod(bin, 0o555)) }
	t.Cleanup(func() {
		hookBeforeLink = nil
		mustRecovery(t, os.Chmod(bin, 0o755))
	})
	_, _, opErr := r.RollbackTool()
	closeErr := r.Close()
	mustRecovery(t, os.Chmod(bin, 0o755))
	assertRecoveryLink(t, p.Link, prior)
	matches, err := filepath.Glob(filepath.Join(bin, ".fixture.jhon-*.tmp"))
	mustRecovery(t, err)
	if len(matches) != 1 {
		t.Fatalf("staged paths = %v, want one", matches)
	}
	tmp, held := matches[0], matches[0]+".held"
	for _, path := range []string{tmp, held} {
		if _, err := os.Readlink(path); err != nil {
			t.Fatalf("retained %s: %v", path, err)
		}
	}
	if !errors.Is(opErr, os.ErrPermission) || !strings.Contains(opErr.Error(), tmp+":") || strings.Contains(opErr.Error(), "nothing was changed") {
		t.Errorf("rollback error = %v; want permission error naming %s without unchanged claim", opErr, tmp)
	}
	if !errors.Is(closeErr, os.ErrPermission) || !strings.Contains(closeErr.Error(), held+":") {
		t.Errorf("close error = %v; want permission error naming %s", closeErr, held)
	}
}

func TestToolRecoveryLeavesReplacementStagingEntry(t *testing.T) {
	tool := Tool{Binary: "fixture"}
	p := tool.PlaceIn(t.TempDir())
	recoveryVersion(t, tool, p, "1.0.0", true)
	prior := recoveryVersion(t, tool, p, "2.0.0", true)
	bin := filepath.Dir(p.Link)
	mustRecovery(t, os.MkdirAll(bin, 0o755))
	mustRecovery(t, os.Symlink(prior, p.Link))
	r, err := CaptureToolRecovery(tool, p)
	mustRecovery(t, err)
	defer func() { mustRecovery(t, r.Close()) }()

	var replaced string
	hookBeforeLink = func() {
		matches, err := filepath.Glob(filepath.Join(bin, ".fixture.jhon-*.tmp"))
		mustRecovery(t, err)
		if len(matches) != 1 {
			t.Fatalf("staged paths = %v, want one", matches)
		}
		replaced = matches[0]
		mustRecovery(t, os.Remove(replaced))
		mustRecovery(t, os.Symlink("manual", replaced))
	}
	t.Cleanup(func() { hookBeforeLink = nil })
	_, _, err = r.RollbackTool()
	if err == nil || !strings.Contains(err.Error(), replaced+":") || strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("rollback error = %v; want an explicit report for %s", err, replaced)
	}
	mustRecovery(t, r.Close())
	assertRecoveryLink(t, p.Link, prior)
	assertRecoveryLink(t, replaced, "manual")
	if _, err := os.Lstat(replaced + ".held"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("owned receipt should be gone: %v", err)
	}
}
