package sandbox

// The bridge (T286, odd/tasks/phase2-guards.md L48-L50, the owner's choice
// "Intermediario: el script sigue contenido"): inside the sandbox, each
// program of sandbox.deploy_tools that runs outside it on a line of its own
// is a shim that hands the call to the `jhon sandbox run` of that sandbox,
// which runs the real tool in a second sandbox, the tool's own, with the
// same view. A script that calls aws, cdk or sam stays in the sandbox, and
// so does the tool it calls.
//
// The shape:
//
//   - The run makes a folder of its own, 0700, in the user's runtime dir
//     (/run/user/<uid>/jhon-bridge/<pid>-<start>), with a listening socket
//     and one shim per tool (BridgeShim). Inside, the runtime dir is a
//     private tmpfs, so only this sandbox sees the folder, bound read-only
//     at its own path; and each tool's file, the one a line of its own runs
//     outside (onPath, trustedFile), shows the shim, so the tool's name, its
//     path and a script's own PATH all reach the bridge (BridgeView).
//   - The shim runs `jhon sandbox bridge-call`, which sends the call (the
//     tool, its arguments, its folder, its environment) and passes its
//     standard descriptors; the tool reads and writes them as its own. The
//     exit code, or the signal that ended the tool, comes back; a signal the
//     shim gets is handed on; a shim that is gone ends the tool.
//   - The run takes a call only from a process of this sandbox: the same
//     user, and a process the run's bubblewrap started (its descendant).
//   - The tool's sandbox is the work sandbox's view, read anew, with no
//     bridge in it: what the tool can read and write, the script could
//     already. It ends with the run, killed or not.
//
// A path socket and not an inherited descriptor: Python's subprocess
// (close_fds) and node's spawn drop extra descriptors, so `npm run deploy`
// calling aws would lose one.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BridgeTool is one deploy tool the bridge carries: its name, and the file
// a line of its own runs outside the sandbox (as found on PATH, and its
// real path, where the shim is shown).
type BridgeTool struct {
	Name, File, Real string
}

// BridgeTools are the programs of in.DeployTools the bridge carries, in
// their order: each one a line of its own would run outside the sandbox,
// the first executable of its name on PATH (onPath), that no sandboxed
// command may have written (trustedFile). A tool not installed, or found
// first in a folder a sandboxed command may write (a project's
// node_modules/.bin), is not carried: a call reaches what it reached
// before. nil when none is, deploy_tools empty included, which sets up
// nothing.
func BridgeTools(h Host, in Input) []BridgeTool {
	if len(in.DeployTools) == 0 || slices.ContainsFunc(in.Path, func(d string) bool { return !filepath.IsAbs(d) }) {
		return nil
	}
	open := writable(in)
	var out []BridgeTool
	for _, name := range in.DeployTools {
		file, _ := onPath(h, in, name)
		if file == "" || !trustedFile(in, open, file) {
			continue
		}
		real, _, _ := in.Stat(file)
		if slices.ContainsFunc(out, func(t BridgeTool) bool { return t.Real == real }) {
			continue
		}
		out = append(out, BridgeTool{Name: name, File: file, Real: real})
	}
	return out
}

// BridgeView is what a sandbox with a bridge shows besides its layout
// (Input.Bridge): the bridge's folder, read-only, and over each tool's
// real file its shim.
type BridgeView struct {
	Folder string
	Tools  []BridgeTool
}

// mounts are v's binds, the folder first; none for a nil v.
func (v *BridgeView) mounts() []mount {
	if v == nil {
		return nil
	}
	out := []mount{{path: v.Folder, kind: read, dir: true}}
	for _, t := range v.Tools {
		out = append(out, mount{path: t.Real, kind: read, source: v.Shim(t.Name)})
	}
	return out
}

// Socket is the bridge's socket in folder.
func (v *BridgeView) Socket() string { return filepath.Join(v.Folder, "sock") }

// Shim is the shim of tool in the bridge's folder.
func (v *BridgeView) Shim(tool string) string { return filepath.Join(v.Folder, "bin", tool) }

// BridgeShim is the shim of tool: a shell script that becomes
// `<jhon> sandbox bridge-call --socket <socket> -- <tool> <its arguments>`.
func BridgeShim(jhon, socket, tool string) string {
	return "#!/bin/sh\nexec " + shQuote(jhon) + " sandbox bridge-call --socket " + shQuote(socket) + " -- " + shQuote(tool) + " \"$@\"\n"
}

// shQuote is s as one word of a POSIX shell.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// BridgeCall is one call the bridge received: the tool by its name, its
// arguments, the folder it was made in (absolute, the same in both
// sandboxes), and the caller's environment. File is the tool's file the
// run resolved (BridgeTool.File), set once the call is taken.
type BridgeCall struct {
	Tool string   `json:"tool"`
	Args []string `json:"args"`
	Cwd  string   `json:"cwd"`
	Env  []string `json:"env"`
	File string   `json:"-"`
}

// Starter is how the bridge starts the tool of a call it took: a command
// not started yet, whose standard descriptors the bridge sets, and what to
// do once it ended; or why it cannot start. ToolSandbox is the run's.
type Starter func(call BridgeCall) (cmd *exec.Cmd, done func(), problem string)

// Judge decides about a call the bridge took before the tool starts
// (T286 S2): refusal is why it does not run, "" when it runs, and kind
// what refused it, for the audit (the guard, the rule); note is what the
// guards say of a call that runs (a mode that let it through), for the
// run's end. nil runs every call.
type Judge func(call BridgeCall) (refusal, kind, note string)

