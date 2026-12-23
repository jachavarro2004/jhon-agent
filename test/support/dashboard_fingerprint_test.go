package support

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheBinaryKeyCoversDashboardEmbedInputs(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		// Keep timestamps fixed; the cache key must reflect bytes, not mtime.
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.test/dashboard-fixture\n")
	write("engine/cmd/jhon/main.go", "package main\n")
	embedded := []string{"dashboard/embed.go", "dashboard/dist/index.html", "dashboard/app.css", "dashboard/app.js"}
	maintainerOnly := []string{"dashboard/index.html", "dashboard/src/pages/index.astro", "dashboard/package-lock.json", "dashboard/node_modules/astro/index.js"}
	for _, paths := range [][]string{embedded, maintainerOnly} {
		for _, p := range paths {
			write(p, "before")
		}
	}

	// Bin uses this very fingerprint as the conformance binary's cache key.
	before := inputsHash(root)
	if again := inputsHash(root); again != before {
		t.Fatalf("unchanged checkout: key %s became %s", before, again)
	}
	for _, p := range embedded {
		t.Run(p, func(t *testing.T) {
			write(p, "edited")
			if after := inputsHash(root); after == before {
				t.Errorf("editing %s kept the cached binary key %s", p, before)
			}
			write(p, "before")
			if restored := inputsHash(root); restored != before {
				t.Errorf("restoring %s gave key %s, want %s", p, restored, before)
			}
		})
	}
	t.Run("maintainer-only files", func(t *testing.T) {
		for _, p := range maintainerOnly {
			write(p, "edited")
		}
		if after := inputsHash(root); after != before {
			t.Errorf("non-embedded files changed cache key from %s to %s", before, after)
		}
	})
}
