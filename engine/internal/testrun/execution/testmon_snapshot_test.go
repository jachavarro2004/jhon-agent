package execution

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// A committed change present only in the live WAL must be contained in
// the private database itself, without a separately captured WAL.
func TestPrivateSnapshotContainsCommittedWAL(t *testing.T) {
	data := filepath.Join(t.TempDir(), "record ?#%.db")
	readFixtureSQL(t, data, readFixture17)
	cmd := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1]); assert c.execute('pragma journal_mode=wal').fetchone() == ('wal',)
c.execute('pragma wal_autocheckpoint=0'); c.execute('update test set duration=13 where duration=3'); c.commit()
print('committed', flush=True); sys.stdin.readline(); c.close()`, data)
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
	t.Cleanup(func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "committed\n" || err != nil {
		t.Fatalf("WAL writer: %q, %v", line, err)
	}
	name, lock, err := privateCopy(data, data, "run")
	if err != nil {
		t.Fatal(err)
	}
	defer let(lock, name)
	defer drop(name)
	if _, err := os.Lstat(name + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("snapshot relies on a separate WAL: %v", err)
	}
	query := `import pathlib, sqlite3, sys
c=sqlite3.connect(pathlib.Path(sys.argv[1]).as_uri()+'?immutable=1', uri=True)
print(c.execute('pragma integrity_check').fetchone()[0], c.execute('select count(*) from test where duration=13').fetchone()[0])`
	if b, err := exec.Command("python3", "-I", "-c", query, name).CombinedOutput(); err != nil || string(b) != "ok 1\n" {
		t.Fatalf("snapshot: %s, %v", b, err)
	}
}

// A different, equally valid record at the checked name is not the source
// we opened. No bytes from the replacement may reach the destination.
func TestSnapshotRejectsReplacedSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	readFixtureSQL(t, src, readFixture17)
	checked, ok := openSQLiteRecord(src)
	if !ok {
		t.Fatal("missing source")
	}
	defer checked.Close()
	replacement := filepath.Join(dir, "other.db")
	readFixtureSQL(t, replacement, readFixture17)
	if err := os.Rename(replacement, src); err != nil {
		t.Fatal(err)
	}
	dst, err := os.CreateTemp(dir, "destination-")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := snapshotRecord(checked, dst); err == nil {
		t.Fatal("accepted the replacement source")
	}
	if st, err := dst.Stat(); err != nil || st.Size() != 0 {
		t.Fatal("wrote a snapshot from the replacement source", err)
	}
}

// The DB and WAL fit separately; the committed image must also fit. The
// successful image exceeds the stdout limit and never travels over stdout.
func TestSnapshotBoundsTheCommittedImage(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	fixture := `import os, sqlite3, sys
c = sqlite3.connect(sys.argv[1]); c.execute('pragma journal_mode=wal'); c.execute('pragma wal_autocheckpoint=0')
c.execute('create table payload(b)'); c.execute('insert into payload values(zeroblob(?))', (int(sys.argv[2]),)); c.commit()
c.execute('pragma wal_checkpoint(truncate)'); c.execute('insert into payload values(zeroblob(1048576))'); c.commit(); os._exit(0)`
	if b, err := exec.Command("python3", "-I", "-c", fixture, src, strconv.Itoa(boundedfile.RecordOutputLimit)).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s, %v", b, err)
	}
	in, ok := openSQLiteRecord(src)
	if !ok {
		t.Fatal("missing source")
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, "image-")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := recordPythonFiles(nil, []*os.File{in.File, out}, snapshotSQL, in.Real, strconv.FormatInt(in.Size, 10)); err == nil {
		t.Fatal("accepted an oversize committed image")
	}
	if st, err := out.Stat(); err != nil || st.Size() != 0 {
		t.Fatal("wrote part of a rejected image", err)
	}
	if err := snapshotRecord(in, out); err != nil {
		t.Fatal(err)
	}
	if st, err := out.Stat(); err != nil || st.Size() <= in.Size || st.Size() <= boundedfile.RecordOutputLimit {
		t.Fatal("large WAL-backed image did not reach the descriptor", err)
	}
}

func TestRecordPythonInputStaysOffArgv(t *testing.T) {
	const ids = `["tests/a.py::test_one"]`
	out, err := recordPythonInput(strings.NewReader(ids), `import sys
assert sys.argv == ['-c']; print(sys.stdin.read(), end='')`)
	if err != nil || string(out) != ids {
		t.Fatalf("child stdin: %q, %v", out, err)
	}
}
