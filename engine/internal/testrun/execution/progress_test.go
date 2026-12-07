package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// T299 part 1: a progress line says where a pytest run is by the numbers
// Jhon's plugin sends, with an estimate only when it has one.
func TestProgressLineOfAPytestRun(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, state, want string
	}{
		{"recorded durations", `{"collected":4806,"done":1234,"module":"svc/tests/test_x.py","recorded_left":2100,"unrecorded_left":0,"spent":900}`,
			"running 12 min 30 s; 1,234 of 4,806 tests finished (25%), now in svc/tests/test_x.py; about 35 min left by the last recorded durations"},
		{"this run's pace", `{"collected":1000,"done":100,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":900,"spent":50}`,
			"running 12 min 30 s; 100 of 1,000 tests finished (10%), now in t/test_a.py; about 8 min left at this run's pace"},
		{"both", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":20,"unrecorded_left":10,"spent":5}`,
			"running 12 min 30 s; 10 of 30 tests finished (33%), now in t/test_a.py; about 25 s left by the last recorded durations and this run's pace"},
		{"too few for a pace", `{"collected":4806,"done":9,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":4797,"spent":63}`,
			"running 12 min 30 s; 9 of 4,806 tests finished (0%), now in t/test_a.py; no estimate yet"},
		{"none finished", `{"collected":4806,"done":0,"module":"","recorded_left":0,"unrecorded_left":4806,"spent":0}`,
			"running 12 min 30 s; 0 of 4,806 tests finished (0%); no estimate yet"},
		{"over an hour left", `{"collected":5000,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":4990,"spent":70}`,
			"running 12 min 30 s; 10 of 5,000 tests finished (0%), now in t/test_a.py; about 9 h 42 min left at this run's pace"},
		// Every collected test finished: pytest is ending its session (its
		// teardown, pytest-testmon writing its record), and no estimate is
		// said of it, recorded or not.
		{"all finished, a first run", `{"collected":30,"done":30,"module":"t/test_c.py","recorded_left":0,"unrecorded_left":0,"spent":4}`,
			"running 12 min 30 s; 30 of 30 tests finished (100%); pytest is ending its session"},
		{"all finished, durations recorded before", `{"collected":3,"done":3,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":0,"spent":1}`,
			"running 12 min 30 s; 3 of 3 tests finished (100%); pytest is ending its session"},
		// A first run: no test has a duration recorded by an earlier run, so
		// the line never says "recorded", at any count short of the end.
		{"a first run near its end", `{"collected":30,"done":29,"module":"t/test_c.py","recorded_left":0,"unrecorded_left":1,"spent":29}`,
			"running 12 min 30 s; 29 of 30 tests finished (96%), now in t/test_c.py; about 1 s left at this run's pace"},
	} {
		p := &Progress{started: at.Add(-750 * time.Second)}
		p.read(strings.NewReader(`{"collected":null}` + "\nnot json\n" + c.state + "\n"))
		if !p.Plugin() {
			t.Errorf("%s: the plugin's line was not taken", c.name)
		}
		if got := p.Line(at); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Any other command, and a pytest that did not load the plugin: elapsed and
// the last output line, cut to a width, with no control character.
func TestProgressLineOfAnyOtherCommand(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, output, want string
		mid                bool
	}{
		{"no output", "", "running 1 h 01 min; no output yet", false},
		{"a whole line", "first\nsecond line\n\n  \n", "running 1 h 01 min; last output: second line", false},
		{"a line being written", "done\ntests/test_a.py ....", "running 1 h 01 min; last output: tests/test_a.py ....", true},
		{"colours and a title", "\x1b]0;title\x07\x1b[1;32mPASS\x1b[0m src/a.test.ts\x01\x7f\n", "running 1 h 01 min; last output: PASS src/a.test.ts", false},
		{"a bar that redraws", "building  10%\rbuilding  20%\rbuilding  30%", "running 1 h 01 min; last output: building  30%", true},
		{"tabs", "a\tb\n", "running 1 h 01 min; last output: a b", false},
		// Bidi overrides and zero widths would reorder or hide what the
		// owner reads: gone (L131).
		{"bidi and format characters", "evil\u202egnp.exe\u200b\u2066x\u2069\n", "running 1 h 01 min; last output: evilgnp.exex", false},
		{"long", strings.Repeat("é", 150) + "\n", "running 1 h 01 min; last output: " + strings.Repeat("é", 99) + "…", false},
	} {
		p := &Progress{started: at.Add(-3700 * time.Second)}
		// Written in pieces, a character split across them.
		b := []byte(c.output)
		for i := 0; i < len(b); i += 3 {
			p.Write(b[i:min(i+3, len(b))])
		}
		if got := p.Line(at); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
		if p.MidLine() != c.mid {
			t.Errorf("%s: mid-line %v", c.name, p.MidLine())
		}
		if p.Plugin() {
			t.Errorf("%s: no plugin reported", c.name)
		}
	}
}

