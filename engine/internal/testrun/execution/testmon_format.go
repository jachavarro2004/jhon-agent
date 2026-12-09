package execution

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// The record path is a filename, not URI syntax: e.g. a literal '#' must
// not truncate the filename and hide the read-only option from SQLite.
const testmonReadDB = `import sqlite3, sys
from pathlib import Path
c = sqlite3.connect(Path(sys.argv[1]).as_uri() + "?mode=ro", uri=True)
`

// Read SQLite's committed view (including its WAL), not a version guessed
// from a filename or the runner installed in the current worktree.
const testmonFormat = testmonReadDB + `v = c.execute('pragma user_version').fetchone()[0]
c.execute('select id,environment_name,system_packages,python_version from environment limit 0')
c.execute('select dataid,data from metadata limit 0')
if v == 15:
    c.execute('select id,filename,method_checksums,mtime,fsha from file_fp limit 0')
    c.execute('select id,test_name,environment_id,duration,failed,forced from test_execution limit 0')
    c.execute('select test_execution_id,fingerprint_id from test_execution_file_fp limit 0')
    print('2.4.1')
elif v == 17:
    c.execute('select id,environment_id,path,fsha from file limit 0')
    c.execute('select id,file_id,checksums,stale from fp limit 0')
    c.execute('select environment_id,file_id,name,duration,failed,forced,deps from test limit 0')
    print('2.4.2')`

// recordVersion returns an empty version only for a missing record. An
// existing file we cannot positively identify must never be initialized.
func recordVersion(data string) (string, error) {
	if _, err := os.Lstat(data); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	out, ok, err := queryRecord(testmonFormat, data)
	if v := strings.TrimSpace(string(out)); ok && err == nil && (v == "2.4.1" || v == "2.4.2") {
		return v, nil
	}
	return "", fmt.Errorf("unrecognized or unreadable pytest-testmon history; kept unchanged: run the project's test command without testmon")
}

// MatchTestmon selects the exact native reader and writer for this record.
func MatchTestmon(command, data string) (string, string, error) {
	v, err := recordVersion(data)
	if err != nil || v == "" {
		return command, "", err
	}
	return strings.Replace(command, "--with 'pytest-testmon==2.4.1'", "--with 'pytest-testmon=="+v+"'", 1), "existing history uses pytest-testmon " + v, nil
}
