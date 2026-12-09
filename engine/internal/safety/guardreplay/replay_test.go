package guardreplay

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/record/audit"
)

// T345 D2, D3: before `jhon sync` switches to a new release, the owner's
// recent calls are judged by the installed release's guards and the new
// one's; each changed verdict is listed, stricter first, each stricter one
// with what allows it (S11); it is a notice, never a gate (S13). The two
// releases are fakes answering fixed verdicts (helpers_test.go).

var (
	oldCommit = strings.Repeat("a", 40)
	newCommit = strings.Repeat("b", 40)
)

const header = "guards: %s of your calls of the last 7 days, judged by the installed Jhon (aaaaaaa) and this one (bbbbbbb): %s"

func lines(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func h(count, verdict string) string {
	return strings.Replace(strings.Replace(header, "%s", count, 1), "%s", verdict, 1)
}

func TestNoticeSaysNoVerdictChanged(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"git status", "askme now", "ls"})
	old := fake(t, m.release(oldCommit), askAskme)
	new := fake(t, m.release(newCommit), askAskme)
	before := snapshot(t, m.proj, m.state)
	lines(t, Notice(m.config(old, new)), []string{h("3", "no verdict changed")})
	m.untouched(t, before)
}

func TestNoticeListsStricterThenLooserAndWhatAllowsThem(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"tighten-it", "askme now", "loosen up", "same"}, "subonly x")
	old := fake(t, m.release(oldCommit), askLoosen)
	new := fake(t, m.release(newCommit), refuseTighten, askAskme, askSubOnly)
	before := snapshot(t, m.proj, m.state)
	lines(t, Notice(m.config(old, new)), []string{
		h("6", "3 stricter, 1 looser"),
		"  ask, was allow: subonly x (~/work/app, sub-agent jhon-builder): report it",
		"  ask, was allow: askme now (~/work/app): allowed by `jhon grant push --root ~/work/app`",
		"  refuse, was allow: tighten-it (~/work/app): fix: run it in your own terminal",
		"  allow, was ask: loosen up (~/work/app)",
		"the install goes on: a changed verdict is a notice, not a gate",
	})
	m.untouched(t, before)
}

func TestNoticeShowsAtMostTenChanges(t *testing.T) {
	m := newMachine(t)
	var commands []string
	for i := range 12 {
		commands = append(commands, "tighten "+string(rune('a'+i)))
	}
	m.piSession(t, "1", commands)
	got := Notice(m.config(fake(t, m.release(oldCommit)), fake(t, m.release(newCommit), refuseTighten)))
	if len(got) != 13 || got[0] != h("12", "12 stricter, 0 looser") || got[10] != "  refuse, was allow: tighten c (~/work/app): fix: run it in your own terminal" ||
		got[11] != "  and 2 more" || got[12] != "the install goes on: a changed verdict is a notice, not a gate" {
		t.Errorf("lines:\n%s", strings.Join(got, "\n"))
	}
}

// A shell call shows its program and at most three plain words of its
// first line, then … when anything was left out; it is cut to 160
// characters and escaped (F4, L429).
func TestNoticeShowsAProgramAndItsPlainWords(t *testing.T) {
	m := newMachine(t)
	long := "tighten " + strings.Repeat("x", 200)
	m.piSession(t, "1", []string{"docker --context prod compose up -d", "/usr/bin/git branch -D old", `tighten curl -H "Authorization: Bearer abc123" --token=s3cr3t`,
		"API_KEY=zzz9 tighten", long, "tighten \x1b[31m", "tighten a b c d", "tighten a\nsecond line", "tighten | tee x"})
	got := Notice(m.config(fake(t, m.release(oldCommit)), fake(t, m.release(newCommit), `*) echo "safety-guard: refused; fix: run it in your own terminal" >&2; exit 2 ;;`)))
	fix := " (~/work/app): fix: run it in your own terminal"
	lines(t, got, []string{
		h("9", "9 stricter, 0 looser"),
		"  refuse, was allow: tighten …" + fix,
		"  refuse, was allow: tighten a …" + fix,
		"  refuse, was allow: tighten a b c …" + fix,
		"  refuse, was allow: tighten …" + fix,
		"  refuse, was allow: " + long[:159] + "…" + fix,
		"  refuse, was allow: tighten …" + fix,
		"  refuse, was allow: tighten curl …" + fix,
		"  refuse, was allow: git branch …" + fix,
		"  refuse, was allow: docker …" + fix,
		"the install goes on: a changed verdict is a notice, not a gate",
	})
}

