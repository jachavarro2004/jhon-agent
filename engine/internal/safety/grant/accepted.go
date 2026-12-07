package grant

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// The owner's acceptances (`jhon accept`, T350 R6): what the merge check
// holds that the owner decided to let through, one record per project root,
// change, kind and subject under ${XDG_STATE_HOME}/jhon/accepted/<sha256
// of the root>/<change>/<kind>-<subject>.json, beside the grants and as
// much the owner's (InGrants), each appended to accepted/history.jsonl.
// Kinds: data-access, whose subject is a slice commit; finding and round,
// whose subject is a key of the change's Prism record. Each keeps the same
// record.

// AcceptDataAccess is the kind that accepts a slice commit's data-access
// files that no real-database test reached.
const AcceptDataAccess = "data-access"

// AcceptFinding decides one finding a failed Prism confirmation leaves
// disputed (its stable key); AcceptRound allows one more confirmation
// after a failed one (the failing block's key) (T350 R5).
const AcceptFinding, AcceptRound = "finding", "round"

// AcceptKinds are the kinds `jhon accept` records.
var AcceptKinds = []string{AcceptDataAccess, AcceptFinding, AcceptRound}

// AcceptOptions are `jhon accept`'s options, every one it accepts.
var AcceptOptions = []Option{{Name: "--reason", Value: true}, {Name: "--change", Value: true}, {Name: "--root", Value: true}}

// Acceptance is one acceptance's record, its keys in the order written.
type Acceptance struct {
	Kind       string `json:"kind"`
	Root       string `json:"root"`
	Change     string `json:"change"`
	Subject    string `json:"subject"`
	Reason     string `json:"reason"`
	AcceptedAt string `json:"accepted_at"`
}

// AcceptedDir is where the acceptances live.
func AcceptedDir() string { return filepath.Join(filepath.Dir(Dir()), "accepted") }

func acceptedFolder(root, change string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(AcceptedDir(), hex.EncodeToString(sum[:]), change)
}

// Accept records a, its root the project's (Root), through a temporary
// file renamed into place, and appends it to the history.
func Accept(a Acceptance) error {
	a.Root = Root(a.Root)
	dir := acceptedFolder(a.Root, a.Change)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, a.Kind+"-"+a.Subject+".json")
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		return err
	}
	line, _ := json.Marshal(a)
	f, err := os.OpenFile(filepath.Join(AcceptedDir(), "history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// AcceptedOf are the acceptances on record for change of the project root
// proj belongs to, each read whole and naming that root and change.
func AcceptedOf(proj, change string) []Acceptance {
	root := Root(proj)
	dir := acceptedFolder(root, change)
	entries, _ := os.ReadDir(dir)
	var out []Acceptance
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		var a Acceptance
		if err != nil || json.Unmarshal(b, &a) != nil || a.Root != root || a.Change != change || e.Name() != a.Kind+"-"+a.Subject+".json" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// AcceptanceHeld is whether the owner's acceptance of kind for subject in
// change is on record for the project whose main worktree is main, read as
// the merge hook reads it: one bounded file read in this process's state,
// no git (T350 B2).
func AcceptanceHeld(main, change, kind, subject string) bool {
	b, err := boundedfile.ReadFile(filepath.Join(acceptedFolder(main, change), kind+"-"+subject+".json"))
	var a Acceptance
	return main != "" && err == nil && json.Unmarshal(b, &a) == nil && a.Root == main && a.Change == change && a.Kind == kind && a.Subject == subject
}

// Accepted is the acceptance of kind for subject in change, and whether
// one is on record.
func Accepted(proj, change, kind, subject string) (Acceptance, bool) {
	for _, a := range AcceptedOf(proj, change) {
		if a.Kind == kind && a.Subject == subject {
			return a, true
		}
	}
	return Acceptance{}, false
}
