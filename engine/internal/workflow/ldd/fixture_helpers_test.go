package ldd

import (
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/lddconfig"
)

// jhonRoot points the contract readers at this checkout.
func jhonRoot(t *testing.T) {
	t.Helper()
	root, _ := filepath.Abs("../../../..")
	t.Setenv("JHON_ROOT", root)
}

// tree writes files under a fresh temporary root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		write(t, filepath.Join(root, rel), content)
	}
	return root
}

func cfg(s string) *string { return &s }

// triple is [value, source, evidence], the shape most assertions compare.
func triple(r lddconfig.StrictTdd) [3]any { return [3]any{r.Value, r.Source, r.Evidence} }
