//go:build unix

package guard

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T302 verifier (one confirmation round): spellings go accepts that build
// and run Jhon's own command, which the T302 docs say are read ("go's build
// flags (a flag's value skipped, `-C <dir>` followed)"), must get the by-name
// --approve-hooks ask; checked with go1.27.4: each runs engine/cmd/jhon with
// the arguments `start --approve-hooks`.
func TestT302VerifierGoSpellingsAskApproveHooks(t *testing.T) {
	jh, _, _ := t302Trees(t)
	want := t302Find(Classify("jhon start --approve-hooks", ContextOf(jh)), "ask", "jhon start --approve-hooks")
	if want == nil {
		t.Fatal("no by-name ask")
	}
	for _, line := range []string{
		// go's own -C, before the subcommand (cmd/go handleChdirFlag).
		"go -C engine/cmd/jhon run . start --approve-hooks",
		"go -C=engine/cmd/jhon run . start --approve-hooks",
		"go --C engine/cmd/jhon run . start --approve-hooks",
		"timeout 60 go -C engine/cmd/jhon run . start --approve-hooks",
		// `--` ends go's flags; the next word is the package.
		"go run -- ./engine/cmd/jhon start --approve-hooks",
		"go run -race -- ./engine/cmd/jhon start --approve-hooks",
		"go run -C=engine/cmd/jhon -- . start --approve-hooks",
		// go build's value flags missing from goValueFlags (work/build.go AddBuildFlags).
		"go run -debug-trace x ./engine/cmd/jhon start --approve-hooks",
		"go run -debug-actiongraph x ./engine/cmd/jhon start --approve-hooks",
		"go run -debug-runtime-trace x ./engine/cmd/jhon start --approve-hooks",
	} {
		got := t302Find(Classify(line, ContextOf(jh)), "ask", "jhon start --approve-hooks")
		if got == nil || got.Cls != want.Cls || got.Why != want.Why {
			t.Errorf("%s: %+v, want the by-name ask", line, got)
		}
	}
	// sync through go's own -C is noted as the other spellings are.
	fs := Classify("go -C engine/cmd/jhon run . sync", ContextOf(jh))
	if t302Find(fs, "note", "go run …/cmd/jhon sync") == nil {
		t.Errorf("go -C engine/cmd/jhon run . sync: %+v, want the sync note", fs)
	}
}

// T302 verifier: a go-run sync now reaches syncTree, whose install-record
// read must not block the hook; main answers the same line at once. A FIFO
// as the record under the line's HOME (no XDG_STATE_HOME in the hook's env).
func TestT302VerifierGoRunSyncNeverBlocksOnTheInstallRecord(t *testing.T) {
	jh, _, _ := t302Trees(t)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("JHON_ROOT", "")
	t.Setenv("JHON_SOURCE", "")
	h := filepath.Join(filepath.Dir(jh), "h")
	rec := filepath.Join(h, ".local", "state", "jhon")
	if err := os.MkdirAll(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(rec, "install.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan []Finding, 1)
	go func() { done <- Classify("HOME="+h+" go run ./engine/cmd/jhon sync", ContextOf(jh)) }()
	select {
	case fs := <-done:
		for _, f := range fs {
			if f.Level == "deny" || f.Level == "ask" {
				t.Errorf("%+v: want the verdict main gives (allowed)", f)
			}
		}
	case <-time.After(10 * time.Second):
		// Unblock the reader so the test process can end.
		if w, err := os.OpenFile(filepath.Join(rec, "install.json"), os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
		t.Fatal("the guard blocked reading a FIFO install record for a go-run sync")
	}
}

// T302 verifier (S11): the note is shown to every caller, and 340 of the
// owner's 351 go-run sync lines are a sub-agent's, to whom `jhon sync` by
// name is refused, not asked: the note must not say it is asked, unqualified.
func TestT302VerifierSyncNoteIsTrueForASubAgent(t *testing.T) {
	jh, _, _ := t302Trees(t)
	f := t302Find(Classify("go run ./engine/cmd/jhon sync", ContextOf(jh)), "note", "go run …/cmd/jhon sync")
	if f == nil {
		t.Fatal("no sync note")
	}
	if strings.HasSuffix(f.Why, "`jhon sync` by name is asked") {
		t.Errorf("note %q: a sub-agent's `jhon sync` by name is refused, not asked", f.Why)
	}
}
