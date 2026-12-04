package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T328 (L324): the audit counts how often a merge is refused for a missing
// RED before GREEN, read from the refusal's own words: a `jhon deliver
// check <change> --action merge` that says not ready with a reason naming
// the RED before GREEN not on record (the change's, or a member's). A
// merge not ready for another reason, a ready one, and a deploy's check are
// not counted; a call given twice is counted once.
func TestT328AuditCountsTheMergesRefusedForNoRed(t *testing.T) {
	t.Parallel()
	head := "head    1111111111111111111111111111111111111111  tree 2222222222222222222222222222222222222222\ntested  none  tree none\nrisk    medium\n"
	results := []string{
		// Counted: the change's own RED before GREEN, a member's, and the JSON form.
		"Exit code 1\nmerge  not ready\n" + head + "  - this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): run `jhon executions run c1 --affected <base>` …",
		"merge  not ready\n" + head + "  - this change alters behaviour in /work/lib, a member of the workspace of /work/p, and the primary's change c1, which the member's branch names, has no RED before GREEN on record (LDD, contracts/ldd.md, TDD always): …",
		`{"ready":false,"action":"merge","artifact":null,"reasons":["this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): …"]}`,
		// Not counted.
		"merge  not ready\n" + head + "  - HEAD's tree is not the tested tree: 1 path(s) differ (a.go); test this revision",
		"merge  ready\n" + head,
		"deploy  not ready\n" + head + "  - this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): …",
		`{"ready":true,"action":"merge","artifact":null,"reasons":[]}`,
	}
	var lines []string
	line := func(v map[string]any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	base := map[string]any{"isSidechain": false, "userType": "external", "entrypoint": "cli", "cwd": "/work/p", "sessionId": "33333333-0000-4000-8000-000000000328", "version": "2.1.310", "gitBranch": "c1"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	line(with(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "<user request elided>"}, "uuid": "00000000-0000-4000-8000-000000328000", "timestamp": "2026-12-03T10:00:00.000Z"}))
	for i, text := range results {
		id := "toolu_t328_" + string(rune('a'+i))
		line(with(map[string]any{"type": "assistant", "message": map[string]any{"id": "msg_" + id, "role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "jhon deliver check c1 --action merge"}}}},
			"uuid": "00000000-0000-4000-8000-0000003281" + string(rune('0'+i)) + "0", "timestamp": "2026-12-03T10:00:01.000Z"}))
		line(with(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": text}}},
			"uuid": "00000000-0000-4000-8000-0000003281" + string(rune('0'+i)) + "1", "timestamp": "2026-12-03T10:00:02.000Z"}))
	}
	home := t.TempDir()
	// The same session in two project folders: its calls count once.
	var main string
	for _, folder := range []string{"-work-p", "-work-q"} {
		dir := filepath.Join(home, ".claude", "projects", folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		main = filepath.Join(dir, "33333333-0000-4000-8000-000000000328.jsonl")
		if err := os.WriteFile(main, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"HOME=" + home, "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state")}

	// One session: the JSON key and the human line.
	r := audit(t, []string{main, "--json"}, env...)
	equal(t, get(parse(t, r.Stdout), "friction", "merges_refused_no_red"), 3.0, r.Stderr)
	if out := audit(t, []string{main}, env...).Stdout; !strings.Contains(out, "\n  friction  merges refused for no RED before GREEN 3\n") {
		t.Errorf("no merges line in:\n%s", out)
	}

	// Every session: each call once.
	r = audit(t, []string{"--all", "--since", "2026-12-01", "--json"}, env...)
	equal(t, r.Code, 0, r.Stderr)
	equal(t, get(parse(t, r.Stdout), "friction", "merges_refused_no_red"), 3.0)
	human := audit(t, []string{"--all", "--since", "2026-12-01"}, env...)
	equal(t, human.Code, 0, human.Stderr)
	if !strings.Contains(human.Stdout, "\n  merges refused for no RED before GREEN 3\n") {
		t.Errorf("no merges line in:\n%s", human.Stdout)
	}
}