// BridgeEnded is a call the bridge took, once it ended or was refused:
// what the audit records of it (Bridge.Audit).
type BridgeEnded struct {
	Call BridgeCall
	// Refused is what refused it (Judge's kind), "" for a call that ran.
	Refused string
	// Exit is the tool's exit code, 128+n for a signal's, for a call that
	// ran.
	Exit     int
	Duration time.Duration
}

// toolInput is the Input of call's own sandbox, from in, the run's, read
// anew (Input.Fresh): its view with no bridge, in the call's folder. The
// files the cloud tools' variables name (credentialFiles, T287) are the
// ones the run hides: a relative value is read from the run's folder, not
// the call's, so a call made in another folder shows none of them. It
// unsets no credential variable (Input.Bridged): the run's sandbox unset
// the owner's, and one the script set again is its own (a local
// endpoint's test key), as it would be for a tool run in the script's
// sandbox. in itself is left as it was.
func toolInput(in Input, call BridgeCall) Input {
	env := maps.Clone(in.Env)
	for _, v := range CredentialFileVariables {
		if p := env[v]; p != "" && !strings.HasPrefix(p, "~/") && !filepath.IsAbs(p) && filepath.IsAbs(in.Cwd) {
			env[v] = filepath.Join(in.Cwd, p)
		}
	}
	in.Env, in.Bridge, in.Bridged, in.Cwd = env, nil, true, call.Cwd
	return in
}

// jsonCall is call as the shim sends it.
func jsonCall(call BridgeCall) ([]byte, error) { return json.Marshal(call) }

// bridgeEnd is what the run answers a call with when it ends: its exit
// code, or the signal that ended it; and why it was refused when the
// caller is not this sandbox's, whose descriptors are told nothing.
type bridgeEnd struct {
	Exit   int    `json:"exit"`
	Killed int    `json:"killed,omitempty"`
	Why    string `json:"why,omitempty"`
}

// bridgeSignal is a signal the shim got, for the tool.
type bridgeSignal struct {
	Signal int `json:"signal"`
}

// bridgeMessageLimit bounds one message of the bridge's: a call's
// arguments and environment fit in it (the kernel's own limit for an exec
// is about 2 MiB).
const bridgeMessageLimit = 16 << 20

// writeMessage writes v as one message: its length in 4 bytes, big-endian,
// and its JSON.
func writeMessage(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(w, data)
}

// frame is data with its length in front, as writeMessage sends it.
func frame(data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	return append(out, data...)
}

func writeFrame(w io.Writer, data []byte) error {
	_, err := w.Write(frame(data))
	return err
}

// readMessage reads one message into v; head is what was read of it
// already (the first bytes of a call, read with its descriptors).
func readMessage(r io.Reader, head []byte, v any) error {
	var size [4]byte
	n := copy(size[:], head)
	if _, err := io.ReadFull(r, size[n:]); err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(size[:])
	if length > bridgeMessageLimit {
		return errors.New("a message of " + strconv.FormatUint(uint64(length), 10) + " bytes, more than the bridge takes")
	}
	data := make([]byte, length)
	m := copy(data, head[n:])
	if _, err := io.ReadFull(r, data[m:]); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// callProblem is why the run does not take call, "" when it may: a tool
// it carries, named by its bare name, and an absolute folder.
func callProblem(call BridgeCall, tools []BridgeTool) string {
	if !slices.ContainsFunc(tools, func(t BridgeTool) bool { return t.Name == call.Tool }) {
		names := make([]string, len(tools))
		for i, t := range tools {
			names[i] = t.Name
		}
		return strconv.Quote(call.Tool) + " is not one of the deploy tools this bridge carries (" + strings.Join(names, ", ") + ")"
	}
	if !filepath.IsAbs(call.Cwd) || filepath.Clean(call.Cwd) != call.Cwd {
		return "the call names no absolute folder to run in"
	}
	return ""
}

// BridgeNote is the line a run with a bridge ends with (T286): how many
// times each tool ran through it, in ran's order, and the calls it
// refused with why; "" when it took no call. Until the bridge carries the
// owner's credentials (T286 S3) it says that a call that needs them fails
// in the tool's sandbox as in this one, and the way out.
func BridgeNote(ran []string, counts map[string]int, refused []string) string {
	if len(ran) == 0 && len(refused) == 0 {
		return ""
	}
	var said []string
	for _, tool := range ran {
		said = append(said, tool+" "+times(counts[tool]))
	}
	note := "jhon sandbox: "
	if len(said) > 0 {
		note += joinAnd(said) + " through Jhon's bridge, each call in a sandbox of its own with this one's view; the bridge does not carry the owner's cloud credentials yet, so a call that needs them fails there as it does here; fix: run that line alone (a deploy tool alone on its line runs outside the sandbox), or run the script yourself in a terminal"
	}
	if len(refused) > 0 {
		if len(said) > 0 {
			note += "; "
		}
		calls := "1 call"
		if len(refused) > 1 {
			calls = strconv.Itoa(len(refused)) + " calls"
		}
		note += "the bridge refused " + calls + ": " + strings.Join(refused, "; ")
	}
	return note
}

// bridgeNoted is the guards' notes of the calls that ran (Judge's note),
// each once, after a run's note: what the owner's mode let through.
func bridgeNoted(note string, noted []string) string {
	if note == "" || len(noted) == 0 {
		return note
	}
	var said []string
	for _, n := range noted {
		said = append(said, strings.TrimPrefix(n, "note (not a refusal; the call ran): "))
	}
	return note + "; the guards' notes on those calls: " + strings.Join(said, "; ")
}

// times is "ran once", "ran 2 times".
func times(n int) string {
	if n == 1 {
		return "ran once"
	}
	return "ran " + strconv.Itoa(n) + " times"
}

// joinAnd is a, b and c.
func joinAnd(xs []string) string {
	if len(xs) == 1 {
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}
