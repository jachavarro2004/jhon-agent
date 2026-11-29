package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T286 S2 item 3: `jhon audit` reads the bridge's record (bridge.jsonl in
// Jhon's state folder) and lists, for the session, the calls the bridge
// took while one of its commands ran in its project: the tool, its
// subcommand words, and its exit or what refused it; never an option, a
// value or an argument. A call outside every command of the session, or in
// another project, is not the session's.
func TestT286AuditListsTheSessionsBridgedCalls(t *testing.T) {
	state := t.TempDir()
	proj := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitRepo(t, proj)
	if real, err := filepath.EvalSymlinks(proj); err == nil {
		proj = real
	}
	other := filepath.Join(t.TempDir(), "q")
	common := map[string]any{"userType": "external", "entrypoint": "cli", "cwd": proj, "sessionId": session, "version": "2.1.280", "isSidechain": false, "parentUuid": nil}
	entry := func(n int, typ string, at string, content any) string {
		return js(t, with(map[string]any{"type": typ, "uuid": "u-" + itoa(n), "timestamp": at, "message": map[string]any{"role": typ, "content": content}}, common))
	}
	transcript := strings.Join([]string{
		js(t, with(map[string]any{"type": "user", "uuid": "u-0", "timestamp": iso(0), "origin": map[string]any{"kind": "human"}, "message": map[string]any{"role": "user", "content": "deploy it"}}, common)),
		entry(1, "assistant", iso(10), []any{map[string]any{"type": "tool_use", "id": "toolu_b1", "name": "Bash", "input": map[string]any{"command": "sh deploy.sh"}}}),
		entry(2, "user", iso(60), []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_b1", "content": "done"}}),
		entry(3, "assistant", iso(70), []any{map[string]any{"type": "text", "text": "Deployed."}}),
	}, "\n") + "\n"
	dir := t.TempDir()
	main := filepath.Join(dir, session+".jsonl")
	if err := os.WriteFile(main, []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	records := []string{
		// Inside the command, in its project: one that ran, one refused.
		`{"at":"` + iso(30) + `","started":"` + iso(20) + `","root":"` + proj + `","run":7,"tool":"aws","call":["s3","sync","--profile"],"cwd":"` + proj + `","ran":true,"exit":0,"duration_ms":10000,"mode":"normal","profile":"prod","credentials":2}`,
		`{"at":"` + iso(40) + `","started":"` + iso(40) + `","root":"` + proj + `","run":7,"tool":"aws","call":["cloudformation","delete-stack","--stack-name"],"cwd":"` + proj + `","ran":false,"refused":"safety-guard","mode":"normal"}`,
		// After the command ended, and in another project during it.
		`{"at":"` + iso(65) + `","started":"` + iso(64) + `","root":"` + proj + `","run":8,"tool":"aws","call":["s3","ls"],"cwd":"` + proj + `","ran":true,"exit":0,"duration_ms":1000}`,
		`{"at":"` + iso(30) + `","started":"` + iso(25) + `","root":"` + other + `","run":9,"tool":"aws","call":["s3","rb"],"cwd":"` + other + `","ran":true,"exit":0,"duration_ms":5000}`,
	}
	if err := os.MkdirAll(filepath.Join(state, "jhon"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "jhon", "bridge.jsonl"), []byte(strings.Join(records, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := audit(t, []string{main, "--json"}, "XDG_STATE_HOME="+state)
	got := get(parse(t, r.Stdout), "bridged")
	// js writes a map's keys in order.
	want := `[{"at":"` + iso(30) + `","call":["s3","sync"],"credentials":2,"exit":0,"profile":"prod","ran":true,"tool":"aws"},{"at":"` + iso(40) + `","call":["cloudformation","delete-stack"],"ran":false,"refused":"safety-guard","tool":"aws"}]`
	if js(t, got) != want {
		t.Errorf("--json bridged: %s\nwant %s\n(stdout %s, stderr %s)", js(t, got), want, r.Stdout, r.Stderr)
	}
	r = audit(t, []string{main}, "XDG_STATE_HOME="+state)
	for _, line := range []string{"  bridged  " + iso(30) + "  aws s3 sync  credentials for profile prod handed 2 times  exit 0", "  bridged  " + iso(40) + "  aws cloudformation delete-stack  refused (safety-guard)"} {
		if !strings.Contains(r.Stdout, line+"\n") {
			t.Errorf("the report lacks %q:\n%s", line, r.Stdout)
		}
	}
	if strings.Contains(r.Stdout, "--profile") || strings.Contains(r.Stdout, "--stack-name") || strings.Contains(r.Stdout, " s3 ls") || strings.Contains(r.Stdout, "s3 rb") {
		t.Errorf("the report holds an option or another session's call:\n%s", r.Stdout)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
