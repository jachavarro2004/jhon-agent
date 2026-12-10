package execution

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// gitBlobSHA is git's blob sha of content, as a file read from disk is
// versioned: over its CRLF-normalized bytes, as git stores them (P40b E1).
func gitBlobSHA(content string) string {
	b := bytes.ReplaceAll([]byte(content), []byte("\r\n"), []byte("\n"))
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// judgedTree is a checkout holding a file of each kind pytest-testmon
// versions differently: tracked and unmodified, tracked and modified,
// untracked (a .venv's), a CRLF file, a JavaScript file, a file the record
// names and the tree lacks, and one a record holds no version of.
func judgedTree(t *testing.T) string {
	t.Helper()
	root := tempDir(t)
	for rel, content := range map[string]string{
		"lib/same.py":         "x = 1\n",
		"lib/stale.py":        "y = 1\n",
		"lib/edited.py":       "z = 1\n",
		"lib/null.py":         "n = 1\n",
		"lib/view.js":         "export const x = 1;\n",
		".venv/lib/site.py":   "import os\n",
		".venv/lib/grown.py":  "import sys\n\nextra = 1\n",
		"lib/tests/test_a.py": "def test_a():\n    pass\n",
		".gitignore":          ".venv/\n__pycache__/\n",
	} {
		write(t, filepath.Join(root, rel), content)
	}
	gitT(t, root, "init", "-q")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	// A tracked file changed after the commit: git lists it modified, so its
	// version is the one on disk, never the one in the index. lib/crlf.py is
	// never committed, so its version is its bytes' with the line endings
	// normalized, as pytest-testmon reads a file git does not vouch for.
	write(t, filepath.Join(root, "lib/edited.py"), "z = 2\n")
	write(t, filepath.Join(root, "lib/crlf.py"), "a\r\nb\r\n")
	return root
}

// judgedFile is a file of a fixture record, with the version the record
// holds for it: nil is SQL NULL, which pytest-testmon judges.
type judgedFile struct {
	Path string  `json:"path"`
	Fsha *string `json:"fsha"`
}

func sha(s string) *string { return &s }

// judgedTest is a test of a fixture record: its node id, the files its
// fingerprint is of (its own module among them), and what the record holds
// of its last execution.
type judgedTest struct {
	Name     string       `json:"name"`
	Files    []judgedFile `json:"files"`
	Duration float64      `json:"duration"`
	Pending  bool         `json:"pending"`
	Failed   bool         `json:"failed"`
}

type judgedEnv struct {
	Name  string       `json:"name"`
	Tests []judgedTest `json:"tests"`
}

// judgedRecord writes at path a pytest-testmon record of version (15 or 17)
// holding envs, with pytest-testmon's own schema for it.
func judgedRecord(t *testing.T, path string, version int, envs ...judgedEnv) {
	t.Helper()
	b, _ := json.Marshal(envs)
	cmd := exec.Command("python3", "-I", "-c", `import json, sqlite3, struct, sys
path, version, envs = sys.argv[1], int(sys.argv[2]), json.load(sys.stdin)
c = sqlite3.connect(path)
c.executescript("""
create table metadata (dataid text primary key, data text);
create table environment (id integer primary key asc, environment_name text, system_packages text, python_version text);
""" + ("""
create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text);
create table test_execution (id integer primary key asc, environment_id integer, test_name text, duration float, failed bit, forced bit);
create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer, primary key (test_execution_id, fingerprint_id)) without rowid;
""" if version == 15 else """
create table file (id integer primary key, environment_id integer, path text, fsha text, unique (environment_id, path));
create table fp (id integer primary key, file_id integer, checksums blob not null, stale integer not null default 0, unique (file_id, checksums));
create table test (environment_id integer, file_id integer, name text, duration float, failed bit, forced bit, deps blob, primary key (environment_id, file_id, name)) without rowid;
"""))
fp15, files, fp17 = {}, {}, {}
for env in envs:
    eid = c.execute("insert into environment (environment_name, system_packages, python_version) values (?, '', '3.12')", (env["name"],)).lastrowid
    for t in env["tests"]:
        duration = None if t["pending"] else t["duration"]
        failed = 1 if t["failed"] else 0
        if version == 15:
            tid = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, ?, ?, 0)", (eid, t["name"], duration, failed)).lastrowid
            for f in t["files"]:
                key = (f["path"], f["fsha"])
                if key not in fp15:
                    fp15[key] = c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values (?, x'01', 1.0, ?)", (f["path"], f["fsha"])).lastrowid
                c.execute("insert or ignore into test_execution_file_fp values (?, ?)", (tid, fp15[key]))
            continue
        module, _, name = t["name"].partition("::")
        deps = []
        for f in t["files"]:
            if (eid, f["path"]) not in files:
                files[eid, f["path"]] = c.execute("insert into file (environment_id, path, fsha) values (?, ?, ?)", (eid, f["path"], f["fsha"])).lastrowid
                c.execute("insert into fp (file_id, checksums) values (?, x'01')", (files[eid, f["path"]],))
            deps.append(c.execute("select id from fp where file_id = ?", (files[eid, f["path"]],)).fetchone()[0])
        if (eid, module) not in files:
            sys.exit("the fixture names no file of %s" % t["name"])
        c.execute("insert into test values (?, ?, ?, ?, ?, 0, ?)", (eid, files[eid, module], "::" + name, duration, failed, struct.pack("=%dI" % len(deps), *deps)))
c.execute("pragma user_version = %d" % version)
c.commit()`, path, strconv.Itoa(version))
	cmd.Stdin = strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make record: %v: %s", err, out)
	}
}

