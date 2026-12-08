// Tests for `jhon archive`: the mechanical move of a change directory into
// the archive (the archive step, step 4).
//
// The method is decided before anything moves: a change directory holding a
// tracked file moves with `git mv`, one holding none moves with `mv`. A failed
// `git mv` is reported with git's own message and never falls back. Every
// project is a temporary git repository with one commit, built outside any
// other repository, and the command runs with no inherited GIT_* variable.
package deliver

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	archiveChange = "add-login"
	archiveDate   = "2026-09-23"
)

var (
	archiveSource = filepath.Join("openspec", "changes", archiveChange)
	archiveDest   = filepath.Join("openspec", "changes", "archive", archiveDate+"-"+archiveChange)
	archiveFiles  = map[string]string{
		"proposal.md":        "# Proposal\n",
		"tasks.md":           "- [x] 1.1 done\n",
		"specs/auth/spec.md": "# Auth\n",
	}
)

// archiveProject is a git repository with one commit and the change
// directory written, untracked, its RED before GREEN on record (T223 S2).
func archiveProject(t *testing.T) string {
	t.Helper()
	root := bareArchiveProject(t)
	lddtest.RecordRedGreen(t, filepath.Join(root, archiveSource), true)
	return root
}

// bareArchiveProject is archiveProject with no test run on record.
func bareArchiveProject(t *testing.T) string {
	t.Helper()
	root := support.GitRepo(t, lddtest.Temp(t))
	support.Write(t, filepath.Join(root, archiveSource), archiveFiles)
	return root
}

func archiveMove(t *testing.T, root string, args ...string) support.Result {
	t.Helper()
	return support.Jhon(t, root, support.Env(), append([]string{"archive"}, args...)...)
}

// assertArchived checks that the archived files carry exactly the source
// content.
func assertArchived(t *testing.T, root string) {
	t.Helper()
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, archiveSource)), false, "the source directory is gone")
	for rel, content := range archiveFiles {
		lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveDest, rel)), content, rel)
	}
}

func commitSource(t *testing.T, root string, paths ...string) {
	t.Helper()
	support.Git(t, root, append([]string{"add"}, paths...)...)
	support.Git(t, root, "commit", "-q", "-m", "change")
}

func TestArchiveTrackedUsesGitMv(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	commitSource(t, root, archiveSource)
	r := archiveMove(t, root, archiveChange, archiveDate)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^method: git-mv$`)
	assertArchived(t, root)
	lddtest.Match(t, support.Git(t, root, "ls-files", "--", archiveDest), `proposal\.md`)
	lddtest.Equal(t, support.Git(t, root, "ls-files", "--", archiveSource), "")
}

func TestArchiveUntrackedUsesMv(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	r := archiveMove(t, root, archiveChange, archiveDate)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^method: mv$`)
	lddtest.NoMatch(t, r.Stderr, `fatal`)
	assertArchived(t, root)
	lddtest.Equal(t, support.Git(t, root, "ls-files", "--", archiveDest), "")
}

