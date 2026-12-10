// S1/E3 (P40b T3a): a file pytest-testmon judged in this run — its version on
// disk was not file.fsha, or that was NULL: to be judged — is the run's own
// verdict: the run stores the version it judged and the stale flag of each of
// its fingerprints, and may replace them. Every other file's fingerprints are
// the record's and survive whole; so does every test it holds; and a refusal
// says why, named after the note that says the original was kept, and leaves
// the record as it was.
package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// judged17 is readFixture17 with this run's environment's rows: a test module
// and the source module it ran per test, a fingerprint no test names, a file
// of another environment, a file the record holds no verdict on (fsha NULL: to
// be judged), and a file no Python parses: what the run judged is what its
// record holds rows of, whatever language the project is in.
const judged17 = readFixture17 + `
delete from test; delete from fp; delete from file;
insert into file values(1,1,'test_a.py','a1'),(2,1,'a.py','a2'),(3,1,'test_b.py','b1'),
(4,1,'b.py','b2'),(5,2,'test_two.py','t2'),(6,1,'c.py',null),(7,1,'settings.toml','s1');
insert into fp values(1,1,x'01000000',0),(2,2,x'02000000',0),(3,3,x'03000000',0),
(4,4,x'04000000',0),(5,4,x'05000000',0),(6,3,x'06000000',0),(7,5,x'07000000',0),
(8,6,x'08000000',0),(10,7,x'0A000000',0);
insert into test values(1,1,'::test_a',1,0,0,deps(1,2)),(1,3,'::test_b',2,0,0,deps(3,4)),
(2,5,'::test_two',3,0,0,deps(7));`

// judgedRows is the record's files and the stale flag of each fingerprint, as
// text: a row per file (its fsha, "-" for NULL) and a row per fingerprint.
func judgedRows(t *testing.T, db string) string {
	t.Helper()
	out, err := recordPython(`import sqlite3, sys
from pathlib import Path
c = sqlite3.connect(Path(sys.argv[1]).as_uri() + "?mode=ro", uri=True)
print(" ".join("%s=%s" % (p, s or "-") for p, s in c.execute("select path, fsha from file order by id")))
print(" ".join("%d:%d" % r for r in c.execute("select id, stale from fp order by id")))`, db)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// judgedRefused is the note a refusal of a candidate that would lose history
// shows: the note the original kept, and why.
const judgedRefused = unsafePublish + " (it would lose a test or a fingerprint the record holds)"

// A judged file's rows are the run's: its new version, and the stale flag the
// run computed for each of its fingerprints (set, cleared or replaced). The
// record holds them after the run.
func TestFormat17PublishesTheRunsVerdictOnJudgedFiles(t *testing.T) {
	const files = "test_a.py=a1 a.py=a3 test_b.py=b1 b.py=b2 test_two.py=t2 c.py=- settings.toml=s2"
	for _, tc := range []struct{ name, before, run, rows string }{
		{"a changed file's fingerprints went stale", "",
			"update file set fsha='a3' where id=2; update fp set stale=1 where file_id=2; " +
				"update file set fsha='s2' where id=7; update fp set stale=1 where file_id=7",
			files + "\n1:0 2:1 3:0 4:0 5:0 6:0 7:0 8:0 10:1"},
		{"a changed file's stale flag was cleared", "update fp set stale=1 where file_id=2",
			"update file set fsha='a3' where id=2; update fp set stale=0 where file_id=2",
			"test_a.py=a1 a.py=a3 test_b.py=b1 b.py=b2 test_two.py=t2 c.py=- settings.toml=s1\n" +
				"1:0 2:0 3:0 4:0 5:0 6:0 7:0 8:0 10:0"},
		{"a file the record never judged was judged", "",
			"update file set fsha='c1' where id=6; update fp set stale=1 where file_id=6",
			"test_a.py=a1 a.py=a2 test_b.py=b1 b.py=b2 test_two.py=t2 c.py=c1 settings.toml=s1\n" +
				"1:0 2:0 3:0 4:0 5:0 6:0 7:0 8:1 10:0"},
		{"a changed file's fingerprints were replaced", "",
			"update file set fsha='a3' where id=2; delete from fp where file_id=2; " +
				"insert into fp values(9,2,x'09000000',0); update test set deps=deps(1,9) where name='::test_a'",
			"test_a.py=a1 a.py=a3 test_b.py=b1 b.py=b2 test_two.py=t2 c.py=- settings.toml=s1\n" +
				"1:0 3:0 4:0 5:0 6:0 7:0 8:0 9:0 10:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(tempDir(t), "record.db")
			readFixtureSQL(t, data, judged17+tc.before+";")
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			p.Used("one")
			readFixtureSQL(t, p.File(), tc.run)
			published, why := p.Finish(ptr(0), nil)
			if !published || why != "" || judgedRows(t, data) != tc.rows {
				t.Fatalf("published=%t refusal=%q rows=%q, want %q", published, why, judgedRows(t, data), tc.rows)
			}
		})
	}
}

// What the run did not judge it may not touch: a fingerprint of another file
// lost or restated, a file's version restated, a test the record holds lost.
// The refusal names the loss, and the record is the bytes it was.
func TestFormat17RefusesWhatTheRunDidNotJudge(t *testing.T) {
	// judged is a legitimate verdict on a.py: the run changed it and judged it.
	const judged = "update file set fsha='a3' where id=2; update fp set stale=1 where file_id=2; "
	for _, tc := range []struct{ name, run string }{
		{"a fingerprint of a file the run did not judge is lost", judged + "delete from fp where id=6"},
		{"a test the record holds is lost", judged + "delete from test where name='::test_b'"},
		{"a stale flag of a file the run did not judge", judged + "update fp set stale=1 where id=6"},
		{"a stale flag of another environment's file", judged + "update fp set stale=1 where id=7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(tempDir(t), "record.db")
			readFixtureSQL(t, data, judged17)
			before, err := os.ReadFile(data)
			if err != nil {
				t.Fatal(err)
			}
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			p.Used("one")
			readFixtureSQL(t, p.File(), tc.run)
			published, why := p.Finish(ptr(0), nil)
			after, err := os.ReadFile(data)
			if err != nil || published || why != judgedRefused || string(after) != string(before) {
				t.Fatalf("published=%t refusal=%q unchanged=%t err=%v", published, why, string(after) == string(before), err)
			}
		})
	}
}
