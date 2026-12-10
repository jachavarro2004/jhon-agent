package execution

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A plan-time format decision cannot authorize replacing a different
// format published after checkout. Model that ordering without sleeps.
func TestFinishingCheckoutPreservesNewSharedFormat(t *testing.T) {
	dir := tempDir(t)
	data := filepath.Join(dir, "history.db")
	testmonFake(t, data, 1, 0)
	p, err := CheckOut(data)
	if err != nil {
		t.Fatal(err)
	}
	readFixtureSQL(t, p.File(), "update test_execution set duration=2;")
	other := filepath.Join(dir, "new-publication.db")
	readFixtureSQL(t, other, "pragma user_version=99; create table history(id integer); insert into history values(1);")
	want, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, data); err != nil {
		t.Fatal(err)
	}
	published, _ := p.Finish(ptr(0), NewWatch())
	got, err := os.ReadFile(data)
	if err != nil || published || string(got) != string(want) {
		t.Fatalf("newer, unknown shared format was not preserved: published=%t unchanged=%t err=%v", published, string(got) == string(want), err)
	}
}

func TestUnsupportedHistoryIsNeitherAdoptedNorCheckedOut(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", tempDir(t))
	top := tempDir(t)
	gitT(t, top, "init", "-q")
	old := legacyTestmonData(top, "svc")
	write(t, old, "unsupported")
	shared := TestmonData(top, "svc")
	if exists(shared) {
		t.Error("unsupported legacy history adopted")
	}
	if p, err := CheckOut(old); err == nil {
		p.Finish(nil, nil)
		t.Error("unsupported private history accepted")
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != "unsupported" || len(beside(t, old, shared)) != 0 {
		t.Fatal("rejection changed the source or left private files")
	}
}

func TestReadsAndPublishesAtLiteralSQLitePath(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "cache")
	data := filepath.Join(prefix+"#scratch", "history.db")
	testmonFake(t, data, 1, 1)
	// Only a missing module (not a removed case in a collected module) is restored.
	readFixtureSQL(t, data, "update test_execution set test_name='lib/tests/test_missing.py::test_pending' where duration is null")
	defer func() {
		if _, err := os.Lstat(prefix); !os.IsNotExist(err) {
			t.Errorf("truncated prefix: stat=%v", err)
		}
	}()
	const module = "lib/tests/test_a.py"
	if envs, ok := TestmonEnvironments(data); !ok || strings.Join(envs, ",") != "default" {
		t.Errorf("environments=%v ok=%t", envs, ok)
	}
	if held, ok := TestmonHeld(data, "default", []string{module}); !ok || strings.Join(held, ",") != module {
		t.Errorf("held=%v ok=%t", held, ok)
	}
	if reach, ok := TestmonReachers(data, "default", []string{module}); !ok || len(reach[module]) != 2 {
		t.Errorf("reach=%v ok=%t", reach, ok)
	}
	p, err := CheckOut(data)
	if err != nil {
		t.Fatal(err)
	}
	readFixtureSQL(t, p.File(), `update test_execution set duration=4 where duration is not null;
delete from test_execution_file_fp where test_execution_id in (select id from test_execution where duration is null);
delete from test_execution where duration is null`)
	if published, why := p.Finish(ptr(0), nil); !published || why != "" {
		t.Fatalf("not published: %q", why)
	}
	if got, ok := TestmonReach(data, "", []string{module}); !ok || got.Seconds != 4 || got.Pending != 1 {
		t.Fatalf("published reach=%+v ok=%t", got, ok)
	}
}

func TestPrivateCopyMustMatchPlannedSelector(t *testing.T) {
	for _, run := range []struct{ present, match bool }{{false, true}, {true, false}, {true, true}} {
		data := filepath.Join(tempDir(t), "record.db")
		if run.present {
			testmonFake(t, data, 1, 0)
		}
		pin := "2.4.1"
		if !run.match {
			pin = "2.4.2"
		}
		p, err := CheckOutIn(data, "", "TESTMON_DATAFILE="+shq(data)+" uv run --with 'pytest-testmon=="+pin+"' pytest")
		if p != nil {
			p.Finish(nil, nil)
		}
		if (err == nil) != (run.present && run.match) || exists(data) != run.present || len(beside(t, data)) != 0 {
			t.Fatalf("present=%t, matching pin=%t, got %v", run.present, run.match, err)
		}
	}
}

