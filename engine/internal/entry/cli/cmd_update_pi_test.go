package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

// failingRelease serves release 0.2.0 whose every asset is a checksum line
// that matches nothing: a fetch fails at the checksum, after Pi is set, and
// installs nothing.
func failingRelease(t *testing.T) *httptest.Server {
	t.Helper()
	name := release.ArtifactName("0.2.0", runtime.GOARCH)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			var assets []map[string]string
			for _, n := range []string{name, name + ".sha256", name + ".sigstore.json"} {
				assets = append(assets, map[string]string{"name": n, "browser_download_url": srv.URL + "/" + n})
			}
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.2.0", "assets": assets})
			return
		}
		w.Write([]byte(strings.Repeat("0", 64) + "  " + name + "\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// piSetting writes a settings file with runtimes.pi on, as JHON_SETTINGS,
// and returns the value it wrote.
func piSetting(t *testing.T, on bool) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "settings.toml")
	v := "false"
	if on {
		v = "true"
	}
	if err := os.WriteFile(file, []byte("schema = 1\n\n[runtimes]\npi = "+v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_SETTINGS", file)
	return v
}

// T233 S31, S39: the update screens and setup's updater fetch with pi as
// the settings say, as the plain update does.
func TestTheTUIUpdaterFetchesWithPiAsTheSettingsSay(t *testing.T) {
	srv := failingRelease(t)
	for _, on := range []bool{true, false} {
		v := piSetting(t, on)
		u := &tuiUpdater{c: &update.Client{URL: srv.URL + "/latest", HTTP: srv.Client(), Arch: runtime.GOARCH, Current: "0.1.0", Pi: !on}, r: release.Roots{Share: t.TempDir()}}
		if _, err := u.Latest(); err != nil {
			t.Fatal(err)
		}
		u.close()
		if u.c.Pi != on {
			t.Errorf("runtimes.pi = %s: the updater's client has Pi %t", v, u.c.Pi)
		}
	}
}

// T233 S39: the plain update and --json (updatePlain) fetch with pi as the
// settings say.
func TestThePlainUpdateFetchesWithPiAsTheSettingsSay(t *testing.T) {
	srv := failingRelease(t)
	for _, on := range []bool{true, false} {
		v := piSetting(t, on)
		c := &update.Client{URL: srv.URL + "/latest", HTTP: srv.Client(), Arch: runtime.GOARCH, Current: "0.1.0", Pi: !on}
		if code := updatePlain(release.Roots{Share: t.TempDir()}, c, false, false); code != 1 {
			t.Fatalf("updatePlain = %d; want 1 (the checksum fails)", code)
		}
		if c.Pi != on {
			t.Errorf("runtimes.pi = %s: the plain update's client has Pi %t", v, c.Pi)
		}
	}
}
