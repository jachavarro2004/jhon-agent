// T228's adversarial round (odd/tasks/phase2-guards.md L125): the owner's
// and common shapes of a command word the guard cannot read (the
// verifier's 46) stay allowed with no output at all: no note, no question,
// nothing on stderr. Each shape runs once through the hook here; every mode
// and caller is judged in process by engine/internal/safety/guard's
// TestLinesThatKeepTheirVerdicts. Each is a string in a hook payload,
// never run.

package guards

import "testing"

// t228OwnerShapes are 45 of the verifier's 46 lines: the owner's
// verifiers' and common programs behind a word the shell computes. The
// 46th, `SSH="ssh -o BatchMode=yes"; $SSH host uptime`, gets the verdict of
// the ssh line it is (R1), as since R1 was built.
var ownerCommandShapesOwnerShapes = []string{
	"\"$J\" hook safety-guard --agent '*' < <TMP>/p.json",
	"J=/tmp/x/jhon; \"$J\" hook pre-tool --agent '*' safety-guard < <TMP>/p.json",
	"$J version",
	"\"$dir\"/script.sh a b",
	"$HOME/bin/x --help",
	"./$name",
	"${PYTHON:-python3} -m pytest -q",
	"$EDITOR notes.txt",
	"$(command -v node) x.js",
	"\"${cmd[@]}\"",
	"cmd=(go test ./...); \"${cmd[@]}\"",
	"f() { \"$@\"; }; f go test ./...",
	"$CC -c x.c -o x.o",
	"${MAKE:-make} test",
	"$SHELL -c 'echo hi'",
	"$SHELL -lc 'npm test'",
	"node \"$npm_execpath\" run build",
	"\"$npm_execpath\" install",
	"env FOO=1 $CMD",
	"env FOO=1 $CMD --flag value",
	"$PY -m pip list",
	"\"$VIRTUAL_ENV/bin/python\" -m pytest",
	"$GO test ./...",
	"${GO:-go} vet ./...",
	"$(go env GOROOT)/bin/go version",
	"$(which python3) -c 'print(1)'",
	"\"$(git rev-parse --show-toplevel)\"/scripts/x.sh",
	"for f in a.go b.go; do $GOFMT -l $f; done",
	"B=$(mktemp -d); $B/jhon hook safety-guard",
	"E=\"env -i PATH=/usr/bin:/bin HOME=/tmp/h\"; $E git status",
	"$GIT log --oneline -- src/main.go",
	"$CMD -- build/out",
	"$DOCKER run --rm img",
	"$PAGER README.md",
	"$BROWSER https://example.invalid",
	"$KUBECTL get pods",
	"$TERRAFORM plan",
	"$NPM run test -- --watch=false",
	"$PYTHON -c 'import sys; print(sys.argv)' a b",
	"\"$@\"",
	"$1 --version",
	"X=$(command -v rg); $X -n foo src",
	"$SSH host uptime",
	"$E dotenv run -- node x.js",
	"$DOTENV run -- node x.js",
}

func TestPreserveTheOwnersShapesWithNoOutput(t *testing.T) {
	t.Parallel()
	// Each shape once through the hook, in mode i%3 for caller i%4; every
	// mode and caller in process (engine/internal/safety/guard's
	// TestLinesThatKeepTheirVerdicts: no refusal, question or note).
	var w commandWordClassificationWorld
	callers := sandboxRunCommandReviewCallers()
	for i, line := range ownerCommandShapesOwnerShapes {
		mode, c := sandboxRunCommandReviewModes[i%len(sandboxRunCommandReviewModes)], callers[i%len(callers)]
		s, x := w.in(t, mode)
		if r := s.bash(t, x(line), c.o); r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
			t.Errorf("%s, %s, %s: exit %d, stdout %q, stderr %q; want allowed with no output", mode, c.name, line, r.Code, r.Stdout, r.Stderr)
		}
	}
	for i, c := range callers {
		s, _ := w.in(t, sandboxRunCommandReviewModes[i%len(sandboxRunCommandReviewModes)])
		line, alone := `SSH="ssh -o BatchMode=yes"; $SSH host uptime`, "ssh -o BatchMode=yes host uptime"
		if got, want := sandboxRunCommandReviewVerdict(t, s, line, c.o), sandboxRunCommandReviewVerdict(t, s, alone, c.o); got != want {
			t.Errorf("%s, %s: %s, want %s, the ssh line's", c.name, line, got, want)
		}
	}
}