func TestPublicationKeepsInPlaceWriter(t *testing.T) {
	for _, mode := range []string{"committed", "wal", "checkpointed", "active", "active-candidate"} {
		t.Run(mode, func(t *testing.T) {
			data := filepath.Join(tempDir(t), "record.db")
			recordLabel(t, data, "original")
			if mode != "committed" {
				if _, err := recordPython(`import sqlite3,sys
sqlite3.connect(sys.argv[1]).execute('pragma journal_mode=wal')`, data); err != nil {
					t.Fatal(err)
				}
			}
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			recordLabel(t, p.File(), "candidate")
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			writerFile, want := data, "writer"
			if mode == "active-candidate" {
				writerFile, want = p.File(), "original"
			}
			cmd := exec.CommandContext(ctx, "python3", "-I", "-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
if sys.argv[2]!='committed': c.execute('pragma journal_mode=wal')
c.execute('begin immediate')
c.execute("update metadata set data='writer' where dataid='fixture'")
if not sys.argv[2].startswith('active'): c.commit()
if sys.argv[2]=='checkpointed': c.execute('pragma wal_checkpoint(truncate)')
print('ready',flush=True)
sys.stdin.readline()
if sys.argv[2]=='active-candidate': c.rollback()
else: c.commit()`, writerFile, mode)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if ready, _ := bufio.NewReader(out).ReadString('\n'); ready != "ready\n" {
				t.Fatal("no writer")
			}
			published, why := p.Finish(ptr(0), nil)
			in.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if published || why == "" || recordLabel(t, data) != want {
				t.Fatalf("lost writer: published=%v refusal=%q", published, why)
			}
		})
	}
}

func TestConcurrentFirstRunNeverMarksExistingHistoryCut(t *testing.T) {
	data := filepath.Join(tempDir(t), "record.db")
	StartBuild(data)
	testmonFake(t, BuildFile(data), 1, 0)
	testmonFake(t, data, 2, 0) // the other first run finished
	if kept, why := FinishBuild(data, ptr(0), nil); (!kept && why == "") || counts(t, data) != (Counts{2, 0}) {
		t.Fatalf("lost shared progress or signalled a cut: kept=%v refusal=%q", kept, why)
	}
}

func TestFormat17PublicationPreservesUntouchedHistory(t *testing.T) {
	for _, end := range []string{"finish", "cut", "recover"} {
		for _, lose := range []bool{false, true} {
			data := filepath.Join(tempDir(t), "0123456789abcdef.db")
			readFixtureSQL(t, data, readFixture17)
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			p.Used("one")
			readFixtureSQL(t, p.File(), `update test set duration=3,deps=deps(2) where name='::test_pending';
insert into test values(1,3,'::test_new',1,0,0,deps(2));`)
			if lose {
				readFixtureSQL(t, p.File(), "delete from test where environment_id=2;")
			}
			var published bool
			var why string
			switch end {
			case "finish":
				published, why = p.Finish(ptr(0), nil)
			case "cut":
				_, published, why = p.Cut(nil)
			case "recover":
				// A killed process leaves its file and an unheld lock.
				if err := p.Lock().Close(); err != nil {
					t.Fatal(err)
				}
				_, published = Adopt(data)
			}
			want := Counts{Ran: 6}
			if lose {
				want = Counts{Ran: 4, Pending: 1}
			}
			other, ok := TestmonCountsIn(data, "two")
			if published == lose || end != "recover" && (why != "") != lose || counts(t, data) != want || !ok || other != (Counts{Ran: 1}) {
				t.Errorf("%s lost row=%v published=%v refusal=%q counts=%+v other=%+v", end, lose, published, why, counts(t, data), other)
			}
		}
	}
}

// A native 2.4.2 rerun retires the old fingerprint of the changed file,
// rewrites that test's deps and clears the deselected test's false forced flag.
func TestFormat17PublishesNativeFingerprintReplacement(t *testing.T) {
	for _, tc := range []struct{ name, env, damage string }{
		{"native", "one", ""},
		{"observed rerun refreshes its coverage", "one", "insert into fp values(6,3,x'8A32BE0C47E1CC22',0); update test set deps=deps(6,5), failed=1 where name='::test_b'"},
		{"observed rerun cannot change unexecuted case", "one", "update test set deps=deps(1) where name='::test_a'"},
		{"observed rerun cannot change unexecuted duration", "one", "update test set duration=999 where name='::test_a'"},
		{"observed rerun cannot clear coverage", "one", "update test set deps=x'' where name='::test_b'"},
		{"unrelated dependency", "one", "update test set deps=deps(1) where name='::test_a'"},
		{"unrelated fingerprint", "one", "update fp set checksums=x'00000000' where id=2"},
		{"old fingerprint retained but rerun loses a checksum", "one", "insert into fp values(6,3,x'8A32BE0C47E1CC22',0); update test set deps=deps(6,5) where name='::test_b'"},
		{"other environment", "two", ""},
		{"unknown environment", "", ""},
		{"dangling fingerprint", "one", "update test set deps=deps(1,2,99) where name='::test_a'"},
		{"foreign fingerprint", "one", "insert into file values(6,2,'a.py','a2'); insert into fp values(6,6,x'02000000',0); update test set deps=deps(1,2,6) where name='::test_a'"},
		{"foreign test file", "one", "insert into test values(2,1,'::other',null,0,0,null)"},
		{"foreign file environment", "one", "insert into file values(7,99,'orphan.py','x')"},
		{"forced change", "one", "update test set forced=1 where name='::test_a'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(tempDir(t), "record.db")
			readFixtureSQL(t, data, readFixture17+`
 delete from test; delete from fp; delete from file;
 insert into file values(1,1,'test_a.py','a1'),(2,1,'a.py','a2'),(3,1,'test_b.py','b1'),(4,1,'b.py','b2');
 insert into fp values(1,1,x'01000000',0),(2,2,x'02000000',0),(3,3,x'8A32BE0C47E1CC22293B0372',0),(4,4,x'04000000',0);
 insert into test values(1,1,'::test_a',1,0,0,deps(1,2)),(1,3,'::test_b',2,0,0,deps(3,4));`)
			before, err := os.ReadFile(data)
			if err != nil {
				t.Fatal(err)
			}
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			p.Used(tc.env)
			if strings.HasPrefix(tc.name, "observed rerun") {
				p.completed = []string{"test_b.py::test_b"}
				readFixtureSQL(t, p.File(), "update test set duration=3 where name='::test_b'")
			}
			readFixtureSQL(t, p.File(), `update file set fsha='b3' where id=4;
 delete from fp where id=4; insert into fp values(5,4,x'05000000',0);
 update test set deps=deps(3,5) where name='::test_b';
 update test set forced=null where name='::test_a';`+tc.damage)
			published, why := p.Finish(ptr(0), nil)
			if tc.name == "native" || tc.name == "observed rerun refreshes its coverage" {
				r, ok := TestmonReach(data, "one", []string{"b.py"})
				wantSeconds := 2.0
				if tc.name != "native" {
					wantSeconds = 3
				}
				if !published || why != "" || !ok || r.Tests != 1 || r.Total != 2 || r.Seconds != wantSeconds {
					t.Fatalf("published=%t refusal=%q reach=%+v ok=%t", published, why, r, ok)
				}
			} else if after, err := os.ReadFile(data); published || !strings.HasPrefix(why, unsafePublish) || err != nil || string(after) != string(before) {
				t.Fatalf("published=%t refusal=%q unchanged=%t err=%v", published, why, string(after) == string(before), err)
			}
		})
	}
}

func TestFirstRunRepairsOnlyUnchangedHistory(t *testing.T) {
	data := filepath.Join(tempDir(t), "record.db")
	testmonFake(t, data, 0, 1)
	if _, err := recordPython(`import sqlite3,sys
with sqlite3.connect(sys.argv[1]) as c: c.execute('update file_fp set fsha=null')`, data); err != nil {
		t.Fatal(err)
	}
	StartBuild(data)
	testmonFake(t, BuildFile(data), 1, 0)
	if kept, why := FinishBuild(data, ptr(0), nil); !kept || why != "" || TestmonRecord(data) != RecordUsable {
		t.Fatalf("unrepaired: kept=%v refusal=%q", kept, why)
	}
}

func TestV17DoesNotPublishCandidateWithReservedWriter(t *testing.T) {
	data := filepath.Join(t.TempDir(), "record.db")
	readFixtureSQL(t, data, readFixture17)
	before, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CheckOut(data)
	if err != nil {
		t.Fatal(err)
	}
	readFixtureSQL(t, p.File(), "insert into metadata values('new','candidate')")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]); c.execute('begin immediate'); print('reserved',flush=True); sys.stdin.readline(); c.rollback()`, p.File())
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "reserved\n" || err != nil {
		t.Fatalf("writer: %q %v", line, err)
	}
	published, why := p.Finish(ptr(0), nil)
	after, err := os.ReadFile(data)
	if err != nil || published || why == "" || string(after) != string(before) {
		t.Fatalf("active v17 candidate: published=%t, reason=%q, shared unchanged=%t, %v", published, why, string(after) == string(before), err)
	}
}

// Native aggregate statistics are cumulative, not per-test coverage. A run
// may advance them, but a reset or unrelated metadata loss is not progress.
func TestNativePublicationKeepsCumulativeStatistics(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		ok        bool
	}{
		{"advance", "update metadata set data='4' where dataid='None:tests_all'", true},
		{"reset", "update metadata set data='0' where dataid='None:tests_all'", false},
		{"nonfinite", "update metadata set data='inf' where dataid='None:time_saved'", false},
		{"remove unknown", "delete from metadata where dataid='fixture'", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "history.db")
			readFixtureSQL(t, data, readFixture17+"insert into metadata values('None:tests_all','2'),('None:time_saved','0.1'),('fixture','retained')")
			before, err := os.ReadFile(data)
			if err != nil {
				t.Fatal(err)
			}
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			readFixtureSQL(t, p.File(), tc.sql)
			ok, why := p.Finish(ptr(0), nil)
			after, err := os.ReadFile(data)
			if err != nil || ok != tc.ok || (why == "") != tc.ok || (string(before) == string(after)) == tc.ok {
				t.Fatalf("published=%t reason=%q unchanged=%t err=%v", ok, why, string(before) == string(after), err)
			}
		})
	}
}
