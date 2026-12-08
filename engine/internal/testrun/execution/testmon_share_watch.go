package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// CountTests is how many test functions (`def test…`, `async def test…`)
// the test modules (test_*.py, *_test.py) of the project at projectPath
// under root define, and in how many modules: what a run of all its tests
// runs, parametrized cases counted once.
func CountTests(root, projectPath string) (tests, modules int) {
	dir := filepath.Join(root, projectPath)
	_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if path != dir && (strings.HasPrefix(e.Name(), ".") || slices.Contains(skippedDirs, e.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !testFile.MatchString(e.Name()) {
			return nil
		}
		if info, err := e.Info(); err != nil || info.Size() > maxReaderBytes {
			return nil
		}
		// Never a FIFO or a device a sandboxed command left (T301).
		b, err := boundedfile.Read(path, maxReaderBytes)
		if err != nil {
			return nil
		}
		if n := len(testDef.FindAllStringIndex(string(b), -1)); n > 0 {
			tests, modules = tests+n, modules+1
		}
		return nil
	})
	return tests, modules
}

// testDef is a test function's definition.
var testDef = lazyregexp.New(`(?m)^[ \t]*(?:async[ \t]+)?def[ \t]+test\w*[ \t]*\(`)

// Watch reads a pytest run's output as it streams, for what its tail may no
// longer hold: how many tests it selected and how far it got, its summary,
// and whether its failures are the environment's.
type Watch struct {
	mu   sync.Mutex
	line []byte
	// selected is -1 until pytest says what it collected.
	selected, percent         int
	passed, failed, errors    int
	summary                   bool
	refusedBy, collectionLine string
	// workers is how many pytest-xdist workers it said run the tests, 0
	// for none.
	workers int
	// refusedIn is the first refusal said in the failures (failureLine),
	// and inFailures whether the output is in their sections.
	refusedIn  string
	inFailures bool
}

// NewWatch is a Watch of a run that has not started.
func NewWatch() *Watch { return &Watch{selected: -1, percent: -1} }

// maxLine bounds the part of one line a Watch keeps.
const maxLine = 4 << 10

func (w *Watch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range p {
		if c == '\n' || c == '\r' {
			w.scan(string(w.line))
			w.line = w.line[:0]
			continue
		}
		if len(w.line) < maxLine {
			w.line = append(w.line, c)
		}
	}
	return len(p), nil
}

var (
	// collectedLine is pytest's `collected 605 items / 28 deselected / 577 selected`.
	collectedLine = lazyregexp.New(`\bcollected (\d+) items?\b`)
	// workersLine is what pytest-xdist says in its place: `4 workers [577 items]`.
	workersLine    = lazyregexp.New(`^(\d+) workers? \[(\d+) items?\]$`)
	deselectedPart = lazyregexp.New(`/ (\d+) deselected\b`)
	selectedPart   = lazyregexp.New(`/ (\d+) selected\b`)
	// percentLine is a progress line's `[ 24%]`.
	percentLine = lazyregexp.New(`\[\s*(\d{1,3})%\]\s*$`)
	// summaryLine is pytest's last line, `=== 3 failed, 2 passed in 1.20s ===`.
	summaryLine = lazyregexp.New(`^=*\s*(\d+ [a-z]+(?:, \d+ [a-z]+)*) in [0-9.]+s\b`)
	summaryPart = lazyregexp.New(`(\d+) (passed|failed|errors?)\b`)
	// serviceDown is a test service refusing or not answering: a database,
	// a cache or a broker that is not up.
	serviceDown = lazyregexp.New(`(?i)connection refused|could not connect to server|connect call failed|error 111 connecting|temporary failure in name resolution`)
	// collectionError is pytest failing to import a test module.
	collectionError = lazyregexp.New(`errors? during collection|ERROR collecting `)
	// sectionLine is a pytest section's header, `==== FAILURES ====`.
	sectionLine = lazyregexp.New(`^=+ (.+?) =+$`)
	// failureLine is a line of a failure wherever it is: a traceback's
	// error line, or the short summary's.
	failureLine = lazyregexp.New(`^(?:E |FAILED |ERROR )`)
)

// failureSections are the sections of pytest's output that hold only the
// failures and errors.
var failureSections = []string{"FAILURES", "ERRORS", "short test summary info"}

