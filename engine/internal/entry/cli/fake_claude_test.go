package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeClaude puts a `claude` that lists no agents first on PATH, so the
// sessions report a rollback prints does not depend on whether this host has
// Claude Code installed.
func fakeClaude(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
