package ldd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// deliveryNote opens every note route-guard gives a commit or a PR that
// runs with a step of LDD missing (T272).
const deliveryNote = "delivery note (not a refusal; the call ran): "

// noted is r, route-guard's answer to a commit or a PR that ran with a step
// of LDD missing (T272): it ran (exit 0, nothing on stderr) with a delivery
// note, which the result carries as Stderr in place of the refusal it
// replaced, so a test of the rule's words reads the note's.
func noted(t *testing.T, r support.Result, msg ...any) support.Result {
	t.Helper()
	equal(t, r.Code, 0, msg...)
	if r.Stderr != "" {
		t.Errorf("a note writes nothing on stderr: %q %v", r.Stderr, msg)
	}
	var j struct {
		HookSpecificOutput struct {
			PermissionDecision string `json:"permissionDecision"`
			AdditionalContext  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &j); err != nil || j.HookSpecificOutput.PermissionDecision != "" || !strings.Contains(j.HookSpecificOutput.AdditionalContext, deliveryNote) {
		t.Errorf("no delivery note: %q %v", r.Stdout, msg)
	}
	r.Stderr = j.HookSpecificOutput.AdditionalContext
	return r
}
