package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

func TestToolRecoveryBatchCanRestoreAfterPreparingCleanup(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "")
	tool := update.Tool{Binary: "managed"}
	const prior = "../share/managed/0.2.0/bin/managed"
	p := seedTool(t, tool, home, prior, "0.1.0", "0.2.0")
	var batch toolRecoveryBatch
	r, err := batch.capture(tool, p)
	must(t, err)
	t.Cleanup(func() { _ = r.Close() })
	_, _, err = r.RollbackTool()
	must(t, err)
	must(t, batch.prepare())
	entries, err := os.ReadDir(filepath.Dir(p.Link))
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != tool.Binary {
		t.Errorf("cleanup left witness entries: %v", entries)
	}
	if problems := batch.finish(true); len(problems) != 0 {
		t.Fatalf("cannot restore after cleanup preparation: %v", problems)
	}
	got, err := os.Readlink(p.Link)
	must(t, err)
	if got != prior {
		t.Errorf("restored link = %q, want %q", got, prior)
	}
}

func TestToolRecoveryBatchClosesReceiptsAfterRestoreFailure(t *testing.T) {
	t.Run("operation failure", func(t *testing.T) { testToolRecoveryCleanup(t, true) })
	t.Run("cleanup failure after earlier receipt cleanup", func(t *testing.T) { testToolRecoveryCleanup(t, false) })
}

func testToolRecoveryCleanup(t *testing.T, operationFails bool) {
	t.Helper()
	home := toolHome(t, studioOn, "0.5.0", "")
	var batch toolRecoveryBatch
	var first, last update.Place
	for _, name := range []string{"first", "last"} {
		tool := update.Tool{Binary: name}
		p := seedTool(t, tool, home, "0.2.0", "0.1.0", "0.2.0")
		r, err := batch.capture(tool, p)
		must(t, err)
		t.Cleanup(func() { _ = r.Close() })
		_, _, err = r.RollbackTool()
		must(t, err)
		if name == "first" {
			first = p
		} else {
			last = p
		}
	}
	bin := filepath.Dir(last.Link)
	entries, err := os.ReadDir(bin)
	must(t, err)
	var changed string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".held") {
			continue
		}
		path := filepath.Join(bin, entry.Name())
		target, err := os.Readlink(path)
		must(t, err)
		if target == filepath.Join(last.Dir, "0.1.0", "bin", "last") {
			changed = path
			must(t, os.Rename(path, filepath.Join(home, "displaced-receipt")))
		}
	}
	if changed == "" {
		t.Fatal("no receipt to displace")
	}
	var stdout, stderr bytes.Buffer
	o := &release.Out{W: &stdout, E: &stderr}
	var operationErr error
	var want string
	if operationFails {
		operationErr = errors.New("last: operation failed after publication")
		want = "jhon: last: operation failed after publication\n"
	}
	failed := finishToolBatch(o, batch, operationErr)
	want += "jhon: last: cannot restore " + last.Link + ": link changed; it was left as it is\n" +
		"jhon: last: cannot clean up tool recovery: tool recovery receipt changed: " + changed + "\n"
	if !failed || stdout.Len() != 0 || stderr.String() != want {
		t.Errorf("failed %v; stdout %q; stderr %q, want %q", failed, stdout.String(), stderr.String(), want)
	}
	for link, want := range map[string]string{
		first.Link: filepath.Join(first.Dir, "0.2.0", "bin", "first"),
		last.Link:  filepath.Join(last.Dir, "0.1.0", "bin", "last"),
	} {
		got, err := os.Readlink(link)
		if err != nil || got != want {
			t.Errorf("%s -> %q (%v); want %q", link, got, err, want)
		}
	}
	if entries, err := os.ReadDir(bin); err != nil || len(entries) != 2 {
		t.Errorf("unexpected command directory entries: %v (%v)", entries, err)
	}
}