func TestArchivePartiallyTracked(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	commitSource(t, root, filepath.Join(archiveSource, "proposal.md"))
	r := archiveMove(t, root, archiveChange, archiveDate)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^method: git-mv$`)
	assertArchived(t, root)
}

func TestArchiveFailedGitMvNeverFallsBack(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	commitSource(t, root, archiveSource)
	// A stale index lock makes git refuse to write the index.
	support.Write(t, root, map[string]string{".git/index.lock": ""})
	r := archiveMove(t, root, archiveChange, archiveDate)
	if r.Code == 0 {
		t.Errorf("exit 0: %s", r.Out())
	}
	lddtest.Match(t, r.Stderr, `fatal: Unable to create '.*index\.lock': File exists`)
	lddtest.NoMatch(t, r.Stdout, `(?m)^method: mv$`)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, archiveDest)), false, "no fallback moved the directory")
	for rel, content := range archiveFiles {
		lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveSource, rel)), content, rel)
	}
}

func TestArchiveDestinationCollision(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	support.Write(t, filepath.Join(root, archiveDest), map[string]string{"keep.md": "keep\n"})
	r := archiveMove(t, root, archiveChange, archiveDate)
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stderr, `archive destination collision`)
	lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveDest, "keep.md")), "keep\n")
	lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveSource, "proposal.md")), archiveFiles["proposal.md"])
}

func TestArchiveRefusesBadArguments(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	for _, args := range [][]string{{}, {archiveChange}, {archiveChange, "23-09-2026"}, {"../x", archiveDate}, {"archive", archiveDate}} {
		r := archiveMove(t, root, args...)
		lddtest.Equal(t, r.Code, 2, fmt.Sprintf("%q: %s", args, r.Out()))
		lddtest.Match(t, r.Stderr, `usage:`)
	}
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, archiveSource, "proposal.md")), true)
}

// Docket AJ: tdd-evidence.md, the apply's append-only TDD evidence, lives in
// the change directory, so the archive move carries it with the change,
// byte-identical, whichever method moves it.
func TestArchiveCarriesTDDEvidence(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method  string
		tracked bool
	}{{"git mv", true}, {"mv", false}} {
		t.Run("tdd-evidence.md moves with the change, byte-identical ("+c.method+")", func(t *testing.T) {
			t.Parallel()
			root := archiveProject(t)
			evidence := "# TDD Evidence — add-login\n\n## Run 1 — 2026-09-20T10:00:00Z\nsession: unknown\ncommit: unknown\n"
			support.Write(t, filepath.Join(root, archiveSource), map[string]string{"tdd-evidence.md": evidence})
			if c.tracked {
				commitSource(t, root, archiveSource)
			}
			r := archiveMove(t, root, archiveChange, archiveDate)
			lddtest.Equal(t, r.Code, 0, r.Out())
			lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveDest, "tdd-evidence.md")), evidence)
			_, err := os.Stat(filepath.Join(root, archiveSource, "tdd-evidence.md"))
			lddtest.Equal(t, os.IsNotExist(err), true, "the source evidence is gone")
		})
	}
}

// T223 S1: the archive reference names where `jhon status --json` reports
// a change's RED before GREEN, and that path holds it in the real JSON:
// true once the change's RED before GREEN is on record, false with a GREEN
// alone.
func TestArchiveDocNamesTheRealRedBeforeGreenField(t *testing.T) {
	t.Parallel()
	doc := support.Read(t, support.Path("prose", "skills", "ldd", "references", "archive.md"))
	m := regexp.MustCompile("\\(`([\\w.]+)` in `jhon status --json`\\)").FindStringSubmatch(strings.Join(strings.Fields(doc), " "))
	if m == nil {
		t.Fatalf("archive.md names no field of `jhon status --json`:\n%s", doc)
	}
	at := func(s map[string]any) any {
		var v any = s
		for _, k := range strings.Split(m[1], ".") {
			o, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = o[k]
		}
		return v
	}
	root := archiveProject(t)
	lddtest.Equal(t, at(lddtest.StatusJSON(t, root, archiveChange)), true, m[1]+" with its RED before GREEN on record")
	green := bareArchiveProject(t)
	lddtest.RecordRedGreen(t, filepath.Join(green, archiveSource), false)
	lddtest.Equal(t, at(lddtest.StatusJSON(t, green, archiveChange)), false, m[1]+" with a GREEN alone")
}

// T223 S2: `jhon archive` refuses a change with no RED before GREEN on
// record, the fact `jhon status --json` reports as tests.red_before_green:
// exit 1, nothing on stdout, nothing moved, and a message that names what
// is missing, how to record it, and that no route archives without it.
func TestArchiveRefusesWithoutRedBeforeGreen(t *testing.T) {
	t.Parallel()
	want := lddtest.Refusal(archiveChange, "openspec")
	for name, setup := range map[string]func(t *testing.T, dir string){
		"no run on record": func(t *testing.T, dir string) {},
		"a GREEN alone":    func(t *testing.T, dir string) { lddtest.RecordRedGreen(t, dir, false) },
		"a RED alone": func(t *testing.T, dir string) {
			support.Write(t, dir, map[string]string{"execution-record.json": `{"timestamp":"2026-09-20T10:00:00.000Z","complete":true,"scope":"full",` +
				`"executions":[{"project":".","command":"false","status":"fail","exit_code":1}],"history":[]}` + "\n"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := bareArchiveProject(t)
			setup(t, filepath.Join(root, archiveSource))
			if s := lddtest.StatusJSON(t, root, archiveChange); s["tests"] != nil {
				lddtest.Equal(t, s["tests"].(map[string]any)["red_before_green"], false, "status reports the same fact")
			}
			r := archiveMove(t, root, archiveChange, archiveDate)
			lddtest.Equal(t, r.Code, 1, r.Out())
			lddtest.Equal(t, r.Stdout, "", "nothing on stdout")
			lddtest.Equal(t, r.Stderr, want)
			lddtest.Equal(t, lddtest.Exists(filepath.Join(root, archiveDest)), false, "nothing was moved")
			lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "openspec", "changes", "archive")), false, "no archive directory")
			for rel, content := range archiveFiles {
				lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveSource, rel)), content, rel)
			}
		})
	}
	// PRESERVE: a usage error and a missing source are reported as before,
	// ahead of the record.
	root := bareArchiveProject(t)
	r := archiveMove(t, root, archiveChange)
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Match(t, r.Stderr, `^usage: jhon archive <change-name> <YYYY-MM-DD>`)
	r = archiveMove(t, root, "ghost", archiveDate)
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, r.Stderr, "archive source "+filepath.Join("openspec", "changes", "ghost")+" is not a directory; nothing was moved.\n")
}

// PRESERVE (T223 S2): with its RED before GREEN on record, a change is
// archived exactly as before: the method, the readback, and every file,
// the execution record with them.
func TestArchiveWithRedBeforeGreenMovesAsBefore(t *testing.T) {
	t.Parallel()
	root := archiveProject(t)
	record := support.Read(t, filepath.Join(root, archiveSource, "execution-record.json"))
	r := archiveMove(t, root, archiveChange, archiveDate)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^method: mv\nreadback: diff -r <snapshot> `+regexp.QuoteMeta(archiveDest)+`\nreadback: empty$`)
	assertArchived(t, root)
	lddtest.Equal(t, support.Read(t, filepath.Join(root, archiveDest, "execution-record.json")), record)
}