func TestProgressNumbers(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0 s", 59 * time.Second: "59 s", 60 * time.Second: "1 min 0 s", 3599 * time.Second: "59 min 59 s", 3600 * time.Second: "1 h 00 min", 7322 * time.Second: "2 h 02 min"} {
		if got := Elapsed(d); got != want {
			t.Errorf("Elapsed(%v) = %q, want %q", d, got, want)
		}
	}
	for s, want := range map[float64]string{0: "0 s", 29.6: "30 s", 59.4: "59 s", 89: "1 min", 2100: "35 min", 3570: "1 h 00 min", 5000: "1 h 23 min"} {
		if got := Left(s); got != want {
			t.Errorf("Left(%v) = %q, want %q", s, got, want)
		}
	}
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 4806: "4,806", 1234567: "1,234,567", -1200: "-1,200"} {
		if got := Count(n); got != want {
			t.Errorf("Count(%d) = %q, want %q", n, got, want)
		}
	}
}

// A module name in a progress line is cleaned as an output line is.
func TestProgressLineCleansTheModule(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	p := &Progress{started: at}
	p.read(strings.NewReader(`{"collected":3,"done":1,"module":"t/test_\u202ex\u001b[31m.py","recorded_left":0,"unrecorded_left":2,"spent":1}` + "\n"))
	if got := p.Line(at); got != "running 0 s; 1 of 3 tests finished (33%), now in t/test_x.py; no estimate yet" {
		t.Errorf("%q", got)
	}
}

// With pytest's plugin autoload off nothing of Jhon's would be loaded:
// nothing of it reaches the command (no folder on PYTHONPATH, no variable).
func TestNoPluginWithAutoloadOff(t *testing.T) {
	for _, c := range []struct {
		command string
		env     []string
		want    bool
	}{
		{"uv run pytest", nil, true},
		{"uv run pytest", []string{"PYTEST_DISABLE_PLUGIN_AUTOLOAD=1"}, false},
		{"uv run pytest", []string{"PYTEST_DISABLE_PLUGIN_AUTOLOAD="}, true},
		{"PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 uv run pytest", nil, false},
		{"npm test", nil, false},
	} {
		if got := pluginWanted(c.command, c.env); got != c.want {
			t.Errorf("%q %v: %v", c.command, c.env, got)
		}
	}
}

func TestRunsPytest(t *testing.T) {
	for command, want := range map[string]bool{
		"uv run --extra dev pytest":         true,
		"uv run pytest -q tests":            true,
		"python -m pytest":                  true,
		".venv/bin/pytest -x":               true,
		"'/opt/x/py.test'":                  true,
		"npm test":                          false,
		"uv run python -m unittest":         false,
		"cargo test --package pytest-thing": false,
	} {
		if got := RunsPytest(command); got != want {
			t.Errorf("RunsPytest(%q) = %v", command, got)
		}
	}
}

