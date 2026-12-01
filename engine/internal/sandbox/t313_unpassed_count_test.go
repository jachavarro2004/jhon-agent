package sandbox

import (
	"fmt"
	"strings"
	"testing"
)

// T313: a desktop session's environment (about 130 variables) made the
// bridge's note thousands of characters long. Past unpassedNamed harmless
// names the note gives their count and the first few; the deny-listed
// names, which say why, are always named.
func TestT313TheNoteCountsTheUnpassedVariablesOfALargeEnvironment(t *testing.T) {
	dropped := []string{"HTTPS_PROXY", "SHELL", "XDG_SESSION_ID", "HYPRLAND_CMD"}
	for i := 0; i < 126; i++ {
		dropped = append(dropped, fmt.Sprintf("VAR_%03d", i))
	}
	note := BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"x"}, Dropped: dropped}, "")
	want := "those calls ran without HTTPS_PROXY from the script's environment, which move where requests or credentials go; " +
		"129 variables of the script's environment were not passed to them (SHELL, XDG_SESSION_ID, HYPRLAND_CMD and 126 more)"
	if !strings.Contains(note, want) || strings.Contains(note, "VAR_000") {
		t.Errorf("note:\n%q\nwant it to hold\n%q\nand no further name", note, want)
	}
	// At the limit every name is still said.
	five := []string{"A", "B", "C", "D", "E"}
	note = BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"x"}, Dropped: five}, "")
	if !strings.Contains(note, "A, B, C, D and E of the script's environment were not passed to them") {
		t.Errorf("five names: %q", note)
	}
	note = BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"x"}, Dropped: append(five, "F")}, "")
	if !strings.Contains(note, "6 variables of the script's environment were not passed to them (A, B, C and 3 more)") {
		t.Errorf("six names: %q", note)
	}
}
