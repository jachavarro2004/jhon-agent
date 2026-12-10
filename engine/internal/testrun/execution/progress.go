package execution

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// A run's progress (T299): while a project's command runs, the run says at a
// steady interval where it is, so the owner and the agent see a long run
// moving with no watch on pytest-testmon's file (which pytest-testmon writes
// every 250 tests). For a pytest command the numbers are the run's own: a
// tiny plugin of Jhon's (jhon_pytest.py here, written once into Jhon's cache
// as _jhon_progress_plugin.py,
// never into the project, no dependency of the project's) that pytest loads
// by its own plugin entry points when its folder is first on PYTHONPATH; it
// writes how far pytest is to a pipe this process reads. A pytest that does
// not load it (PYTHONPATH replaced by the command, plugin autoload off) runs
// as before, its progress the elapsed time and its last output line, as any
// other command's.
//
// The plugin also makes a cut end as a stop does: the first SIGTERM (the
// deadline's, a stop's) becomes the KeyboardInterrupt on which pytest ends
// its session and pytest-testmon writes the tests it finished (T299 part 2).

//go:embed jhon_pytest.py
var pytestPlugin string

// The plugin's dist-info: pytest loads every `pytest11` entry point it
// finds. Version 0.0.0, which pytest-testmon leaves out of the packages it
// keys its record by, in case the plugin's folder is still on sys.path when
// pytest-testmon reads them (the plugin takes it off when loaded).
const (
	pytestPluginModule = "_jhon_progress_plugin"
	pytestPluginMeta   = "Metadata-Version: 2.1\nName: jhon-pytest\nVersion: 0.0.0\n"
	pytestPluginEntry  = "[pytest11]\njhon = " + pytestPluginModule + "\n"
	pytestPluginInfo   = pytestPluginModule + "-0.0.0.dist-info"
)

// pytestPluginDir is the folder holding the plugin, under Jhon's cache
// beside the pytest-testmon records, one per version of it, written once;
// "" when it cannot be written (the run then has no plugin).
func pytestPluginDir() string {
	sum := sha256.Sum256([]byte(pytestPlugin + pytestPluginMeta + pytestPluginEntry))
	dir := filepath.Join(filepath.Dir(testmonDir()), "pytest", hex.EncodeToString(sum[:8]))
	if pluginWritten(dir) {
		return dir
	}
	if os.MkdirAll(filepath.Dir(dir), 0o755) != nil {
		return ""
	}
	tmp := dir + ".tmp-" + strconv.Itoa(os.Getpid()) + "-" + runNumber()
	files := map[string]string{
		pytestPluginModule + ".py":                          pytestPlugin,
		filepath.Join(pytestPluginInfo, "METADATA"):         pytestPluginMeta,
		filepath.Join(pytestPluginInfo, "entry_points.txt"): pytestPluginEntry,
	}
	// The cache is writable from the sandbox (T301, L149 A1): the folder is
	// made new (never one, or a link, planted at its name), its files too.
	ok := os.Mkdir(tmp, 0o755) == nil && os.Mkdir(filepath.Join(tmp, pytestPluginInfo), 0o755) == nil
	for name, body := range files {
		ok = ok && boundedfile.WriteNew(filepath.Join(tmp, name), []byte(body), 0o644) == nil
	}
	// Another run may have written it meanwhile: its folder is as good.
	if !ok || os.Rename(tmp, dir) != nil {
		os.RemoveAll(tmp)
	}
	if pluginWritten(dir) {
		return dir
	}
	return ""
}

// pluginWritten is whether dir holds the plugin as pytestPluginDir writes
// it: its module and its entry point, each a regular file read without
// waiting (T301: the cache is writable from the sandbox).
func pluginWritten(dir string) bool {
	b, err := boundedfile.Read(filepath.Join(dir, pytestPluginModule+".py"), boundedfile.PytestPluginLimit, boundedfile.NoFollow)
	e, eerr := boundedfile.Read(filepath.Join(dir, pytestPluginInfo, "entry_points.txt"), boundedfile.PytestEntryPointsLimit, boundedfile.NoFollow)
	return err == nil && string(b) == pytestPlugin && eerr == nil && string(e) == pytestPluginEntry
}

