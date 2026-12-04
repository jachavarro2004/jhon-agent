package audit

import (
	"os"
	"path/filepath"
	"testing"
)

// archiveCall is a main-thread `jhon archive` call at second at and its
// result: what the command printed, and whether it failed.
func archiveCall(id string, at int, command, result string, failed bool) []step {
	common := map[string]any{"userType": "external", "cwd": root, "sessionId": session, "version": "2.1.280", "parentUuid": nil, "isSidechain": false}
	return []step{
		rawStep(with(common, map[string]any{"type": "assistant", "uuid": "b-" + id, "timestamp": iso(at),
			"message": map[string]any{"role": "assistant", "id": "msg_" + id, "content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_" + id, "name": "Bash", "input": map[string]any{"command": command}}}}})),
		rawStep(with(common, map[string]any{"type": "user", "uuid": "r-" + id, "timestamp": iso(at + 1),
			"message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_" + id, "content": result, "is_error": failed}}}})),
	}
}

// T337 (L326 B4): an archive that ran with its delivery note (a RED before
// GREEN on record that `jhon status` does not count) is counted per change
// by `jhon audit` and `jhon audit --all`, read from the archive's own
// output in the transcript; an archive with no note, or one that failed,
// is not.
func TestAuditCountsArchiveNotesPerChange(t *testing.T) {
	t.Parallel()
	note := func(change string) string {
		return "method: git-mv\nreadback: empty\ndelivery note (not a refusal; the call ran): " + change + " is archived, though `tests.red_before_green` in `jhon status " + change + " --json` was not true: member lib altered behaviour and had no RED before GREEN of its own. Nothing more can be recorded for an archived change: this note is what `jhon audit` counts.\n"
	}
	steps := []step{userStep("archive them")}
	steps = append(steps, archiveCall("a", 100, "jhon archive c 2026-11-18", note("c"), false)...)
	steps = append(steps, archiveCall("b", 110, "cd /work/p && jhon archive d 2026-11-18", "method: git-mv\nreadback: empty\n", false)...)
	steps = append(steps, archiveCall("e", 120, "jhon archive e 2026-11-18", note("e"), true)...)
	steps = append(steps, archiveCall("f", 130, "jhon archive f 2026-11-18 2>&1 | tail -3", note("f"), false)...)
	main := sessionWith(t, steps...)

	r := audit(t, []string{main})
	match(t, r.Stdout, `(?m)^  archive notes \(an archive that ran though jhon status read no RED before GREEN\): 1 \(c\), 1 \(f\)$`)
	r = audit(t, []string{main, "--json"})
	equal(t, js(t, get(parse(t, r.Stdout), "archive_notes")), `{"c":1,"f":1}`, r.Stdout)

	home := t.TempDir()
	if err := os.CopyFS(filepath.Join(home, ".claude", "projects", "-work-p"), os.DirFS(filepath.Dir(main))); err != nil {
		t.Fatal(err)
	}
	r = audit(t, []string{"--all", "--since", "2026-09-01"}, "HOME="+home)
	equal(t, r.Code, 0, r.Stderr)
	match(t, r.Stdout, `(?m)^  archive notes \(an archive that ran though jhon status read no RED before GREEN\): 1 \(c\), 1 \(f\)$`)
	r = audit(t, []string{"--all", "--since", "2026-09-01", "--json"}, "HOME="+home)
	equal(t, js(t, get(parse(t, r.Stdout), "archive_notes")), `{"c":1,"f":1}`, r.Stdout)
	// From a cutoff after the archives, none.
	r = audit(t, []string{"--all", "--since", "2026-10-01"}, "HOME="+home)
	match(t, r.Stdout, `(?m)^  archive notes \(an archive that ran though jhon status read no RED before GREEN\): none$`)
}

// T337 (L329, the verifier's cases): only an archive's own note counts, for
// its own change. A call that prints a note but archives nothing (cat,
// grep, a quoted echo, a heredoc that quotes `jhon archive c`) counts none,
// nor does an archive of another change whose output holds c's note; a call
// that archives two changes counts each one's note.
func TestAuditCountsOnlyAnArchivesOwnNote(t *testing.T) {
	t.Parallel()
	note := func(change string) string {
		return "delivery note (not a refusal; the call ran): " + change + " is archived, though `tests.red_before_green` in `jhon status " + change + " --json` was not true: member lib altered behaviour and had no RED before GREEN of its own. Nothing more can be recorded for an archived change: this note is what `jhon audit` counts.\n"
	}
	steps := []step{userStep("look")}
	steps = append(steps, archiveCall("a", 100, "cat archive.log", note("c"), false)...)
	steps = append(steps, archiveCall("b", 110, "grep -r 'is archived, though' .", note("c"), false)...)
	steps = append(steps, archiveCall("c", 120, `echo "jhon archive c 2026-11-18"`, note("c"), false)...)
	steps = append(steps, archiveCall("d", 130, "cat <<'EOF'\njhon archive c 2026-11-18\nEOF", note("c"), false)...)
	steps = append(steps, archiveCall("e", 140, "jhon archive d 2026-11-18", "method: git-mv\nreadback: empty\n"+note("c"), false)...)
	steps = append(steps, archiveCall("f", 150, "jhon archive c 2026-11-18 && jhon archive e 2026-11-18", "readback: empty\n"+note("c")+"readback: empty\n"+note("e"), false)...)
	main := sessionWith(t, steps...)

	r := audit(t, []string{main, "--json"})
	equal(t, js(t, get(parse(t, r.Stdout), "archive_notes")), `{"c":1,"e":1}`, r.Stdout)
}
