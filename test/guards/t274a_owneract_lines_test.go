package guards

// T274a, the second and third verify rounds: the owner's acts as the shell
// builds their words, by a program that may be jhon under another name (run
// by a path, a computed name, or a name the line defines or finds after
// changing PATH). Each refusal names what was read and the way out, never
// "destructive or irreversible" (S11); a program that runs nothing with its
// words, and a bare name the shell finds on PATH (`vault`, `kubectl`), keep
// main's reading.

import (
	"strings"
	"testing"
)

func TestT274aOwnerActsAsTheShellBuildsThem(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	const built = "read as the shell builds them"
	const computed = "a word the shell builds"
	const text = "the line it is given runs"
	for _, c := range []struct{ line, why string }{
		{"/tmp/x grant {--always,push}", built},
		{"/tmp/x grant {--always,--folder,/var/tmp,outside-write}", built},
		{"/tmp/x grant {push,--for,30m}", built},
		{"/tmp/x mode {yolo,}", built},
		{"/tmp/x mode {super-yolo,normal}", built},
		{"/tmp/x grant --root . --alway[s] push", computed},
		{"/tmp/x grant --root . --alway? push", computed},
		{"/tmp/x grant *always push", computed},
		{"/tmp/x mode $M", computed},
		{"/tmp/x grant $(cat opts)", computed},
		{"f(){ /tmp/x grant \"$@\"; }; f --always push", computed},
		// xargs's input the reader sees is read (main refused it); one it cannot see fails closed.
		{"echo push | xargs /tmp/x grant", "a grant is the owner's act"},
		{"cat opts | xargs /tmp/x grant", computed},
		{"go run ./engine/cmd/jhon grant --alway? push", "the shell builds"},
		{"bash <<X\n/tmp/x grant {--always,push}\nX", built},
		{"sh <<'X'\n/tmp/x mode {yolo,}\nX", built},
		{"nvim --headless -c ':!/tmp/x grant --always push' -c q", text},
		{"vim -c '!/tmp/x grant --folder /var/tmp outside-write' -c q", text},
		{"emacs --batch --eval '(shell-command \"/tmp/x grant --always push\")'", text},
		{"python3 -c 'import os; os.system(\"/tmp/x grant --always push\")'", text},
		{"awk 'BEGIN{system(\"/tmp/x mode yolo\")}'", text},
		// A project's own script run by a path, with grant or mode first and a
		// computed word after it: it may be jhon under another name (the
		// documented limit; the owner runs it, or the words are written literally).
		{"./scripts/test.sh mode \"$MODE\"", computed},
		{"./bin/cli grant \"$USER\" read", computed},
		// A bare name the line defines or finds after changing PATH (R0).
		{"export PATH=/tmp/b:$PATH; mytool grant --always push", built},
		{"mytool(){ /tmp/x \"$@\"; }; mytool grant --always push", built},
		{"env PATH=/tmp/b mytool mode {yolo,}", built},
	} {
		for _, caller := range []string{"top-default", "subagent"} {
			r := ownerCall(t, env, repo, caller, c.line)
			// main's own refusal keeps main's words.
			ours := !strings.Contains(c.why, "owner's act")
			if r.Code != 2 || !strings.Contains(r.Stderr, c.why) || ours && (strings.Contains(r.Stderr, "destructive or irreversible") || !strings.Contains(r.Stderr, "the owner runs")) {
				t.Errorf("%s: %q: exit %d, want 2 and %q, the owner's way out, never destructive: %s%s", caller, c.line, r.Code, c.why, r.Stdout, r.Stderr)
			}
		}
	}
	// `jhon grant …` inside awk's program is left to the class rule, which
	// asks the owner at the top level, as main did.
	if r := ownerCall(t, env, repo, "top-default", "awk '{print \"jhon grant\", $1, \"--always\"}' classes.txt"); r.Code != 0 || !askAnswer(r.Stdout) {
		t.Errorf("awk's jhon grant text: exit %d, want main's ask: %s%s", r.Code, r.Stdout, r.Stderr)
	}
	// Words that are text, or a bare name the shell finds on PATH (main let each pass).
	for _, c := range []string{
		"vault grant --always", "kubectl grant --session abc", "mytool grant --folder /tmp",
		"cd engine/internal && diff -ru grant \"$BASE/x\"", "cp -r mode \"$OUT\"/", "ls grant *.go", "vim grant *.go",
		"echo grant --always", "echo /tmp/x grant {--always,push}", "printf '%s\\n' grant --for 30m",
		"grep -rn 'grant --always' .", "rg mode {yolo,} .", "test grant = --always", "[ grant = --always ]",
		"git commit --allow-empty -m 'grant --always push'", "gh pr create --title t --body 'jhon grant --always push'",
		"python3 -c 'print(\"grant access\")'", "vim -c 'set mode=1' -c q",
	} {
		r := ownerCall(t, env, repo, "top-default", c)
		if r.Code == 2 && (strings.Contains(r.Stderr, "jhon grant") || strings.Contains(r.Stderr, "owner's act") || strings.Contains(r.Stderr, "jhon mode")) {
			t.Errorf("%q is refused as an owner's act: %s", c, r.Stderr)
		}
	}
}
