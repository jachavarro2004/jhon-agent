package execution

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// testmonJudgedFiles prints, as JSON, each file the record at data holds
// fingerprints of in the environment env (every environment's when it is
// ""), with the version (fsha) the record holds for it: null when the record
// holds none, which pytest-testmon judges.
//
// Format 15 keeps one file_fp per (filename, fsha) shared by every
// environment's tests; format 17 keeps a file per (environment, path). Either
// way the files are the ones a test of that environment depends on, which is
// what pytest-testmon judges (DB.all_filenames, its `EXISTS (SELECT 1 FROM
// fp ...)`: a file the record holds no fingerprint of changes no test).
const testmonJudgedFiles = testmonReadDB + `import json, sys
env = sys.argv[2]
if c.execute("pragma user_version").fetchone()[0] == 17:
    q = "select f.path, f.fsha from file f where exists (select 1 from fp where fp.file_id = f.id)"
    q += " and f.environment_id in (select id from environment where environment_name = ?)" if env else ""
else:
    q = "select distinct f.filename, f.fsha from test_execution te join test_execution_file_fp x on x.test_execution_id = te.id join file_fp f on f.id = x.fingerprint_id"
    q += " where te.environment_id in (select id from environment where environment_name = ?)" if env else ""
print(json.dumps([[p, s] for p, s in c.execute(q, (env,) if env else ())]))`

// TestmonJudged is the files of the record at data that pytest-testmon will
// judge for the tree at top, the repository's top level: those it holds
// fingerprints of in the environment env (every environment's when "") whose
// recorded version (fsha) is NULL, differs from the tree's, or is of a file
// the tree lacks. pytest-testmon judges a file whose version on disk is not
// file.fsha (and every fingerprint of a NULL one), so this is what it
// selects its tests by after a change no `git diff` names: a file another
// checkout of the record recorded, or one of the .venv's (P40b E1).
//
// The tree's version is pytest-testmon's own (get_source_sha): the git index
// blob sha for a file git tracks and sees unmodified, as `git ls-files
// --stage -m` reports it, else the git blob sha of its CRLF-normalized
// bytes, and none for a file that is not there or not a regular file. The
// record is read, never written (queryRecord). ok is false when python3
// cannot read it: the caller then estimates what it did before.
func TestmonJudged(top, data, env string) ([]string, bool) {
	out, found, err := queryRecord(testmonJudgedFiles, data, env)
	if !found || err != nil {
		return nil, false
	}
	var rows [][]*string
	if json.Unmarshal(out, &rows) != nil {
		return nil, false
	}
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) != 2 || r[0] == nil {
			return nil, false
		}
		paths = append(paths, *r[0])
	}
	shas := treeShas(top, paths)
	var judged []string
	for _, r := range rows {
		want, have := r[1], shas[*r[0]]
		// One filename may hold several recorded versions in format 15 (one
		// per block checksum); any of them that the tree does not have is
		// judged, and its tests with it.
		if want == nil || have == nil || *want != *have {
			judged = append(judged, *r[0])
		}
	}
	slices.Sort(judged)
	return slices.Compact(judged), true
}

// treeShas is the version pytest-testmon gives each of paths in the tree at
// top: the git index blob sha for one git tracks and sees unmodified, else
// the git blob sha of its CRLF-normalized bytes, and none for a file that is
// not there. A path that does not stay inside top is none (a planted record
// names no file outside the tree).
func treeShas(top string, paths []string) map[string]*string {
	index := gitIndex(top)
	out := make(map[string]*string, len(paths))
	for _, p := range paths {
		if sha, tracked := index[p]; tracked {
			out[p] = &sha
			continue
		}
		if !filepath.IsLocal(p) {
			continue
		}
		// The tree is a checkout a command may write: a FIFO, a device or a
		// file past the limit is no version of anything (boundedfile).
		b, err := boundedfile.ReadFile(filepath.Join(top, p))
		if err != nil {
			continue
		}
		sha := blobSha(b)
		out[p] = &sha
	}
	return out
}

// gitIndex is the blob sha of each file git tracks and sees unmodified in
// the tree at top, as pytest-testmon reads them (`git ls-files --stage -m`
// in the rootdir): a path listed at more than one place is modified, and has
// none. Empty when git cannot read the tree, as there every file is read.
func gitIndex(top string) map[string]string {
	out := map[string]string{}
	if top == "" {
		return out
	}
	cmd := exec.Command("git", "ls-files", "--stage", "-m")
	cmd.Dir = top
	b, err := cmd.Output()
	if err != nil {
		return out
	}
	var modified []string
	for _, line := range strings.Split(string(b), "\n") {
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			continue
		}
		stage, name, ok := strings.Cut(parts[2], "\t")
		if !ok || stage == "" || parts[1] == "" {
			continue
		}
		if _, listed := out[name]; listed {
			modified = append(modified, name)
			continue
		}
		out[name] = parts[1]
	}
	for _, name := range modified {
		delete(out, name)
	}
	return out
}

// blobSha is git's blob sha of b as pytest-testmon computes it for a file it
// reads: over the CRLF-normalized bytes, the header naming their length
// (bytes_to_string_and_fsha), so it equals the index entry of a file git
// stores with its line endings normalized.
func blobSha(b []byte) string {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
