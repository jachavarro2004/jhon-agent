package audit

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// T289 D6 (L53): pi's main session records its delegation mode in its
// session entry and again when a switch changes it; the audit reads it into
// the session's facts and states it in the report's session line. A session
// recorded before T289 states nothing it did not record.

// pstartIn is the session entry of a session that starts in delegation mode.
func pstartIn(mode, delegation string) pstep {
	return pstep{kind: "start", text: mode, task: delegation}
}

// pswitch is the entry a switch to delegation mode records.
func pswitch(delegation, from string) pstep {
	return pstep{kind: "delegation", text: delegation, agent: from}
}

func TestPiDelegationModeIsWhatTheSessionRecorded(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps []pstep
		want  string
	}{
		{"writer from the start", []pstep{pstartIn("tui", "writer"), puser("hi"), preply("hello")}, "writer"},
		{"a switch to writer", []pstep{pstartIn("tui", "inline"), puser("hi"), pswitch("writer", "inline"), preply("hello")}, "inline, writer"},
		{"a resume in the same mode is read once", []pstep{pstartIn("tui", "writer"), puser("hi"), pstartIn("tui", "writer"), preply("hello")}, "writer"},
		{"before T289", []pstep{pstart("tui"), puser("hi"), preply("hello")}, ""},
	} {
		r := piAudit(t, c.steps...)
		if r.Session.Delegation != c.want {
			t.Errorf("%s: delegation %q, want %q", c.name, r.Session.Delegation, c.want)
		}
		line := "\n  session  sessionKind: interactive  agentSetting: jhon-orchestrator"
		if c.want != "" {
			line += "  delegation: " + c.want
		}
		if human := Human(r, "x.jsonl", false); !strings.Contains(human, line+"\n") {
			t.Errorf("%s: the session line is not %q:\n%s", c.name, line, human)
		}
		session := jscompat.StringifyValueCompact(jscompat.Prop(r.Report(), "session"))
		want := `{"sessionKind":"interactive","agentSetting":"jhon-orchestrator"}`
		if c.want != "" {
			want = `{"sessionKind":"interactive","agentSetting":"jhon-orchestrator","delegation":"` + c.want + `"}`
		}
		if session != want {
			t.Errorf("%s: the JSON's session is %s, want %s", c.name, session, want)
		}
	}
}
