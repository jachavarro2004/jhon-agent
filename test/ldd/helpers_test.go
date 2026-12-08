// Package ldd holds the conformance tests of the small LDD commands:
// mutate, init's discovery, projects, compose, the VCS state and their
// output. The larger subjects have a folder each beside it (status,
// executions, review, risk, deliver, workspace), sharing lddtest. They run
// the jhon binary and judge its output and its effects on disk.
package ldd

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
)

// TestMain points the binary at this checkout (lddtest.Main).
func TestMain(m *testing.M) { lddtest.Main(m) }

// makefileWorkspace is fixture 4 of the Strict TDD resolution: a root
// Makefile whose `test-all` target only runs the api tests, beside three
// discovered projects.
func makefileWorkspace() map[string]string {
	return map[string]string{
		"Makefile":              "test-all:\n\tcd api && pytest\n",
		"api/pyproject.toml":    "[project]\nname = \"api\"\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
		"frontend/package.json": `{"scripts":{"test":"vitest run"}}`,
		"worker/go.mod":         "module example.com/worker\n",
	}
}
