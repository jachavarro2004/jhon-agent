package dashboard

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
)

// T58b O3 (L1167): /api/integrations is one row per manifest, by order, and
// degrades: an integration that is off, or on but unreachable, is a row
// saying so with its reason and no numbers, never an error answer.

// integrationsAt serves /api/integrations under the settings text, with
// the binaries found as onPath says and the remote probe answering probe;
// asked counts the probes.
func integrationsAt(t *testing.T, settingsText string, onPath map[string]bool, probe error, route string) (response, int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.WriteFile(path, []byte(settingsText), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_SETTINGS", path)
	savedLook, savedProbe := lookPath, probeRemote
	t.Cleanup(func() { lookPath, probeRemote = savedLook, savedProbe })
	lookPath = func(bin string) (string, error) {
		if onPath[bin] {
			return "/bin/" + bin, nil
		}
		return "", errors.New("not found")
	}
	asked := 0
	probeRemote = func(string) error { asked++; return probe }
	s := serve(t, memoryProjects(t))
	r := s.get(t, route, "GET")
	return r, asked
}

func engramStats(t *testing.T, status int) {
	engram(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stats" || status != 200 {
			http.Error(w, "boom", status)
			return
		}
		w.Write([]byte(`{"total_observations":12}`))
	})
}

func TestIntegrationsOffShowsItsReasonAndNoNumbers(t *testing.T) {
	engramStats(t, 200)
	r, asked := integrationsAt(t, "schema = 1\n\n[integrations]\ncontext7 = false\n", map[string]bool{"engram": true}, nil, "/api/integrations?probe=1")
	want := `[{"name":"engram","display":"Engram","required":true,"state":"on","reason":"","numbers":{"observations":12}},` +
		`{"name":"codegraph","display":"CodeGraph","required":true,"state":"unavailable","reason":"codegraph is not on PATH","numbers":null},` +
		`{"name":"context7","display":"Context7","required":false,"state":"off","reason":"integrations.context7 = false","numbers":null},` +
		`{"name":"m365","display":"Microsoft 365","required":false,"state":"off","reason":"claude_code.connectors = false","numbers":null},` +
		`{"name":"studio","display":"jhon-studio","required":false,"state":"off","reason":"integrations.studio = false","numbers":null}]`
	if r.status != 200 || r.typ != "application/json; charset=utf-8" || r.body != want || asked != 0 {
		t.Errorf("asked %d, %d %s\n got %s\nwant %s", asked, r.status, r.typ, r.body, want)
	}
}

func TestIntegrationsUnreachableShowsItsReasonAndNoNumbers(t *testing.T) {
	engramStats(t, 500)
	on := "schema = 1\n\n[claude_code]\nconnectors = true\n"
	paths := map[string]bool{"engram": true, "codegraph": true}
	r, asked := integrationsAt(t, on, paths, errors.New("HTTP 503"), "/api/integrations?probe=1")
	want := `[{"name":"engram","display":"Engram","required":true,"state":"unavailable","reason":"Engram does not answer: /stats answered 500","numbers":null},` +
		`{"name":"codegraph","display":"CodeGraph","required":true,"state":"on","reason":"","numbers":null},` +
		`{"name":"context7","display":"Context7","required":false,"state":"unavailable","reason":"https://mcp.context7.com/mcp: HTTP 503","numbers":null},` +
		`{"name":"m365","display":"Microsoft 365","required":false,"state":"on","reason":"","numbers":null},` +
		`{"name":"studio","display":"jhon-studio","required":false,"state":"off","reason":"integrations.studio = false","numbers":null}]`
	if r.status != 200 || r.body != want || asked != 1 {
		t.Errorf("asked %d, %d\n got %s\nwant %s", asked, r.status, r.body, want)
	}
	// Without ?probe=1 the hosted endpoint is never asked (doctor's rule).
	r, asked = integrationsAt(t, on, paths, errors.New("HTTP 503"), "/api/integrations")
	if want := `{"name":"context7","display":"Context7","required":false,"state":"on","reason":"not asked: ?probe=1 asks https://mcp.context7.com/mcp","numbers":null}`; r.status != 200 || asked != 0 || !contains(r.body, want) {
		t.Errorf("unprobed: asked %d, %d %s", asked, r.status, r.body)
	}
}

