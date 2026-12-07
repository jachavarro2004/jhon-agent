package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/retirednames"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// Delivery discipline as notes (T272, S5): a commit or a PR that runs with
// a step of LDD missing is never refused for it. It runs with a note that
// names the step, its command, and that the merge to the default branch
// stops without it; the merge gate (mergeGate, `jhon deliver check --action
// merge`) holds the step. Each note is said once per session, repository,
// change and rule, so a retried call is not told twice, and every call that
// ran with the step missing leaves a line in grant.NotedFile, which `jhon
// audit --all` counts by rule. A note never opens with a guard's name and a
// colon: pi returns a quiet commit's note alone as the call's result, and a
// refusal's prefix there would read as a stop to the audit and the phase gate.

// deliveryNotePrefix opens every delivery note: the call ran; `jhon
// archive`'s own note opens with it too (T337).
const deliveryNotePrefix = ldd.DeliveryNotePrefix

// guardPrefix is a guard's name and a colon, which no note may hold.
var guardPrefix = regexp.MustCompile(`[a-z]+-guard:`)

// noter says the delivery notes of one call.
type noter struct {
	session, agent string
}

func newNoter(p Payload) noter {
	agent := retirednames.AgentNow(strings.TrimSpace(p.Str("agent_type")))
	if agent == "" {
		agent = "main"
	}
	return noter{session: p.Str("session_id"), agent: agent}
}

// say records d, a step the call at root runs without (what: commit or
// pr), and is its note, "" when this session was told it already.
func (n noter) say(root, what string, d ldd.Due) string {
	_ = grant.RecordNoted(grant.Noted{At: isodate.Format(time.Now()), Root: root, Change: d.Change, Rule: d.Rule, What: what,
		Guard: "route-guard", Session: n.session, Agent: n.agent})
	if n.told(root, d) {
		return ""
	}
	text := deliveryNotePrefix + layout.Words(root, d.Text) + " The merge to " + defaultName(root) + " stops without it."
	return guardPrefix.ReplaceAllStringFunc(text, func(s string) string { return strings.TrimSuffix(s, ":") })
}

// told is whether the session was told d at root already, and marks it
// told, beside the notes' log in Jhon's state; a session with no id, or a
// mark that cannot be written, is told every time.
func (n noter) told(root string, d ldd.Due) bool {
	sess := regexp.MustCompile(`[^\w.-]`).ReplaceAllString(n.session, "")
	if sess == "" {
		return false
	}
	sum := sha256.Sum256([]byte(root + "\x00" + d.Change + "\x00" + d.Rule))
	mark := filepath.Join(filepath.Dir(grant.NotedFile()), "delivery-notes", sess, hex.EncodeToString(sum[:12]))
	if _, err := os.Stat(mark); err == nil {
		return true
	}
	if os.MkdirAll(filepath.Dir(mark), 0o700) == nil {
		_ = os.WriteFile(mark, nil, 0o600)
	}
	return false
}

// defaultName is the default branch of the repository at root, as the
// merge gate reads it: the first of its names that is a branch.
func defaultName(root string) string {
	ds := ldd.DefaultBranches(root)
	for _, d := range ds {
		if refExists(root, "refs/heads/"+d) {
			return d
		}
	}
	if len(ds) == 0 {
		return "main"
	}
	return ds[0]
}
