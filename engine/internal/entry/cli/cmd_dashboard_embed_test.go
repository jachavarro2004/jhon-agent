package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// TestMain dispatches these subprocess arguments through the public CLI. Its
// fixture points HOME, XDG and JHON paths at home. No Node, checkout or
// installed dashboard is available to either command.
func embeddedDashboardCLI(t *testing.T) (string, func(...string) *exec.Cmd) {
	t.Helper()
	home := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return home, func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = home
		cmd.Env = []string{"JHON_DASHBOARD_TEST_HOME=" + home, "PATH=" + filepath.Join(home, "empty-path"), "TMPDIR=" + home}
		return cmd
	}
}

func TestEmbeddedDashboardCLI(t *testing.T) {
	_, command := embeddedDashboardCLI(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	port := strings.TrimPrefix(addr, "127.0.0.1:")
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	server := command("dashboard", "--port", port)
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	server.Stderr = &stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if server.ProcessState == nil {
			_ = server.Process.Signal(syscall.SIGTERM)
			_ = server.Wait()
		}
	})
	base := "http://" + addr
	out := bufio.NewScanner(stdout)
	if want := "jhon dashboard: " + base + "/  (Ctrl-C stops it)"; !out.Scan() || out.Text() != want {
		t.Fatalf("readiness = %q (%v), want %q", out.Text(), out.Err(), want)
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
	t.Cleanup(client.CloseIdleConnections)
	for _, c := range []struct {
		method, path, typ, body string
		status                  int
		exact                   bool
	}{
		{"GET", "/", "text/html", "<!doctype html><html", 200, false},
		{"GET", "/app.css", "text/css", "--accent-soft", 200, false},
		{"GET", "/app.js", "text/javascript", "function verdictOf", 200, false},
		{"GET", "/palette.css", "text/css", "--frame-soft:", 200, false},
		{"GET", "/api/sessions", "application/json", "[]", 200, true},
		{"GET", "/dist/index.html", "text/plain", "not found\n", 404, true},
		{"GET", "/package.json", "text/plain", "not found\n", 404, true},
		{"POST", "/", "text/plain", "GET only\n", 405, true},
	} {
		t.Run(c.method+c.path, func(t *testing.T) {
			req, err := http.NewRequest(c.method, base+c.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != c.status || res.Header.Get("Content-Type") != c.typ+"; charset=utf-8" ||
				res.Header.Get("X-Jhon-Dashboard") != "1" || res.Header.Get("Cache-Control") != "no-store" ||
				res.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("response = HTTP %d, %v; want HTTP %d and dashboard headers (%s)", res.StatusCode, res.Header, c.status, c.typ)
			}
			if c.exact && string(body) != c.body || !strings.Contains(string(body), c.body) {
				t.Errorf("response body does not match %q (first 120 bytes: %.120q)", c.body, body)
			}
		})
	}
	if err := server.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if out.Scan() || out.Err() != nil {
		t.Errorf("unexpected stdout after readiness: %q (%v)", out.Text(), out.Err())
	}
	if err := server.Wait(); err != nil || stderr.Len() != 0 {
		t.Errorf("server stop = (%v, %q), want exit 0 and empty stderr", err, stderr.String())
	}
}

func TestEmbeddedAuditHTMLCLI(t *testing.T) {
	home, command := embeddedDashboardCLI(t)
	// The auditor still reads its ordinary contract data from the release.
	if err := os.CopyFS(filepath.Join(home, "prose", "contracts"), os.DirFS(filepath.Join(support.Root(), "prose", "contracts"))); err != nil {
		t.Fatal(err)
	}
	const id = "abc12345-0000"
	transcript := []byte(`{"type":"user","version":"2.1.280","sessionId":"` + id + `","uuid":"00000000-0000-4000-8000-000000000001","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"A synthetic audit"}}` + "\n")
	path := filepath.Join(home, id+".jsonl")
	if err := os.WriteFile(path, transcript, 0o600); err != nil {
		t.Fatal(err)
	}
	// Disabling the server must not disable the standalone audit export.
	if err := os.WriteFile(filepath.Join(home, "settings.toml"), []byte("[components]\ndashboard = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := command("audit", path, "--html")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	page := string(b)
	if err != nil || stderr.Len() != 0 {
		_, report, _ := strings.Cut(page, `<script type="application/json" id="report">`)
		report, _, _ = strings.Cut(report, "</script>")
		t.Fatalf("audit --html = (%v, %q), want exit 0 and empty stderr; report: %s", err, stderr.String(), report)
	}
	for _, marker := range []string{"<!doctype html><html", "<style>", "--frame-soft:", `<script type="module">`, "function verdictOf"} {
		if !strings.Contains(page, marker) {
			t.Errorf("offline page is missing %q", marker)
		}
	}
	if regexp.MustCompile(`<(script|link)[^>]+(src|href)=`).MatchString(page) {
		t.Error("offline page has a linked stylesheet or script")
	}
	decode := func(name string, v any) string {
		t.Helper()
		start := `<script type="application/json" id="` + name + `">`
		_, tail, found := strings.Cut(page, start)
		payload, _, closed := strings.Cut(tail, "</script>")
		if !found || !closed {
			t.Fatalf("missing inline %s JSON", name)
		}
		if err := json.Unmarshal([]byte(payload), v); err != nil {
			t.Fatalf("inline %s JSON: %v", name, err)
		}
		return payload
	}
	var session struct{ Session struct{ ID string } }
	decode("session", &session)
	if session.Session.ID != id {
		t.Errorf("inline session id = %q, want %q", session.Session.ID, id)
	}
	var report struct {
		OK     bool
		Status string
	}
	embeddedReport := decode("report", &report)
	if !report.OK || report.Status != "nothing-to-audit" {
		t.Errorf("inline report = %+v, want a successful empty audit", report)
	}
	t.Run("JSON output still reports the same audit", func(t *testing.T) {
		cmd := command("audit", path, "--json")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || stderr.Len() != 0 {
			t.Fatalf("audit --json = (%v, %q), want exit 0 and empty stderr", err, stderr.String())
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, out); err != nil || compact.String() != embeddedReport {
			t.Errorf("audit --json differs from the inline report: %v; stdout: %s", err, out)
		}
	})
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, transcript) {
		t.Errorf("audit changed the transcript: %q (%v)", after, err)
	}
}
