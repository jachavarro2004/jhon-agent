package grant

import (
	"os"
	"testing"
	"time"
)

// T286 S2: a judgement of a line is taken once, by a run of that very line
// in its folder, and only within JudgedLineTTL; two judgements of one line
// serve two runs.
func TestAJudgedLineIsTakenOnceByItsOwnRun(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cwd := t.TempDir()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	const line = "cdk deploy | cat"
	if err := RecordJudgedLine(JudgedLine{Command: line, Cwd: cwd, Decision: "ask"}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := TakeJudgedLine("cdk deploy", cwd, now); ok {
		t.Error("another line took the judgement")
	}
	if _, ok := TakeJudgedLine(line, t.TempDir(), now); ok {
		t.Error("a run in another folder took the judgement")
	}
	j, ok := TakeJudgedLine(line, cwd, now.Add(time.Minute))
	if !ok || j.Decision != "ask" || j.Command != line {
		t.Fatalf("the line's run: %+v, %v; want its judgement", j, ok)
	}
	if _, ok := TakeJudgedLine(line, cwd, now.Add(time.Minute)); ok {
		t.Error("a second run took the judgement again")
	}
	for range 2 {
		if err := RecordJudgedLine(JudgedLine{Command: line, Cwd: cwd, Decision: "allow"}, now); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		if _, ok := TakeJudgedLine(line, cwd, now); !ok {
			t.Errorf("run %d of two judged runs took nothing", i+1)
		}
	}
	if err := RecordJudgedLine(JudgedLine{Command: line, Cwd: cwd, Decision: "ask"}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := TakeJudgedLine(line, cwd, now.Add(JudgedLineTTL+time.Second)); ok {
		t.Error("a judgement past its TTL was taken")
	}
	if entries, _ := os.ReadDir(JudgedDir()); len(entries) != 0 {
		t.Errorf("%d judgements left; want none", len(entries))
	}
}
