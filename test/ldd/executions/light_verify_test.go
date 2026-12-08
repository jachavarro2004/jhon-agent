package executions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A light verify at slice close (T31.5, L252 C, L311 (1)): the verify agent
// reads the diff and the tests, runs the focused tests, and records its
// verdict with `jhon executions verify <change> --verdict pass|fail`, a note
// beside the change's RED and GREEN runs, with or without a folder.

func TestExecutionsVerifyWritesTheNote(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, change, record string }{
		{"folder", "c1", lddtest.Record},
		{"folderless", lddtest.SmallChange, lddtest.SmallRecord},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := lddtest.SmallRepo(t)
			if c.change == "c1" {
				support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Intent\nDelivers: B is 1\n"})
			}
			lddtest.RedGreenRuns(t, root, c.change)
			r := lddtest.JhonGit(t, root, "executions", "verify", c.change, "--verdict", "pass", "--note", "read the diff; focused tests pass")
			lddtest.Equal(t, r.Code, 0, r.Stderr)
			lddtest.Match(t, r.Stdout, `^light verify pass recorded for `+c.change+` \(tree [0-9a-f]{40}\) in `+c.record+"\n$")
			notes := lddtest.LightVerifyNotes(t, filepath.Join(root, c.record))
			if len(notes) != 1 {
				t.Fatalf("one note: %v", notes)
			}
			note := notes[0].(map[string]any)
			lddtest.Equal(t, note["verdict"], "pass")
			lddtest.Equal(t, note["note"], "read the diff; focused tests pass")
			lddtest.Match(t, note["tree"].(string), `^[0-9a-f]{40}$`)
			lddtest.Match(t, note["timestamp"].(string), `^\d{4}-\d\d-\d\dT`)
			k := lddtest.Keys(t, []byte(support.Read(t, filepath.Join(root, c.record))))
			lddtest.Equal(t, k[len(k)-1], "light_verify", "additive, at the end of the record")

			raw := []byte(lddtest.JhonGit(t, root, "status", c.change, "--json").Stdout)
			tests := lddtest.Field(t, raw, "tests")
			tk := lddtest.Keys(t, tests)
			lddtest.Equal(t, tk[len(tk)-1], "light_verify", "last in the tests object")
			lv := lddtest.Object(t, string(lddtest.Field(t, tests, "light_verify")))
			lddtest.Equal(t, lv["verdict"], "pass")
			lddtest.Equal(t, lv["tree"], note["tree"])

			// --json prints the note; a later run keeps the notes.
			j := lddtest.JhonGit(t, root, "executions", "verify", c.change, "--verdict", "fail", "--json")
			lddtest.Equal(t, j.Code, 0, j.Stderr)
			lddtest.Equal(t, lddtest.Object(t, j.Stdout)["verdict"], "fail")
			lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", c.change, "--force").Code, 0)
			lddtest.Equal(t, len(lddtest.LightVerifyNotes(t, filepath.Join(root, c.record))), 2, "a run keeps the notes")
		})
	}
}

func TestExecutionsVerifyRefusesBadInput(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	r := lddtest.JhonGit(t, root, "executions", "verify", lddtest.SmallChange, "--verdict", "pass")
	lddtest.Equal(t, r.Code, 2, "no run on record")
	lddtest.Equal(t, r.Stderr, "jhon executions: no run on record for "+lddtest.SmallChange+": a light verify judges a tested change; run `jhon executions run "+lddtest.SmallChange+"` first\n")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, lddtest.SmallRecord)), false, "nothing written")
	lddtest.RedGreenRuns(t, root, lddtest.SmallChange)
	before := support.Read(t, filepath.Join(root, lddtest.SmallRecord))
	for _, args := range [][]string{
		{"executions", "verify", lddtest.SmallChange},
		{"executions", "verify", lddtest.SmallChange, "--verdict", "maybe"},
		{"executions", "verify", lddtest.SmallChange, "--verdict"},
		{"executions", "verify", "--verdict", "pass"},
	} {
		r := lddtest.JhonGit(t, root, args...)
		lddtest.Equal(t, r.Code, 2, args)
		lddtest.Equal(t, r.Stdout, "", args)
		lddtest.Match(t, r.Stderr, `usage: jhon executions verify <change> --verdict pass\|fail \[--note <text>\] \[--json\] \[--root <project>\]`, args)
	}
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.SmallRecord)), before, "a refused verify writes nothing")
	// `run` is unchanged.
	r = lddtest.JhonGit(t, root, "executions", "nope", lddtest.SmallChange)
	lddtest.Equal(t, r.Code, 2)
	lddtest.Match(t, r.Stderr, `usage: jhon executions run \[<change>\]`)
}

const lightVerifyDue = `^light verify due for feat-small-fix: its GREEN run is newer than its last light verify; launch the ` + "`jhon-checker`" + ` agent in light mode \(read the diff and the tests, run the focused tests\), which records ` + "`jhon executions verify feat-small-fix --verdict pass\\|fail`$"

// Status asks for the light verify when the RED before GREEN run is newer
// than the last one (or there is none), and only for a change that alters
// behaviour; next is never moved by it.
func TestStatusAsksForTheLightVerify(t *testing.T) {
	t.Parallel()
	// Over the advisory size, so not small: a small change keeps no light
	// verify (T146g G3).
	root := lddtest.SmallRepo(t)
	support.Write(t, root, map[string]string{"a/big.go": "package a\n\n" + strings.Repeat("var _ = 1\n", 450)})
	lddtest.RedGreenRuns(t, root, lddtest.SmallChange)
	s := lddtest.StatusJSON(t, root, lddtest.SmallChange)
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], lightVerifyDue), true, s["notes"])
	next := s["next"]
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "verify", lddtest.SmallChange, "--verdict", "pass").Code, 0)
	s = lddtest.StatusJSON(t, root, lddtest.SmallChange)
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], `^light verify due`), false, s["notes"])
	lddtest.Equal(t, s["next"], next, "next stays as computed")
	// A newer run asks again.
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange, "--force").Code, 0)
	lddtest.Equal(t, lddtest.AnyMatch(lddtest.StatusJSON(t, root, lddtest.SmallChange)["notes"], lightVerifyDue), true, "a newer run")

	// A change to tests and documents alone is never asked.
	passive := lddtest.SmallRepo(t)
	os.Remove(filepath.Join(passive, "a/b.go"))
	lddtest.RedGreenRuns(t, passive, lddtest.SmallChange)
	lddtest.Equal(t, lddtest.AnyMatch(lddtest.StatusJSON(t, passive, lddtest.SmallChange)["notes"], `^light verify due`), false, "a passive change")
}