// RunsPytest is whether command runs pytest: a word `pytest` or `py.test`,
// or a path to one.
func RunsPytest(command string) bool {
	for _, w := range strings.Fields(command) {
		w = strings.Trim(w, `'"`)
		if b := filepath.Base(w); b == "pytest" || b == "py.test" {
			return true
		}
	}
	return false
}

// pluginWanted is whether a pytest command gets Jhon's plugin: not when
// pytest's plugin autoload is off (PYTEST_DISABLE_PLUGIN_AUTOLOAD, in the
// environment or the command), where nothing of Jhon's would be loaded and
// its folder and variables would only reach the tests.
func pluginWanted(command string, env []string) bool {
	if !RunsPytest(command) || strings.Contains(command, "PYTEST_DISABLE_PLUGIN_AUTOLOAD") {
		return false
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PYTEST_DISABLE_PLUGIN_AUTOLOAD="); ok && v != "" {
			return false
		}
	}
	return true
}

// pluginEnv is env with the plugin's folder dir first on PYTHONPATH and the
// pipe w named for it (JHON_PYTEST_FD 3, ExtraFiles' first; JHON_PYTEST_PIPE
// its device and inode, so the plugin writes to no other pipe), the
// command's own PYTHONPATH kept for the plugin to put back, and the
// environments the run may narrow from (Run.Siblings) in
// JHON_PYTEST_SIBLINGS.
func pluginEnv(env []string, dir string, w *os.File, siblings []string) []string {
	var st syscall.Stat_t
	if syscall.Fstat(int(w.Fd()), &st) != nil {
		return env
	}
	out := make([]string, 0, len(env)+4)
	old, had := "", false
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "PYTHONPATH":
			old, had = v, true
			continue
		case "JHON_PYTEST_FD", "JHON_PYTEST_PIPE", "JHON_PYTEST_PYTHONPATH", "JHON_PYTEST_SIBLINGS":
			continue
		}
		out = append(out, kv)
	}
	if len(siblings) > 0 {
		out = append(out, "JHON_PYTEST_SIBLINGS="+strings.Join(siblings, " "))
	}
	path := dir
	if had {
		out = append(out, "JHON_PYTEST_PYTHONPATH="+old)
		if old != "" {
			path += string(os.PathListSeparator) + old
		}
	}
	return append(out, "PYTHONPATH="+path, "JHON_PYTEST_FD=3", fmt.Sprintf("JHON_PYTEST_PIPE=%d:%d", st.Dev, st.Ino))
}

// pytestState is one line of the plugin's.
type pytestState struct {
	Collected *int   `json:"collected"`
	Done      int    `json:"done"`
	Completed string `json:"completed"` // call and teardown observed, not just collected
	// Module is the test module of the last test started.
	Module string `json:"module"`
	// RecordedLeft is the seconds the tests not yet finished took when
	// pytest-testmon last recorded them in the run's environment;
	// EarlierLeft the seconds the nearest earlier environment recorded for
	// EarlierTests of the others (a new uv.lock is a new environment);
	// UnrecordedLeft how many no environment has a duration of; Earlier
	// whether another environment recorded any; Spent the seconds the
	// finished ones took. A plugin from before the earlier environments
	// sends none of those three: zero.
	RecordedLeft   float64 `json:"recorded_left"`
	UnrecordedLeft int     `json:"unrecorded_left"`
	Spent          float64 `json:"spent"`
	EarlierLeft    float64 `json:"earlier_left"`
	EarlierTests   int     `json:"earlier_tests"`
	Earlier        bool    `json:"earlier"`
	// Workers is how many pytest-xdist workers run the tests side by side;
	// 0 for a serial run, and from a plugin from before workers.
	Workers int `json:"workers"`
	// Environment is the name of pytest-testmon's environment for the run
	// (T336), "" when it has none.
	Environment string `json:"environment"`
	// NarrowedFrom is the environment whose tests the plugin copied under
	// the run's, "" for none; OnlyHere and OnlyThere how many packages only
	// the run's environment and only that one has, SiblingSkipped how many
	// of that one's tests its run skipped, which the copy left out.
	NarrowedFrom   string `json:"narrowed_from"`
	OnlyHere       int    `json:"only_here"`
	OnlyThere      int    `json:"only_there"`
	SiblingSkipped int    `json:"sibling_skipped"`
}

