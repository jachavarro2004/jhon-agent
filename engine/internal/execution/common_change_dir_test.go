package execution

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCommonChangeDirReturnsTheRecordLocationWithoutCreatingIt(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := CommonChangeDir(root, "topic-docs"); err == nil || got != "" {
		t.Fatalf("no repo: got %q, %v", got, err)
	}
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	got, err := CommonChangeDir(root, "topic-docs")
	want := filepath.Join(root, ".git", "jhon", "changes", "topic-docs")
	if err != nil || got != want {
		t.Fatalf("want %q, got %q, %v", want, got, err)
	}
	if _, err := os.Lstat(got); !os.IsNotExist(err) {
		t.Fatalf("lookup created an entry or stat failed: %v", err)
	}
}
