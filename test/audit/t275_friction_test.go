package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T275: `jhon audit --all` counts what the guards did to the calls of
// every session read, as the phase gate counts it (T270, counting rule 2):
// each call once (a resumed copy is "repeated"), Jhon's own folders left
// out, per 100 tool results; and the calls a mode let through by class,
// from the modes' log.
func TestT275AuditAllCountsTheFrictionAsThePhaseGate(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	claude := filepath.Dir(mainOf(t, "friction-claude"))
	for _, folder := range []string{"-work-p", "-work-q", "-home-u-src-jhon-agent"} {
		if err := os.CopyFS(filepath.Join(home, ".claude", "projects", folder), os.DirFS(claude)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.CopyFS(filepath.Join(home, ".pi", "jhon", "sessions", "--work-p--"), os.DirFS(filepath.Dir(mainOf(t, "friction-pi")))); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(home, ".local", "state")
	modes := filepath.Join(state, "jhon", "modes")
	if err := os.MkdirAll(modes, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modes, "allowed.jsonl"), []byte(`{"at":"2026-11-20T10:00:05Z","mode":"yolo","root":"/work/p","class":"push","what":"git push origin main","guard":"safety-guard"}`+"\n"+
		`{"at":"2026-11-20T10:00:06Z","mode":"super-yolo","root":"/work/p","class":"destroy","what":"rm -rf build","guard":"safety-guard"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "XDG_STATE_HOME=" + state}
	r := audit(t, []string{"--all", "--since", "2026-11-01", "--json"}, env...)
	equal(t, r.Code, 0, r.Stderr)
	j := parse(t, r.Stdout)
	f := get(j, "friction")
	for k, want := range map[string]any{"counting": 2.0, "sessions": 2.0, "tool_results": 18.0, "stops": 7.0, "per_100": 38.889, "routing": 1.0} {
		equal(t, get(f, k), want, k)
	}
	equal(t, js(t, get(f, "per_guard")), `{"hook-timeout":3,"safety-guard":2,"sandbox":2}`)
	equal(t, js(t, get(f, "per_class", "hook timeout")), `{"per_100":11.111,"stops":2}`)
	equal(t, js(t, get(f, "left_out", "jhon")), `{"per_100":44.444,"sessions":1,"stops":4,"tool_results":9}`)
	equal(t, js(t, get(f, "left_out", "repeated")), `{"per_100":44.444,"sessions":1,"stops":4,"tool_results":9}`)
	equal(t, js(t, get(f, "per_runtime", "pi")), `{"per_100":33.333,"sessions":1,"stops":3,"tool_results":9}`)
	rows := map[string]float64{}
	for _, row := range get(f, "rows").([]any) {
		by, _ := get(row, "by").(string)
		rows[get(row, "kind").(string)+"|"+by+"|"+get(row, "class").(string)] = get(row, "count").(float64)
	}
	for k, n := range map[string]float64{"note|route-guard|delivery": 2, "note|mode|allowed by mode": 2, "allowed|yolo|push": 1, "allowed|super-yolo|push": 1,
		"ask||destroy": 2, "ask||push": 1, "timeout|pre-tool|runtime": 1, "timeout|safety-guard|git stall": 1} {
		equal(t, rows[k], n, k)
	}
	// The baseline's terms: the stops as the phase gate's classify counts
	// them (it misses the watchdog's refusal naming git and the git stall),
	// its sessions as files, and the known differences.
	equal(t, get(f, "baseline", "stops_as_t270"), 5.0)
	equal(t, get(f, "baseline", "per_100_as_t270"), 27.778)
	equal(t, get(f, "baseline", "files_of_counted_sessions"), 2.0)
	equal(t, len(get(f, "baseline", "differences").([]any)), 6)
	equal(t, js(t, get(j, "mode_allowed_by_class")), `{"destroy":1,"push":1}`)
	// PRESERVE: the modes' count by mode is as it was.
	equal(t, js(t, get(j, "mode_allowed")), `{"super-yolo":1,"yolo":1}`)

	human := audit(t, []string{"--all", "--since", "2026-11-01"}, env...)
	equal(t, human.Code, 0, human.Stderr)
	match(t, human.Stdout, `(?m)^guard friction in every session since 2026-11-01, counted as the phase gate counts it \(rule 2: `)
	for _, line := range []string{
		"  18 tool result(s)  stops 7 (38.889 per 100)  writer routing 1",
		"  timeout   safety-guard  git stall  1  (5.556 per 100)",
		"  left out: bridge_copy 0 result(s), 0 stop(s); bridge_mirror 0 result(s), 0 stop(s); jhon 9 result(s), 4 stop(s); repeated 9 result(s), 4 stop(s); scratch 0 result(s), 0 stop(s)",
		"  allowed by mode, by class: 1 (destroy), 1 (push)",
		"  baseline (the phase gate's counter, T270): stops as it counts them 5 (27.778 per 100); the transcript files of the sessions counted (it counts files as sessions): 2; known differences:",
		"  allowed by mode: 1 (yolo), 1 (super-yolo)",
	} {
		if !strings.Contains(human.Stdout, line+"\n") {
			t.Errorf("no line %q in:\n%s", line, human.Stdout)
		}
	}
}