// Narrowed is the environment a run narrowed from (Progress.NarrowedFrom):
// From, whose tests Jhon's plugin copied under the run's environment, and
// how many packages only the run's environment (OnlyHere) and only From
// (OnlyThere) has; none differs in version. Skipped is how many tests
// From's run skipped, which the copy left out: pytest-testmon runs them here.
type Narrowed struct {
	From                         string
	OnlyHere, OnlyThere, Skipped int
}

// Progress is where one command of a run is, for its progress lines: how
// long it has run, its last output line, and for a pytest command that
// loaded Jhon's plugin, the plugin's numbers. Write takes the command's
// output.
type Progress struct {
	mu             sync.Mutex
	started        time.Time
	line           []byte
	last           string
	pytest         *pytestState
	env            string
	narrowed       Narrowed
	completed      map[string]map[string]struct{}
	completedBytes int
}

// NewProgress is the progress of a command starting now.
func NewProgress() *Progress { return &Progress{started: time.Now()} }

// Write takes the command's output, keeping its last line.
func (p *Progress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range b {
		if c == '\n' {
			if s := cleanLine(string(p.line)); s != "" {
				p.last = s
			}
			p.line = p.line[:0]
			continue
		}
		if len(p.line) < maxLine {
			p.line = append(p.line, c)
		}
	}
	return len(b), nil
}

// MidLine is whether the command's output so far ends inside a line.
func (p *Progress) MidLine() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.line) > 0
}

// Plugin is whether Jhon's pytest plugin reported from the command.
func (p *Progress) Plugin() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pytest != nil
}

// Environment is the name of pytest-testmon's environment the plugin said
// the run used, when it is one Jhon's runs give (EnvOption): "" otherwise.
func (p *Progress) Environment() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.env
}

// Completed returns only observed calls in this environment. Missing pipe
// messages never authorize replacing a test's recorded dependencies.
func (p *Progress) Completed(env string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(maps.Keys(p.completed[env]))
}

// NarrowedFrom is the environment the plugin said the run narrowed from,
// when it is one Jhon's runs give: none (From "") otherwise.
func (p *Progress) NarrowedFrom() Narrowed {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.narrowed
}

// read takes the plugin's lines from r until it ends.
func (p *Progress) read(r io.Reader) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 0, 4096), 64<<10)
	for s.Scan() {
		var st pytestState
		if json.Unmarshal(s.Bytes(), &st) != nil {
			continue
		}
		p.mu.Lock()
		if envName.MatchString(st.Environment) {
			p.env = st.Environment
			if id := st.Completed; id != "" && p.completedBytes+len(id)+64 <= boundedfile.RecordOutputLimit {
				if p.completed == nil {
					p.completed = make(map[string]map[string]struct{})
				}
				if p.completed[p.env] == nil {
					p.completed[p.env] = make(map[string]struct{})
				}
				if _, seen := p.completed[p.env][id]; !seen {
					p.completed[p.env][id] = struct{}{}
					p.completedBytes += len(id) + 64
				}
			}
		}
		if envName.MatchString(st.NarrowedFrom) {
			p.narrowed = Narrowed{st.NarrowedFrom, st.OnlyHere, st.OnlyThere, st.SiblingSkipped}
		}
		if st.Collected != nil {
			p.pytest = &st
		}
		p.mu.Unlock()
	}
}

// ProgressPace is how many tests must have finished before their pace
// estimates the tests pytest-testmon has no duration of.
const ProgressPace = 10

// ProgressWidth is the width a last output line is cut to.
const ProgressWidth = 100