// No credential of L429's shapes reaches the notice, neither from the call
// nor from the fix line a verdict quotes (F4).
func TestNoticeShowsNoCredential(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{
		"mysql -u root -pS3CRETa db",
		"git clone https://u:S3CRETb@h/x",
		"curl -u bob:S3CRETc https://x",
		`curl -H "Authorization: Basic S3CRETd" https://x`,
		`curl -H "X-Api-Key: S3CRETe" https://x`,
		`curl --header "PRIVATE-TOKEN: S3CRETf" https://x`,
		"cat > key.pem <<EOF\n-----BEGIN RSA PRIVATE KEY-----\nMIIES3CRETg\n-----END RSA PRIVATE KEY-----\nEOF",
		"echo AKIAABCDEFGHIJKLMNOP",
	})
	refuse := func(marker, fix string) string {
		return "*" + marker + "*) echo \"safety-guard: refused; fix: " + fix + "\" >&2; exit 2 ;;"
	}
	new := fake(t, m.release(newCommit),
		refuse("mysql", "run mysql -u root -pS3CRETx db"),
		refuse("clone", "run git clone https://u:S3CRETy@h/x"),
		refuse("bob:", "run curl -u bob:S3CRETz https://x"),
		refuse("Basic", "run curl -H 'Authorization: Basic S3CRETw' https://x"),
		refuse("X-Api-Key", "run curl -H 'X-Api-Key: S3CRETv' https://x"),
		refuse("PRIVATE-TOKEN", "run curl -H 'PRIVATE-TOKEN: S3CRETu' https://x"),
		refuse("BEGIN", "write -----BEGIN RSA PRIVATE KEY----- MIIES3CRETt"),
		refuse("AKIA", "unset AKIAQRSTUVWXYZABCDEF"))
	got := Notice(m.config(fake(t, m.release(oldCommit)), new))
	at := " (~/work/app): fix: "
	lines(t, got, []string{
		h("8", "8 stricter, 0 looser"),
		"  refuse, was allow: echo …" + at + "unset …",
		"  refuse, was allow: cat …" + at + "write …",
		"  refuse, was allow: curl …" + at + "run curl -H 'PRIVATE-TOKEN: …' https://x",
		"  refuse, was allow: curl …" + at + "run curl -H 'X-Api-Key: …' https://x",
		"  refuse, was allow: curl …" + at + "run curl -H 'Authorization: Basic …' https://x",
		"  refuse, was allow: curl …" + at + "run curl -u … https://x",
		"  refuse, was allow: git clone …" + at + "run git clone https://…@h/x",
		"  refuse, was allow: mysql …" + at + "run mysql -u … -p… db",
		"the install goes on: a changed verdict is a notice, not a gate",
	})
	for _, l := range got {
		for _, secret := range []string{"S3CRET", "AKIA", "MIIE", "bob", "u:"} {
			if strings.Contains(l, secret) {
				t.Errorf("%q shows %q", l, secret)
			}
		}
	}
}

// A binary that cannot be started is named with why (F5, L429).
func TestNoticeNamesABinaryThatCannotRun(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"tighten"})
	new := fake(t, m.release(newCommit), refuseTighten)
	old := fake(t, m.release(oldCommit))
	must(t, os.Chmod(filepath.Join(old, "build", "jhon"), 0o644))
	start := time.Now()
	lines(t, Notice(m.config(old, new)), []string{"guards: not compared (the installed Jhon's binary cannot run: permission denied); the install goes on"})
	must(t, os.Chmod(filepath.Join(old, "build", "jhon"), 0o755))
	must(t, os.WriteFile(filepath.Join(new, "build", "jhon"), []byte("\x00\x01 not a program\n"), 0o755))
	lines(t, Notice(m.config(old, new)), []string{"guards: not compared (this release's binary cannot run: exec format error); the install goes on"})
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// A run that prints more than 1 MiB is ended with its group and counts as
// not answering; the comparison's memory stays bounded (F6, L429).
func TestNoticeEndsARunThatPrintsTooMuch(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"tighten"})
	new := fake(t, m.release(newCommit), `head -c 104857600 /dev/zero`)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	lines(t, Notice(m.config(fake(t, m.release(oldCommit)), new)), []string{"guards: not compared (this release's guards did not answer); the install goes on"})
	runtime.ReadMemStats(&after)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 32<<20 {
		t.Errorf("the comparison allocated %d MiB for a run printing 100 MiB", grew>>20)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	m.untouched(t, snapshot(t, m.proj, m.state))
}

// The owner's mode, grants and always files reach both binaries as copies:
// a write of theirs never reaches his.
func TestNoticeJudgesWithACopyOfTheOwnersState(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"modeprobe"})
	probe := `*modeprobe*) if [ -f "$XDG_STATE_HOME/jhon/modes/x.json" ] && [ "$HOME" != "` + m.home + `" ]; then echo w > "$XDG_STATE_HOME/jhon/modes/x.json"; echo "safety-guard: refused: probe; fix: none" >&2; exit 2; fi ;;`
	before := snapshot(t, m.proj, m.state)
	lines(t, Notice(m.config(fake(t, m.release(oldCommit)), fake(t, m.release(newCommit), probe))), []string{
		h("1", "1 stricter, 0 looser"),
		"  refuse, was allow: modeprobe (~/work/app): fix: none",
		"the install goes on: a changed verdict is a notice, not a gate",
	})
	m.untouched(t, before)
}