// The versions pytest-testmon judges a record's files by, for both formats:
// the git index sha of a file git tracks and sees unmodified, else the git
// blob sha of the file's CRLF-normalized bytes, and none for a file that is
// not there; a recorded version that is NULL, differs, or is of a file the
// tree lacks is judged. The .venv's files count too, as they do for
// pytest-testmon, and so does any other language's file.
func TestTestmonJudged(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the record")
	}
	root := judgedTree(t)
	same, stale, edited := gitBlobSHA("x = 1\n"), gitBlobSHA("y = 0\n"), gitBlobSHA("z = 1\n")
	module := sha(gitBlobSHA("def test_a():\n    pass\n"))
	site, grown := gitBlobSHA("import os\n"), gitBlobSHA("import sys\n")
	record := func(path string, version int) {
		t.Helper()
		judgedRecord(t, path, version,
			judgedEnv{"one", []judgedTest{
				{"lib/tests/test_a.py::test_a", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/same.py", sha(same)},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_stale", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/stale.py", sha(stale)},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_edited", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/edited.py", sha(edited)},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_crlf", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/crlf.py", sha(gitBlobSHA("a\r\nb\r\n"))},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_site", []judgedFile{
					{"lib/tests/test_a.py", module}, {".venv/lib/site.py", sha(site)},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_grown", []judgedFile{
					{"lib/tests/test_a.py", module}, {".venv/lib/grown.py", sha(grown)},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_gone", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/gone.py", sha("0123456789abcdef")},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_null", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/null.py", nil},
				}, 1, false, false},
				{"lib/tests/test_a.py::test_view", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/view.js", sha("fedcba9876543210")},
				}, 1, false, false},
			}},
			judgedEnv{"two", []judgedTest{
				{"lib/tests/test_a.py::test_other", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/same.py", sha("other")},
				}, 1, false, false},
			}})
	}
	for _, version := range []int{15, 17} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "history.db")
			record(data, version)
			before, err := os.ReadFile(data)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{".venv/lib/grown.py", "lib/edited.py", "lib/gone.py", "lib/null.py", "lib/stale.py", "lib/view.js"}
			if got, ok := TestmonJudged(root, data, "one"); !ok || !reflect.DeepEqual(got, want) {
				t.Errorf("judged in one: %v, ok=%t, want %v", got, ok, want)
			}
			if got, ok := TestmonJudged(root, data, "two"); !ok || !reflect.DeepEqual(got, []string{"lib/same.py"}) {
				t.Errorf("judged in two: %v, ok=%t, want lib/same.py", got, ok)
			}
			if got, ok := TestmonJudged(root, data, ""); !ok || !slices.Contains(got, "lib/same.py") || !slices.Contains(got, "lib/edited.py") {
				t.Errorf("judged in every environment: %v, ok=%t", got, ok)
			}
			if after, err := os.ReadFile(data); err != nil || !bytes.Equal(before, after) {
				t.Fatalf("the record was changed: %v", err)
			}
		})
	}
}

// What pytest-testmon selects of the files it judges, for both formats: the
// tests whose last recorded execution ran one, the ones the record marks
// failed and the ones it holds as not run yet (TestmonReach).
func TestTestmonJudgedReach(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the record")
	}
	root := judgedTree(t)
	module := sha(gitBlobSHA("def test_a():\n    pass\n"))
	for _, version := range []int{15, 17} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "history.db")
			judgedRecord(t, data, version, judgedEnv{"one", []judgedTest{
				// Reaches the judged file, and the one the record holds as it is.
				{"lib/tests/test_a.py::test_reached", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/stale.py", sha("stale")},
				}, 3, false, false},
				{"lib/tests/test_a.py::test_held", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/same.py", sha(gitBlobSHA("x = 1\n"))},
				}, 5, false, false},
				{"lib/tests/test_a.py::test_failed", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/same.py", sha(gitBlobSHA("x = 1\n"))},
				}, 7, false, true},
				{"lib/tests/test_a.py::test_pending", []judgedFile{
					{"lib/tests/test_a.py", module}, {"lib/same.py", sha(gitBlobSHA("x = 1\n"))},
				}, 0, true, false},
			}})
			judged, ok := TestmonJudged(root, data, "one")
			if !ok || !reflect.DeepEqual(judged, []string{"lib/stale.py"}) {
				t.Fatalf("judged: %v, ok=%t", judged, ok)
			}
			got, ok := TestmonReach(data, "one", judged)
			want := Reach{Tests: 1, Total: 4, Seconds: 3, AllTime: 15, Failed: 1, Passing: 1, Selects: 3, SelectSeconds: 10, Pending: 1}
			if !ok || got != want {
				t.Errorf("reach of the judged files: %#v, ok=%t, want %#v", got, ok, want)
			}
		})
	}
}

// A record that cannot be read is no judge of any file: the caller keeps
// what it had and says so.
func TestTestmonJudgedOfNoRecord(t *testing.T) {
	if _, ok := TestmonJudged(t.TempDir(), filepath.Join(t.TempDir(), "none.db"), ""); ok {
		t.Error("no record judges files")
	}
}