// Line is where the command is at now, as a progress line says it after
// the project's name: "running 12 min 30 s; 1,234 of 4,806 tests finished
// (25%), now in tests/test_x.py; about 35 min left by the last recorded
// durations", or for any other command "running 2 min 0 s; last output:
// <line>".
func (p *Progress) Line(now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := "running " + Elapsed(now.Sub(p.started))
	if st := p.pytest; st != nil {
		c := *st.Collected
		pct := 0
		if c > 0 {
			pct = st.Done * 100 / c
		}
		out += fmt.Sprintf("; %s of %s tests finished (%d%%)", Count(st.Done), Count(c), pct)
		// Every collected test finished: what is left is pytest's end of
		// session (its teardown, pytest-testmon writing its record), which no
		// duration estimates.
		if st.Done >= c {
			return out + "; pytest is ending its session"
		}
		// Under workers the last test started is one of several: the line
		// says how many run instead.
		if st.Workers > 1 {
			return out + "; " + st.estimate() + fmt.Sprintf(", with %d workers", st.Workers)
		}
		if m := cleanLine(st.Module); m != "" {
			out += ", now in " + m
		}
		return out + "; " + st.estimate()
	}
	last := p.last
	if s := cleanLine(string(p.line)); s != "" {
		last = s
	}
	if last == "" {
		return out + "; no output yet"
	}
	return out + "; last output: " + last
}

// estimate is what is left of a pytest run with tests left: by the
// durations pytest-testmon recorded for the tests left in an earlier run
// (the plugin reads them once, when pytest has collected, before any test of
// this run finished: never one this run is writing), of the run's
// environment, else of the nearest earlier one (new packages, said so), and
// for those no environment has one of, by this run's pace once ProgressPace
// tests finished, said with how many when other packages' durations exist;
// "no estimate yet" before that. A first run has none recorded, so it is
// never said to be estimated by recorded durations. Under pytest-xdist the
// seconds left are divided by the workers, which run the tests side by side
// (with groups, `--dist loadgroup`, only about that).
func (st *pytestState) estimate() string {
	left := max(st.RecordedLeft, 0) + max(st.EarlierLeft, 0)
	if st.UnrecordedLeft > 0 {
		if st.Done < ProgressPace || st.Spent <= 0 {
			return "no estimate yet"
		}
		left += float64(st.UnrecordedLeft) * st.Spent / float64(st.Done)
	}
	// Workers run the tests left side by side: about their share each.
	if st.Workers > 1 {
		left /= float64(st.Workers)
	}
	about := "about " + Left(left) + " left "
	none := Count(st.UnrecordedLeft) + " tests"
	if st.UnrecordedLeft == 1 {
		none = "1 test"
	}
	if st.EarlierTests <= 0 {
		switch {
		case st.UnrecordedLeft <= 0:
			return about + "by the last recorded durations"
		case st.RecordedLeft > 0:
			return about + "by the last recorded durations and this run's pace"
		case st.Earlier:
			return about + "at this run's pace (no recorded duration for " + none + ")"
		}
		return about + "at this run's pace"
	}
	by := "by the durations recorded with the previous packages"
	if st.RecordedLeft > 0 {
		by = "by the last recorded durations and those recorded with the previous packages"
	}
	if st.UnrecordedLeft <= 0 {
		return about + by
	}
	if st.RecordedLeft > 0 {
		by = "by the last recorded durations, those recorded with the previous packages"
	}
	have := " have none)"
	if st.UnrecordedLeft == 1 {
		have = " has none)"
	}
	return about + by + " and this run's pace (" + none + have
}

// Elapsed is a duration as a progress line says it: "45 s", "12 min 30 s",
// "1 h 05 min".
func Elapsed(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min %d s", s/60, s%60)
	}
	return fmt.Sprintf("%d h %02d min", s/3600, s%3600/60)
}

// Left is seconds of an estimate, rounded as it deserves: "40 s", "35 min",
// "1 h 20 min".
func Left(seconds float64) string {
	s := int(seconds + 0.5)
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	m := (s + 30) / 60
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %02d min", m/60, m%60)
}

// Count is n with its thousands grouped: 4,806.
func Count(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + Count(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// escapes are a terminal's control sequences: CSI (colours, cursor moves)
// and OSC (titles, links).
var escapes = lazyregexp.New(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[@-_]`)

// cleanLine is a line of output as a progress line shows it: what follows
// its last carriage return (a progress bar redraws itself), with no control
// or format character (bidi overrides included) or terminal sequence, spaces trimmed, cut to ProgressWidth.
func cleanLine(s string) string {
	s = escapes.ReplaceAllString(s, "")
	if i := strings.LastIndexByte(strings.TrimRight(s, "\r"), '\r'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		// Control and format characters (bidi overrides, zero widths) never
		// reach the owner's terminal or the agent.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > ProgressWidth {
		s = string(r[:ProgressWidth-1]) + "…"
	}
	return s
}
