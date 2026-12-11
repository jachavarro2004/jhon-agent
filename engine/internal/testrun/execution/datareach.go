package execution

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// testmonReachers prints, as JSON, for a record and the files named after it,
// each file some test's last execution ran and the names of those tests.
// Each test's last execution is found once, as a set, not again for every
// row the files' fingerprints join (P42: 98 s on a record of 5 environments).
const testmonReachers = testmonReadDB + `import json
` + testmonEnvRows + `
files = sys.argv[3:]
te = rows(c, sys.argv[2], files)
out = {}
if files:
    q = "select f.filename, t.test_name from " + te + " t join test_execution_file_fp x on x.test_execution_id = t.id join file_fp f on f.id = x.fingerprint_id where t.id in (select max(id) from " + te + " group by test_name) and f.filename in (" + ",".join("?" * len(files)) + ") order by f.filename, t.test_name"
    for f, name in c.execute(q, files):
        if name not in out.setdefault(f, []):
            out[f].append(name)
print(json.dumps(out))`

// TestmonReachers is, for each of files (relative to the record's rootdir,
// the repository's top level) that a test of the record at data ran in its
// last execution, the names of those tests (`<path>::<test>`): by file, as
// TestmonReach counts them, in the environment env (every test's when ""). ok
// is false when there is no record or python3 cannot read it.
func TestmonReachers(data, env string, files []string) (map[string][]string, bool) {
	// Anything planted at the record in the cache is none (T312).
	out, found, err := queryRecord(testmonReachers, data, append([]string{env}, files...)...)
	if !found || err != nil {
		return nil, false
	}
	reach := map[string][]string{}
	if json.Unmarshal(out, &reach) != nil {
		return nil, false
	}
	return reach, true
}

// testmonHeld prints, as JSON, those of the test modules named after a
// record that it holds a test of (`<module>::<test>`).
const testmonHeld = testmonReadDB + `import json
` + testmonEnvRows + `
held = {r[0] for r in c.execute("select distinct substr(test_name, 1, instr(test_name, '::') - 1) from " + rows(c, sys.argv[2]) + " where instr(test_name, '::') > 0")}
print(json.dumps([m for m in sys.argv[3:] if m in held]))`

// TestmonHeld is those of modules (test modules relative to the record's
// rootdir, the repository's top level) that the record at data holds a test
// of, in their order: what pytest-testmon can narrow, since a test it holds
// no record of (a new module's) it runs whatever changed. Only the tests of
// the environment env count (every test when ""). ok is false when there is
// no record or python3 cannot read it.
func TestmonHeld(data, env string, modules []string) ([]string, bool) {
	// Anything planted at the record in the cache is none (T312).
	out, found, err := queryRecord(testmonHeld, data, append([]string{env}, modules...)...)
	if !found || err != nil {
		return nil, false
	}
	var held []string
	if json.Unmarshal(out, &held) != nil {
		return nil, false
	}
	return held, true
}

// Unheld is what a project's pytest-testmon record holds of the test modules
// pytest collects in it (TestmonUnheld): pytest-testmon runs every test it
// holds no record of whatever changed, so a record that holds few of them (one
// a change of the test environment emptied and a run narrowed to a few
// modules then rebuilt) runs most of the suite on every run (T291, L70).
type Unheld struct {
	// Modules is the collected test modules, relative to the project, that
	// define a test and that the record holds none of, the change's own left
	// out; Tests the test functions they define (counted as CountTests does).
	Modules []string
	Tests   int
	// Held is how many of the collected test modules the record holds a test
	// of, and All how many define a test; AllTests their test functions.
	Held, All, AllTests int
}

// Wide is whether the modules the record holds none of define at least
// EnvFailureMin test functions and at least WideShare (half) of the
// project's: a run of them is about a first run, which no recorded duration
// estimates.
func (u Unheld) Wide() bool {
	return u.Tests >= EnvFailureMin && float64(u.Tests) >= WideShare*float64(u.AllTests)
}

// Named is whether the modules the record holds none of are worth saying:
// at least EnvFailureMin test functions.
func (u Unheld) Named() bool { return u.Tests >= EnvFailureMin }

// TestmonUnheld is what the record at data holds of the test modules pytest
// collects in the project at projectPath under root by the project's own
// configuration (pytestCollected; top is the record's rootdir, the
// repository's top level), those of candidates nested in it (projects with
// a test command of their own) left to them, and touched (relative to the
// project: the change's own, new to the record as a matter of course) left
// out. A module pytest never collects is never one pytest-testmon runs, so
// it is never counted (T291, L75 B3). Only the tests of the environment env
// count (every test when ""). ok is false when the record or the
// configuration cannot be read: nothing is then counted, and the run is
// narrowed by pytest-testmon as before.
func TestmonUnheld(top, root, projectPath, data, env string, candidates, touched []string) (Unheld, bool) {
	var u Unheld
	var byTop []string
	at, tests := map[string]string{}, map[string]int{}
	dir := filepath.Join(root, projectPath)
	skip := map[string]bool{}
	for _, p := range candidates {
		if p != projectPath && p != "." && (projectPath == "." || strings.HasPrefix(p, projectPath+"/")) {
			skip[filepath.Join(root, p)] = true
		}
	}
	read := pytestCollected(top, dir, skip, func(abs string) {
		if info, err := os.Stat(abs); err != nil || info.Size() > maxReaderBytes {
			return
		}
		b, err := boundedfile.ReadFile(abs)
		if err != nil {
			return
		}
		n := len(testDef.FindAllStringIndex(string(b), -1))
		rel, err1 := filepath.Rel(dir, abs)
		t, err2 := filepath.Rel(top, abs)
		if n == 0 || err1 != nil || err2 != nil {
			return
		}
		u.All, u.AllTests = u.All+1, u.AllTests+n
		t = filepath.ToSlash(t)
		byTop, at[t], tests[t] = append(byTop, t), rel, n
	})
	if !read {
		return Unheld{}, false
	}
	held, ok := TestmonHeld(data, env, byTop)
	if !ok {
		return Unheld{}, false
	}
	for _, t := range byTop {
		if slices.Contains(held, t) {
			u.Held++
			continue
		}
		if slices.Contains(touched, at[t]) {
			continue
		}
		u.Modules, u.Tests = append(u.Modules, at[t]), u.Tests+tests[t]
	}
	return u, true
}
