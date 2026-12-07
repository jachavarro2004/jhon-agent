package grant

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// BridgeFile is the record of the calls the sandbox's bridge took (T286
// S2): one line per call of a deploy tool a script made inside the
// sandbox, beside the modes' and the grants' records, the owner's alone.
func BridgeFile() string { return filepath.Join(filepath.Dir(Dir()), "bridge.jsonl") }

// BridgeCall is one line of the bridge's record: when it ended (At) and
// began (Started), in which project and run, the tool, what of the call
// the audit keeps (its subcommand and its options' names, never a value:
// sandbox.BridgeAuditWords), its folder, and whether it ran, with its exit
// code and how long it took, or what refused it. Mode is the project's
// mode then. It never holds an argument's value, the call's environment or
// its output.
type BridgeCall struct {
	At         string   `json:"at"`
	Started    string   `json:"started,omitempty"`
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
	// Profile is the AWS profile the call was given the owner's
	// credentials for, and Credentials how many times its tool took them
	// (T286 S3a): never a value of them.
	Profile     string `json:"profile,omitempty"`
	Credentials int    `json:"credentials,omitempty"`
}

// RecordBridgeCall appends c to the bridge's record.
func RecordBridgeCall(c BridgeCall) error { return appendLine(BridgeFile(), c) }

// JudgedLine is the pre-tool hook's judgement of an agent's line that
// writes a call of one of sandbox.deploy_tools and that the runtime runs
// in the sandbox (T286 S2, one judgement): the line as the guards judged
// it, its folder, when, and Decision, "ask" when the owner was asked (the
// line runs only after the owner's yes) or "allow" when the guards let it
// through (a mode, a grant, nothing to ask). The run of that line takes it
// once (TakeJudgedLine): the calls the line itself writes are then not
// asked or refused again for what the hook already decided. It lives in
// Jhon's state, which no sandboxed command can write and the guards refuse
// to an agent as they refuse a grant (InGrants).
type JudgedLine struct {
	At       string `json:"at"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd"`
	Decision string `json:"decision"`
}

// JudgedLineTTL is how long a judgement waits for its run: an ask the
// owner never answered, or answered no, runs nothing and is gone after it.
const JudgedLineTTL = 30 * time.Minute

// JudgedDir is where the hook's judgements of lines wait for their runs.
func JudgedDir() string { return filepath.Join(filepath.Dir(Dir()), "bridge-lines") }

// judgedPrefix is the start of the file names of command's judgements.
func judgedPrefix(command string) string {
	sum := sha256.Sum256([]byte(command))
	return hex.EncodeToString(sum[:16]) + "-"
}

// RecordJudgedLine writes j for its run to take, each judgement a file of
// its own (two runs of one line each take one), and removes the ones past
// JudgedLineTTL.
func RecordJudgedLine(j JudgedLine, now time.Time) error {
	dir := JudgedDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	pruneJudged(dir, now)
	nonce := make([]byte, 8)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	j.At = isodate.Format(now)
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	name := judgedPrefix(j.Command) + now.UTC().Format("20060102T150405.000000000") + "-" + hex.EncodeToString(nonce) + ".json"
	tmp := filepath.Join(dir, "."+name)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// TakeJudgedLine is the oldest judgement of command, made in cwd (as
// written or where its links lead), not past JudgedLineTTL, and removes
// it: a judgement holds for one run. false when there is none.
func TakeJudgedLine(command, cwd string, now time.Time) (JudgedLine, bool) {
	dir := JudgedDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return JudgedLine{}, false
	}
	prefix := judgedPrefix(command)
	names := []string{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".json") && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names {
		file := filepath.Join(dir, name)
		data, err := os.ReadFile(file)
		var j JudgedLine
		if err != nil || json.Unmarshal(data, &j) != nil {
			continue
		}
		at, ok := isodate.Parse(j.At)
		if !ok || now.Sub(at) > JudgedLineTTL || at.After(now.Add(time.Minute)) {
			os.Remove(file)
			continue
		}
		if j.Command != command || project.Realish(j.Cwd) != project.Realish(cwd) {
			continue
		}
		// Only the run that removes it takes it.
		if os.Remove(file) == nil {
			return j, true
		}
	}
	return JudgedLine{}, false
}

// pruneJudged removes the judgements in dir past JudgedLineTTL, by the
// time in their names.
func pruneJudged(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		parts := strings.Split(strings.TrimSuffix(e.Name(), ".json"), "-")
		if len(parts) != 3 {
			continue
		}
		if at, err := time.Parse("20060102T150405.000000000", parts[1]); err == nil && now.Sub(at) > JudgedLineTTL {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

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
