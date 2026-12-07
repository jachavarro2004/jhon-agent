package sandbox

import "testing"

func TestPRBodyOutside(t *testing.T) {
	h := host("linux", repositoryWriteProfileDisk, nil)
	in := repositoryWriteProfileInput("/home/u/project")
	const markdown = "\"Use \\`example\\` and \\$5\""
	for _, tc := range []struct {
		name, line string
		want       bool
	}{
		{"create literal", "gh pr create --title Example --body " + markdown, true},
		{"edit literal", "gh pr edit 42 --body=" + markdown, true},
		{"create after label", "gh pr create --label documentation --body " + markdown, true},
		{"edit after reviewer", "gh pr edit 42 --add-reviewer example-user --body " + markdown, true},
		{"concatenated literal", "gh pr create --body " + markdown + "' on Linux'", true},
		{"unrecognized prefix option", "gh pr create --milestone Backlog --body " + markdown, false},
		{"interpreted label", `gh pr create --label "$SAMPLE" --body ` + markdown, false},
		{"create parameter", `gh pr create --body "$SAMPLE"`, false},
		{"edit substitution", `gh pr edit 42 --body="$(printf sample)"`, false},
		{"create file", "gh pr create --body-file notes.md", false},
		{"edit file", "gh pr edit 42 --body-file notes.md", false},
		{"literal body with file option", "gh pr edit 42 --body " + markdown + " -F notes.md", false},
		{"PR comment", "gh pr comment 42 --body " + markdown, false},
		{"issue create", "gh issue create --body " + markdown, false},
		{"separate title argument", "gh pr edit 42 --body Notes --title " + markdown, false},
		{"file redirect", "gh pr create --body " + markdown + " > notes.txt", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, shell := range []string{"/usr/bin/bash", "/usr/bin/zsh"} {
				top, kept, ok := Outside(h, in, []string{shell, "-c", tc.line})
				if top != "" || kept != nil || ok != tc.want {
					t.Errorf("%s: Outside = (%q, %v, %v), want empty top, nil reason, %v", shell, top, kept, ok, tc.want)
				}
			}
		})
	}
}

func TestInterpretedPRBodyNote(t *testing.T) {
	h := host("linux", repositoryWriteProfileDisk, nil)
	in := repositoryWriteProfileInput("/home/u/project")
	const fix = "--body 'Use `example` and $5'"
	const concatenated = "gh pr create --body \"Use \\`example\\` and \\$5\"' on Linux'"
	const want = "git over SSH and gh ran in the sandbox, not outside it: the shell may interpret the inline --body; fix: pass literal Markdown in single quotes, for example " + fix
	for _, tc := range []struct{ name, line, note string }{
		{"create parameter", `gh pr create --body "Notes $SAMPLE"`, want},
		{"parameter after label", `gh pr create --label documentation --body "Notes $SAMPLE"`, want},
		{"interpreted title and body after label", `gh pr create --label documentation --title "$TITLE" --body "Notes $SAMPLE"`, aloneNote},
		{"concatenated literal is not interpreted", concatenated, aloneNote},
		{"edit substitution", `gh pr edit 42 --body="$(printf sample)"`, want},
		{"file", `gh pr edit 42 --body-file notes.md`, aloneNote},
		{"unrelated title", `gh pr create --title "$SAMPLE" --body Notes`, aloneNote},
		{"separate file reason", `gh pr edit 42 --body "$SAMPLE" --body-file notes.md`, aloneNote},
		{"sibling", `gh pr comment 42 --body "$SAMPLE"`, aloneNote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeliveryNoteAt(h, in, []string{"/usr/bin/bash", "-c", tc.line}, nil); got != tc.note {
				t.Errorf("note = %q, want %q", got, tc.note)
			}
		})
	}
	for _, command := range []string{"gh pr create ", "gh pr create --label documentation ", "gh pr edit 42 "} {
		if got := ProfileIn(in, command+fix); got != Unsandboxed {
			t.Errorf("example profile = %q, want %q", got, Unsandboxed)
		}
	}
}