// A fixture set's extra optional integration is a row like the shipped ones.
func TestIntegrationsRowsFollowTheManifests(t *testing.T) {
	engramStats(t, 200)
	extra := integrations.Manifest{Name: "docsfixture", Display: "Docs Fixture", Kind: "mcp-http", Order: 9, Setting: "integrations.docsfixture",
		Default: true, WhenOff: "render", Capabilities: []string{"docsfixture"}}
	t.Cleanup(integrations.Use(append(integrations.All(), extra)))
	r, _ := integrationsAt(t, "schema = 1\n\n[integrations]\ndocsfixture = false\n", map[string]bool{"engram": true, "codegraph": true}, nil, "/api/integrations")
	if want := `{"name":"docsfixture","display":"Docs Fixture","required":false,"state":"off","reason":"integrations.docsfixture = false","numbers":null},`; r.status != 200 || !contains(r.body, want) {
		t.Errorf("%d %s", r.status, r.body)
	}
}

// odd/tasks/jhon-studio.md S3: jhon-studio's row is off by default (above);
// on, it is unavailable while its program is not on PATH, and on once it is.
func TestIntegrationsStudioRowFollowsItsSettingAndProgram(t *testing.T) {
	engramStats(t, 200)
	on := "schema = 1\n\n[integrations]\nstudio = true\n"
	paths := map[string]bool{"engram": true, "codegraph": true}
	r, _ := integrationsAt(t, on, paths, nil, "/api/integrations")
	if want := `{"name":"studio","display":"jhon-studio","required":false,"state":"unavailable","reason":"jhon-studio is not on PATH","numbers":null}]`; r.status != 200 || !contains(r.body, want) {
		t.Errorf("on, not on PATH: %d %s", r.status, r.body)
	}
	paths["jhon-studio"] = true
	r, _ = integrationsAt(t, on, paths, nil, "/api/integrations")
	if want := `{"name":"studio","display":"jhon-studio","required":false,"state":"on","reason":"","numbers":null}]`; r.status != 200 || !contains(r.body, want) {
		t.Errorf("on: %d %s", r.status, r.body)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// T58c J3 (L1193): Engram's reason is its failure text on one line, whatever
// that text is: an empty one or one with no newline neither panics nor
// fails the route.
func TestIntegrationsEngramReasonOfAnyFailureText(t *testing.T) {
	engramStats(t, 500)
	saved := failureText
	t.Cleanup(func() { failureText = saved })
	for text, reason := range map[string]string{"": "", "boom": "boom", "boom\n": "boom"} {
		failureText = func(error) string { return text }
		r, _ := integrationsAt(t, "schema = 1\n", map[string]bool{"engram": true, "codegraph": true}, nil, "/api/integrations")
		want := `{"name":"engram","display":"Engram","required":true,"state":"unavailable","reason":"` + reason + `","numbers":null}`
		if r.status != 200 || !contains(r.body, want) {
			t.Errorf("failure text %q: %d %s\nwant %s", text, r.status, r.body, want)
		}
	}
}

// T58c J5 (L1193): settings that cannot be read leave every optional
// integration off, saying so, and the required ones as they are.
func TestIntegrationsUnreadableSettingsTurnTheOptionalOnesOff(t *testing.T) {
	engramStats(t, 200)
	r, asked := integrationsAt(t, "schema = 1\n\n[integrations\n", map[string]bool{"engram": true, "codegraph": true}, nil, "/api/integrations?probe=1")
	want := `[{"name":"engram","display":"Engram","required":true,"state":"on","reason":"","numbers":{"observations":12}},` +
		`{"name":"codegraph","display":"CodeGraph","required":true,"state":"on","reason":"","numbers":null},` +
		`{"name":"context7","display":"Context7","required":false,"state":"off","reason":"the settings cannot be read, so it is off","numbers":null},` +
		`{"name":"m365","display":"Microsoft 365","required":false,"state":"off","reason":"the settings cannot be read, so it is off","numbers":null},` +
		`{"name":"studio","display":"jhon-studio","required":false,"state":"off","reason":"the settings cannot be read, so it is off","numbers":null}]`
	if r.status != 200 || r.body != want || asked != 0 {
		t.Errorf("asked %d, %d\n got %s\nwant %s", asked, r.status, r.body, want)
	}
}