// A pytest command gets the plugin's folder first on PYTHONPATH and its
// pipe as fd 3; its lines reach the run's progress. Any other command's
// environment is the run's own.
func TestRunOneGivesAPytestCommandJhonsPlugin(t *testing.T) {
	dir := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PYTHONPATH", "/owners/src")
	bin := filepath.Join(dir, "bin")
	// A stand-in pytest: says its environment, then speaks the plugin's protocol on fd 3.
	write(t, filepath.Join(bin, "pytest"), `#!/bin/sh
printf '%s|%s|%s\n' "$PYTHONPATH" "$JHON_PYTEST_FD" "$JHON_PYTEST_PYTHONPATH" > env.out
ls "${PYTHONPATH%%:*}" "${PYTHONPATH%%:*}"/_jhon_progress_plugin-0.0.0.dist-info >> env.out
printf '{"collected":5,"done":2,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":3,"spent":1}\n' >&3
`)
	os.Chmod(filepath.Join(bin, "pytest"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	p := NewProgress()
	if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "env.out"))
	plugin := filepath.Join(dir, "cache", "jhon", "pytest")
	lines := strings.Split(string(b), "\n")
	if !strings.HasPrefix(lines[0], plugin+"/") || !strings.HasSuffix(lines[0], ":/owners/src|3|/owners/src") {
		t.Errorf("the plugin's environment: %q", lines[0])
	}
	if !strings.Contains(string(b), "_jhon_progress_plugin.py") || !strings.Contains(string(b), "entry_points.txt") || !strings.Contains(string(b), "METADATA") {
		t.Errorf("the plugin's folder:\n%s", b)
	}
	if got := p.Line(time.Now()); !strings.Contains(got, "; 2 of 5 tests finished (40%), now in t/test_a.py; no estimate yet") {
		t.Errorf("the plugin's line did not reach the progress: %s", got)
	}
	if !p.Plugin() {
		t.Error("the plugin reported")
	}

	q := NewProgress()
	if o := RunOne(`printf '%s|%s\n' "$PYTHONPATH" "${JHON_PYTEST_FD-unset}"; echo last words`, dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: q}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	if got := q.Line(time.Now()); !strings.HasSuffix(got, "; last output: last words") || q.Plugin() {
		t.Errorf("another command's progress: %s", got)
	}
	tail := &Tail{}
	RunOne(`printf '%s|%s\n' "$PYTHONPATH" "${JHON_PYTEST_FD-unset}"`, dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: NewProgress(), Capture: tail})
	if got := tail.String(); got != "/owners/src|unset" {
		t.Errorf("another command's environment: %q", got)
	}
}

// The files a run holds (a run file's lock) stay held by what the command
// started, after this process lets go of them: a jhon killed while its
// pytest runs on never has that file swept or adopted under it. The
// command's child waits for a file the test makes: no wall-clock race.
func TestRunOneHoldsItsFilesInTheCommand(t *testing.T) {
	dir := tempDir(t)
	file := filepath.Join(dir, "0123456789abcdef.db.2-1.building")
	lock, err := hold(file)
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(dir, "release")
	if o := RunOne(`(while [ ! -e release ]; do sleep 0.05; done) &`, dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Hold: []*os.File{lock}}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	lock.Close()
	if l, held := takeOver(file); !held {
		if l != nil {
			l.Close()
		}
		os.WriteFile(release, nil, 0o644)
		t.Fatal("the lock went with this process's descriptor, while the command's process lives")
	}
	os.WriteFile(release, nil, 0o644)
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if l, held := takeOver(file); !held {
			l.Close()
			return
		}
	}
	t.Error("the lock is still held once the command's process ended")
}

// A deadline's TERM gives the whole group the grace to end, not only the
// shell: what the shell started may still be writing (pytest-testmon's last
// batch) when the shell is gone. The deadline is the wall's clock: the
// subshell sets its trap and says so at once, and 2 s is the margin a
// loaded machine has for that; the cut then waits for the subshell, which
// ends on its own.
func TestADeadlineLetsTheGroupEndWithinItsGrace(t *testing.T) {
	dir := tempDir(t)
	start := time.Now()
	o := RunOne(`(trap 'sleep 0.5; touch ended; exit 0' TERM; touch ready; while :; do sleep 0.05; done) & wait`, dir, Run{Stdout: os.Stderr, Deadline: 2 * time.Second})
	if !exists(filepath.Join(dir, "ready")) {
		t.Fatal("the subshell did not start within the deadline")
	}
	if o.Code != nil {
		t.Errorf("a cut run has no exit code: %+v", o)
	}
	if !exists(filepath.Join(dir, "ended")) {
		t.Error("the group was killed when the shell went, before its grace")
	}
	if took := time.Since(start); took > 2*time.Second+grace {
		t.Errorf("the cut took %v", took)
	}
}

func ExampleCount() {
	fmt.Println(Count(4806))
	// Output: 4,806
}
