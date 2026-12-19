package release_test

import (
	"go/build"
	"path/filepath"
	"slices"
	"testing"
)

// Go's android and ios targets also match linux and darwin build constraints.
// Only the original runtime.GOOS values should select native pin flags.
func TestCurrentLinkFlagTargets(t *testing.T) {
	files, err := filepath.Glob("transaction_flags_*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ os, arch, suffix string }{
		{"linux", "amd64", "linux"}, {"darwin", "amd64", "darwin"},
		{"windows", "amd64", "other"}, {"freebsd", "amd64", "other"},
		{"android", "arm64", "other"}, {"ios", "arm64", "other"},
	} {
		t.Run(tc.os, func(t *testing.T) {
			ctx := build.Default
			ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = tc.os, tc.arch, false
			var selected []string
			for _, name := range files {
				match, err := ctx.MatchFile(".", name)
				if err != nil {
					t.Fatal(err)
				}
				if match {
					selected = append(selected, name)
				}
			}
			want := []string{"transaction_flags_" + tc.suffix + ".go"}
			t.Logf("selected: %v", selected)
			if !slices.Equal(selected, want) {
				t.Errorf("GOOS=%s GOARCH=%s selected %v; want %v", tc.os, tc.arch, selected, want)
			}
		})
	}
}
