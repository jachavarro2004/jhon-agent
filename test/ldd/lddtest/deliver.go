package lddtest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// RecordRedGreen writes the change directory dir's execution record: a
// last run that passed, after an earlier one that failed when red (its RED
// before GREEN), else with no earlier run.
func RecordRedGreen(t *testing.T, dir string, red bool) {
	t.Helper()
	support.Write(t, dir, map[string]string{"execution-record.json": RedGreenRecord(red)})
}

// RedGreenRecord is the content RecordRedGreen writes.
func RedGreenRecord(red bool) string {
	history := `[]`
	if red {
		history = `[{"timestamp":"2026-09-20T10:00:00.000Z","passed":false}]`
	}
	return `{"timestamp":"2026-09-20T10:01:00.000Z","complete":true,"scope":"full",` +
		`"executions":[{"project":".","command":"true","status":"pass","exit_code":0}],"history":` + history + "}\n"
}

// Refusal is `jhon archive`'s refusal of change with no RED before GREEN
// on record, in a layout whose directory is dir.
func Refusal(change, dir string) string {
	return "archive refused: " + change + " has no RED before GREEN on record (`tests.red_before_green` in `jhon status " + change + " --json` is not true); nothing was moved. " +
		"Record it: run `jhon executions run " + change + " --affected <base>` while its new test fails (RED), a unit's run (`--affected`) between, and `--affected <base>` again once it passes (GREEN), " +
		"where <base> is the commit the slice started from (with none, a full `jhon executions run " + change + "`); then archive again. " +
		"Only a change that alters no behaviour archives without it, while a file outside " + dir + "/ differs from the default branch (before its merge): " +
		"the standard and the verified route both keep the RED and GREEN runs of a change that alters behaviour (contracts/ldd.md, \"The record\").\n"
}

const (
	DeliverChange = "v"
	DeliverDir    = "openspec/changes/" + DeliverChange
)

var Digest = "registry.example/app@sha256:" + strings.Repeat("a", 64)

// DeliverProject is a committed root with project `a` whose resolved command
// is command, and an active change `v`.
func DeliverProject(t *testing.T, command string) string {
	t.Helper()
	root := support.GitRepo(t, Temp(t))
	support.Write(t, root, map[string]string{
		"a/go.mod":               "module example.com/a\n",
		"a/a.go":                 "package a\n",
		"openspec/config.yaml":   "test_command_override:\n  a: \"" + command + "\"\n",
		DeliverDir + "/tasks.md": "- [x] done\n",
	})
	Commit(t, root, "change")
	return root
}

func Commit(t *testing.T, root, message string) {
	t.Helper()
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "--allow-empty", "-m", message)
}

// Tested runs the tests through the recorder and commits the record, as a
// change does before delivery.
func Tested(t *testing.T, root string) {
	t.Helper()
	JhonGit(t, root, "executions", "run", DeliverChange, "--json")
	Commit(t, root, "record")
}

type Checked struct {
	support.Result
	JSON map[string]any
}

func Check(t *testing.T, root string, args ...string) Checked {
	t.Helper()
	r := JhonGit(t, root, append([]string{"deliver", "check", DeliverChange, "--json"}, args...)...)
	c := Checked{Result: r}
	if strings.TrimSpace(r.Stdout) != "" {
		c.JSON = Object(t, r.Stdout)
	}
	return c
}

func Reasons(c Checked) string { b, _ := json.Marshal(c.JSON["reasons"]); return string(b) }

// DeliveryNote opens every note route-guard gives a commit or a PR that
// runs with a step of LDD missing (T272).
const DeliveryNote = "delivery note (not a refusal; the call ran): "

// Noted is r, route-guard's answer to a commit or a PR that ran with a step
// of LDD missing (T272): it ran (exit 0, nothing on stderr) with a delivery
// note, which the result carries as Stderr in place of the refusal it
// replaced, so a test of the rule's words reads the note's.
func Noted(t *testing.T, r support.Result, msg ...any) support.Result {
	t.Helper()
	Equal(t, r.Code, 0, msg...)
	if r.Stderr != "" {
		t.Errorf("a note writes nothing on stderr: %q %v", r.Stderr, msg)
	}
	var j struct {
		HookSpecificOutput struct {
			PermissionDecision string `json:"permissionDecision"`
			AdditionalContext  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &j); err != nil || j.HookSpecificOutput.PermissionDecision != "" || !strings.Contains(j.HookSpecificOutput.AdditionalContext, DeliveryNote) {
		t.Errorf("no delivery note: %q %v", r.Stdout, msg)
	}
	r.Stderr = j.HookSpecificOutput.AdditionalContext
	return r
}

func GitCommit(t *testing.T, root, msg string) string {
	t.Helper()
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", msg)
	return strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
}