func (w *Watch) scan(s string) {
	if m := sectionLine.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		w.inFailures = slices.Contains(failureSections, m[1])
	}
	if m := collectedLine.FindStringSubmatch(s); m != nil {
		collected, _ := strconv.Atoi(m[1])
		w.selected = collected
		if d := deselectedPart.FindStringSubmatch(s); d != nil {
			n, _ := strconv.Atoi(d[1])
			w.selected = collected - n
		}
		if sel := selectedPart.FindStringSubmatch(s); sel != nil {
			w.selected, _ = strconv.Atoi(sel[1])
		}
	}
	if m := workersLine.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		w.workers, _ = strconv.Atoi(m[1])
		w.selected, _ = strconv.Atoi(m[2])
	}
	if m := percentLine.FindStringSubmatch(s); m != nil {
		w.percent, _ = strconv.Atoi(m[1])
	}
	if m := summaryLine.FindStringSubmatch(s); m != nil {
		w.summary, w.passed, w.failed, w.errors = true, 0, 0, 0
		for _, p := range summaryPart.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.Atoi(p[1])
			switch p[2] {
			case "passed":
				w.passed = n
			case "failed":
				w.failed = n
			default:
				w.errors = n
			}
		}
	}
	if serviceDown.MatchString(s) {
		line := shorten(strings.TrimSpace(s), 160)
		if w.refusedBy == "" {
			w.refusedBy = line
		}
		if w.refusedIn == "" && (w.inFailures || failureLine.MatchString(s)) {
			w.refusedIn = line
		}
	}
	if w.collectionLine == "" && collectionError.MatchString(s) {
		w.collectionLine = shorten(strings.TrimSpace(s), 160)
	}
}

func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Refusal is why the run's record is not kept, its failures being the test
// environment's rather than the change's (T255, L1725): its output says a
// test service refused the connection in its failures, or anywhere when no
// test passed (a passing test may log a refusal it retries, T256), pytest
// could not collect a test module, or every one of at least EnvFailureMin
// tests failed and none passed. "" when none is the case, and for a nil Watch. A record
// such a run wrote marks every test it ran failed, and pytest-testmon runs
// every failed test again whatever changed.
func (w *Watch) Refusal() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.line) > 0 {
		w.scan(string(w.line))
		w.line = w.line[:0]
	}
	bad := w.failed + w.errors
	switch {
	case w.refusedIn != "" && bad > 0:
		return "its output says a test service refused the connection (" + w.refusedIn + ")"
	case w.refusedBy != "" && w.passed == 0 && (bad > 0 || !w.summary):
		return "its output says a test service refused the connection (" + w.refusedBy + ")"
	case w.collectionLine != "":
		return "pytest could not collect every test module (" + w.collectionLine + ")"
	case w.summary && w.passed == 0 && bad >= EnvFailureMin:
		return fmt.Sprintf("every one of its %d tests failed", bad)
	}
	return ""
}

// Progress is how far a cut run got, as its output said: "pytest got
// through about 138 of its 577 selected tests (24%)", or with no percent
// said, as its summary counts them (pytest-xdist's dots carry none until a
// line of them fills): "pytest got through 25 of its 45 selected tests
// (55%)"; "" when pytest did not say what it selected.
func (w *Watch) Progress() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.selected < 0 {
		return ""
	}
	if w.percent < 0 {
		if n := w.passed + w.failed + w.errors; w.summary && n > 0 && w.selected > 0 {
			return fmt.Sprintf("pytest got through %d of its %d selected tests (%d%%)", n, w.selected, n*100/w.selected)
		}
		return fmt.Sprintf("pytest selected %d tests and finished none", w.selected)
	}
	return fmt.Sprintf("pytest got through about %d of its %d selected tests (%d%%)", w.selected*w.percent/100, w.selected, w.percent)
}

// Workers is how many pytest-xdist workers the run's output said run its
// tests (0 for none), and how many tests its summary counts finished (-1
// with no summary).
func (w *Watch) Workers() (workers, finished int) {
	if w == nil {
		return 0, -1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.summary {
		return w.workers, -1
	}
	return w.workers, w.passed + w.failed + w.errors
}
