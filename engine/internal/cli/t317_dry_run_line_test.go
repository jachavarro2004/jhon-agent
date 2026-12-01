//go:build !windows

package cli

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/typed"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// T317 (L219): the dry run's `sh -c <command>`, typed in fish, bash, zsh or
// sh in the project's folder, runs sh with exactly the command Jhon runs
// (execution.RunOne: `sh -c <command>`), whatever quote, backslash, `$(…)`
// or `;` the command holds, and nothing else.
func TestT317TheDryRunsLineRunsWhatJhonRuns(t *testing.T) {
	commands := append([]string{
		"go test ./...",
		"! gofmt -l . | grep .",
		"echo 'it''s' \"$HOME\" \\; done",
		`pytest -k 'not slow' tests\ dir`,
		"npm test -- --grep 'a|b'",
	}, shells.Hostile...)
	for _, c := range commands {
		shells.Literal(t, dryRunLine(c), [][]string{{"sh", "-c", c}}, shells.Options{Stubs: []string{"sh"}})
	}
}

// T317: a command with neither a quote nor a backslash shows as it did,
// `sh -c '<command>'`; one holding a control or format character gets no
// line, only words that name it escaped.
func TestT317TheDryRunsLineOfAnOrdinaryCommandIsUnchanged(t *testing.T) {
	for _, c := range []string{"go test ./...", "! gofmt -l . | grep .", "uv run --extra dev pytest", "npm test", "ñ 日本 🙂"} {
		if got, want := dryRunLine(c), "sh -c '"+c+"'"; got != want {
			t.Errorf("dryRunLine(%q) = %q, want %q", c, got, want)
		}
	}
	for _, c := range shells.Untypable {
		got := dryRunLine(c)
		if strings.HasPrefix(got, "sh -c") || got != typed.Untypable(c) {
			t.Errorf("dryRunLine(%q) = %q, want no line but %q", c, got, typed.Untypable(c))
		}
	}
}