// T223 S2 (L4, A3): a change whose route records no tests by design, one
// that alters no behaviour, archives with no RED before GREEN, while its
// diff against the default branch is not empty; once that diff is empty
// (after its merge) it is refused, as a change that alters behaviour is.
// `jhon status` agrees: archive where archive takes it, apply where not.
func TestArchiveExemptsAChangeThatAltersNoBehaviour(t *testing.T) {
	t.Parallel()
	project := func(t *testing.T, files map[string]string) (root, def string) {
		t.Helper()
		root = support.GitRepo(t, lddtest.Temp(t))
		def = strings.TrimSpace(support.Git(t, root, "rev-parse", "--abbrev-ref", "HEAD"))
		support.Write(t, root, map[string]string{"src/app.py": "X = 1\n", "tests/test_app.py": "def test_x():\n    pass\n"})
		lddtest.Commit(t, root, "base")
		support.Git(t, root, "checkout", "-q", "-b", "feat/c1")
		support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Intent\nDelivers: the guide\n\n- [x] 1.1 guide\n"})
		support.Write(t, root, files)
		return root, def
	}
	refused := func(t *testing.T, root, what string) {
		t.Helper()
		s := lddtest.StatusJSON(t, root, "c1")
		lddtest.Equal(t, s["next"] == "archive", false, what, s["next"], s["notes"])
		if s["next"] == "apply" {
			lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^no RED before GREEN on record for c1: "), true, what, s["notes"])
		}
		r := archiveMove(t, root, "c1", archiveDate)
		lddtest.Equal(t, r.Code, 1, what, r.Out())
		lddtest.Equal(t, r.Stdout, "", what)
		lddtest.Equal(t, r.Stderr, lddtest.Refusal("c1", "openspec"), what)
		lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "openspec/changes/c1/tasks.md")), true, what, "nothing was moved")
	}

	// A docs-only change with a diff: no RED needed, said in one line.
	docs, _ := project(t, map[string]string{"docs/guide.md": "# Guide\n"})
	s := lddtest.StatusJSON(t, docs, "c1")
	lddtest.Equal(t, s["route"].(map[string]any)["behaviour"], false, s["route"])
	lddtest.Equal(t, s["next"], "archive", s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "RED before GREEN"), false, s["notes"])
	r := archiveMove(t, docs, "c1", archiveDate)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.Stderr, "")
	lddtest.Match(t, r.Stdout, `^no RED before GREEN needed: c1 alters no behaviour \(every file outside openspec/ that differs from the default branch is a test or a document\)\nmethod: mv\n`)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(docs, "openspec/changes/archive", archiveDate+"-c1", "tasks.md")), true, "archived")

	// The same change once merged: its diff is empty, no exemption.
	merged, def := project(t, map[string]string{"docs/guide.md": "# Guide\n"})
	lddtest.Commit(t, merged, "c1")
	support.Git(t, merged, "branch", "-f", def, "HEAD")
	refused(t, merged, "the docs-only change after its merge")

	// A change that alters behaviour, its diff not empty.
	code, _ := project(t, map[string]string{"src/app.py": "X = 2\n"})
	refused(t, code, "a behaviour change")
}

// T223 (verify L5): an umbrella is split, never applied: its status names
// no RED before GREEN to record.
func TestUmbrellaStatusOwesNoRedBeforeGreenNote(t *testing.T) {
	t.Parallel()
	root := support.GitRepo(t, lddtest.Temp(t))
	support.Git(t, root, "checkout", "-q", "-b", "feat/u")
	support.Write(t, root, map[string]string{"openspec/changes/u/exploration.md": "# e\n"})
	s := lddtest.StatusJSON(t, root, "u")
	lddtest.Equal(t, s["next"], "start-change", s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^no RED before GREEN on record"), false, s["notes"])
	lddtest.Equal(t, s["command"] == nil || s["command"] == "", true, s["command"])
}
