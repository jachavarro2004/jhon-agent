package grant

import (
	"encoding/json"
	"path/filepath"
)

// BridgeFile is the record of the calls the sandbox's bridge took (T286
// S2): one line per call of a deploy tool a script made inside the
// sandbox, beside the modes' and the grants' records, the owner's alone.
func BridgeFile() string { return filepath.Join(filepath.Dir(Dir()), "bridge.jsonl") }

// BridgeCall is one line of the bridge's record: when, in which project
// and run, the tool, what of the call the audit keeps (its subcommand and
// its options' names, never a value: sandbox.BridgeAuditWords), its
// folder, and whether it ran, with its exit code and how long it took, or
// what refused it. Mode is the project's mode then.
type BridgeCall struct {
	At         string   `json:"at"`
	Root       string   `json:"root"`
	Run        int      `json:"run"`
	Tool       string   `json:"tool"`
	Call       []string `json:"call"`
	Cwd        string   `json:"cwd"`
	Ran        bool     `json:"ran"`
	Refused    string   `json:"refused,omitempty"`
	Exit       *int     `json:"exit,omitempty"`
	DurationMs int64    `json:"duration_ms,omitempty"`
	Mode       string   `json:"mode,omitempty"`
	Agent      string   `json:"agent,omitempty"`
}

// RecordBridgeCall appends c to the bridge's record.
func RecordBridgeCall(c BridgeCall) error { return appendLine(BridgeFile(), c) }

// BridgeCalls are the bridge's record, in the order written; an unreadable
// line is skipped.
func BridgeCalls() []BridgeCall {
	var out []BridgeCall
	for _, l := range lines(BridgeFile()) {
		var c BridgeCall
		if json.Unmarshal([]byte(l), &c) == nil && c.Tool != "" {
			out = append(out, c)
		}
	}
	return out
}