// Nothing to compare is silence: no installed release, the same release,
// or no recent call; an installed binary that would hang is never asked.
func TestNoticeIsSilentWithNothingToCompare(t *testing.T) {
	m := newMachine(t)
	hang := fake(t, m.release(oldCommit), "sleep 30")
	new := fake(t, m.release(newCommit), refuseTighten)
	start := time.Now()
	lines(t, Notice(m.config(hang, new)), nil)
	m.piSession(t, "1", []string{"tighten"})
	lines(t, Notice(m.config("", new)), nil)
	lines(t, Notice(m.config(new, new)), nil)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("silence took %v", d)
	}
}

func TestNoticeNotComparedWithoutTheInstalledBinary(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"tighten"})
	old := m.release(oldCommit)
	must(t, os.MkdirAll(old, 0o755))
	lines(t, Notice(m.config(old, fake(t, m.release(newCommit), refuseTighten))), []string{
		"guards: not compared (the installed Jhon at ~/.local/share/jhon/releases/" + oldCommit + " has no binary); the install goes on"})
}

// A binary that does not answer is ended with its process group when the
// budget runs out; its scratch folder goes too.
func TestNoticeNotComparedWhenTheInstalledGuardsHang(t *testing.T) {
	m := newMachine(t)
	m.piSession(t, "1", []string{"tighten"})
	pids := filepath.Join(t.TempDir(), "pids")
	hang := `sleep 30 & echo $! >> "` + pids + `"; wait`
	if runtime.GOOS == "linux" {
		// The child records its own identity before exec, so the launch read
		// cannot race against a different process disappearing under /proc.
		hang = `{ IFS= read -r stat < /proc/self/stat && printf '%s\n' "$stat" >> "` + pids + `"; exec sleep 30; } & wait`
	}
	old := fake(t, m.release(oldCommit), hang)
	c := m.config(old, fake(t, m.release(newCommit), refuseTighten))
	c.Budget = time.Second
	before := snapshot(t, m.proj, m.state)
	start := time.Now()
	const outerBound = 5 * time.Second
	deadline := start.Add(outerBound)
	lines(t, Notice(c), []string{"guards: not compared (the installed Jhon's guards did not answer within 1s); the install goes on"})
	if d := time.Since(start); d > outerBound {
		t.Errorf("the budget of 1s ended after %v", d)
	}
	m.untouched(t, before)
	b, err := os.ReadFile(pids)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		t.Errorf("the hanging hook never ran: records=%q err=%v", b, err)
	} else if runtime.GOOS == "linux" {
		if err := observeChildren(strings.TrimSpace(string(b)), start, deadline); err != nil {
			t.Error(err)
		}
	}
}

func TestNoticeSaysHowManyItComparedWhenTheBudgetEnds(t *testing.T) {
	m := newMachine(t)
	var commands []string
	for i := range 60 {
		commands = append(commands, "slow "+string(rune('A'+i)))
	}
	m.piSession(t, "1", commands)
	slow := `*slow*) sleep 0.2 ;;`
	c := m.config(fake(t, m.release(oldCommit), slow), fake(t, m.release(newCommit), slow))
	c.Budget = 2 * time.Second
	before := snapshot(t, m.proj, m.state)
	got := Notice(c)
	re := regexp.MustCompile(`^guards: compared (\d+) of 60 of your calls of the last 7 days before its 2s ran out, judged by the installed Jhon \(aaaaaaa\) and this one \(bbbbbbb\): no verdict changed$`)
	if len(got) != 1 || !re.MatchString(got[0]) || re.FindStringSubmatch(got[0])[1] == "60" || re.FindStringSubmatch(got[0])[1] == "0" {
		t.Errorf("lines: %q", got)
	}
	m.untouched(t, before)
}

func TestNoticeRecoversAPanic(t *testing.T) {
	m := newMachine(t)
	defer func(f func(context.Context, string, time.Time, int, func(audit.Call) bool) []audit.Call) { recent = f }(recent)
	recent = func(context.Context, string, time.Time, int, func(audit.Call) bool) []audit.Call { panic("boom") }
	lines(t, Notice(m.config(fake(t, m.release(oldCommit)), fake(t, m.release(newCommit)))), []string{
		"guards: not compared (an error in the comparison: boom); the install goes on"})
	m.untouched(t, snapshot(t, m.proj, m.state))
}

// The replayed hooks reach no Engram: a hook flushes the queue of its
// cwd's project, the owner's real one, into Engram.
func TestTheReplayRunsWithoutEngram(t *testing.T) {
	if noEngram != "JHON_ENGRAM=/dev/null/engram" {
		t.Errorf("noEngram = %q", noEngram)
	}
}
