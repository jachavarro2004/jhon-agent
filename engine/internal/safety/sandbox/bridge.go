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

// ToolSandboxEnv is the environment the tool's bubblewrap starts with,
// outside the sandbox: the run's own trusted PATH (OutsidePath: no folder a
// sandboxed command may change) and nothing else; nothing of a call's.
func ToolSandboxEnv(in Input) []string { return []string{"PATH=" + OutsidePath(in)} }

// toolEnvArgs are bubblewrap's options that give what runs inside the
// call's environment env, bubblewrap itself started with fixed: each
// variable of env as --setenv, and each of fixed that env lacks as
// --unsetenv. A name that is empty or holds = is no variable and is left out.
func toolEnvArgs(fixed, env []string) []string {
	var args []string
	seen := map[string]bool{}
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		seen[name] = true
		args = append(args, "--setenv", name, value)
	}
	for _, kv := range fixed {
		if name, _, _ := strings.Cut(kv, "="); !seen[name] {
			args = append(args, "--unsetenv", name)
		}
	}
	return args
}

// TrustedTool is the file a line of its own runs for name outside the
// sandbox: the first executable of that name on in's PATH (onPath), when
// no sandboxed command may have written it (trustedFile); "" otherwise.
func TrustedTool(h Host, in Input, name string) string {
	if slices.ContainsFunc(in.Path, func(d string) bool { return !filepath.IsAbs(d) }) {
		return ""
	}
	file, _ := onPath(h, in, name)
	if file == "" || !trustedFile(in, writable(in), file) {
		return ""
	}
	return file
}

// BridgeView is what a sandbox with a bridge shows besides its layout
// (Input.Bridge): the bridge's folder, read-only, and over each tool's
// real file its shim.
type BridgeView struct {
	Folder string
	Tools  []BridgeTool
	// Node is the node shim of a run that runs the trusted cdk in the
	// place of the project's own copy (T286 S5, Bridge.Substitute), nil
	// for none.
	Node *NodeShim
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
	// The trusted node, shown in the folder for the shim to run, and the
	// shim over its file (T286 S5).
	if v.Node != nil {
		out = append(out, mount{path: v.Node.Inner, kind: read, source: v.Node.Real}, mount{path: v.Node.Real, kind: read, source: v.Shim("node")})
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
	// Broker is the folder of the generated AWS config of a call that gets
	// the owner's credentials (S3a), set once the run took it; "" for one
	// that gets none.
	Broker string `json:"-"`
	// Copy is the real path of the project's copy of cdk whose place the
	// call takes (T286 S5), as the node shim sends it; "" for a call of
	// the tool by its name.
	Copy string `json:"copy,omitempty"`
}

// Starter is how the bridge starts the tool of a call it took: a command
// not started yet, whose standard descriptors the bridge sets, and what to
// do once it ended; or why it cannot start. ToolSandbox is the run's.
type Starter func(call BridgeCall) (cmd *exec.Cmd, done func(), problem string)

// Verdict is what a Judge decides about a call: Refusal is why it does not
// run, "" when it runs, and Kind what refused it, for the audit (the guard,
// the rule); Note is what the guards say of a call that runs (a mode that
// let it through), and Covered, for a call the line's own judgement
// covers (one the line writes, judged by the hook before the run: T286
// S2), what judged it; both for the run's end.
type Verdict struct {
	Refusal, Kind, Note, Covered string
}

// Judge decides about a call the bridge took before the tool starts (T286
// S2). nil runs every call.
type Judge func(call BridgeCall) Verdict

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
	// Profile is the AWS profile the call was given credentials for (S3a),
	// and Handed how many times its tool took them; "" and 0 for a call
	// that got none.
	Profile string
	Handed  int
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
	in.Env, in.Bridge, in.Bridged, in.Cwd, in.BrokerFolder = env, nil, true, call.Cwd, call.Broker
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
	// Fallback answers a call in a copy's place (T286 S5) the bridge does
	// not take, as it would hand it no credentials: the caller runs node on
	// the copy itself, in its own sandbox, as before.
	Fallback bool `json:"fallback,omitempty"`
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
	return readMessageLimit(r, head, v, bridgeMessageLimit)
}

// readMessageLimit is readMessage for a message of at most limit bytes.
func readMessageLimit(r io.Reader, head []byte, v any, limit uint32) error {
	var size [4]byte
	n := copy(size[:], head)
	if _, err := io.ReadFull(r, size[n:]); err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(size[:])
	if length > limit {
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
// it carries, named by its bare name, and an absolute folder; each with
// its fix (S11).
func callProblem(call BridgeCall, tools []BridgeTool) string {
	if !slices.ContainsFunc(tools, func(t BridgeTool) bool { return t.Name == call.Tool }) {
		names := make([]string, len(tools))
		for i, t := range tools {
			names[i] = t.Name
		}
		return strconv.Quote(call.Tool) + " is not one of the deploy tools this bridge carries (" + strings.Join(names, ", ") + "); fix: run " + call.Tool + " itself: only the tools of sandbox.deploy_tools go through the bridge"
	}
	if !filepath.IsAbs(call.Cwd) || filepath.Clean(call.Cwd) != call.Cwd {
		return "the call names no absolute folder to run in; fix: call it from a folder that exists"
	}
	return ""
}

// BridgeCallLabel is how the notes name call: the tool and its subcommand
// words (BridgeSubcommand), as in aws s3 rm; never a value.
func BridgeCallLabel(call BridgeCall) string {
	return strings.Join(append([]string{call.Tool}, BridgeSubcommand(call.Tool, call.Args)...), " ")
}

// BridgeEnd is what a run's bridge has to say at its end (BridgeNote).
type BridgeEnd struct {
	// Ran are the tools that ran through it, in the order each first ran,
	// and Counts how many calls of each.
	Ran    []string
	Counts map[string]int
	// Refused are the calls it refused, each "<label>: <why>", the why
	// ending with its fix.
	Refused []string
	// Covered are the calls the line's own judgement covered (the line
	// writes them; Verdict.Covered), each "<label> (<what judged it>)".
	Covered []string
	// Noted are the guards' notes on calls that ran (a mode that let one
	// through).
	Noted []string
	// Handed are the owner's credentials handed (S3a), each "for profile
	// <p> to <label> (<n> times)" (handedSaid); Dropped the variables of
	// the script's environment those calls ran without.
	Handed  []string
	Dropped []string
	// Unlisted is whether an AWS call ran without credentials because
	// sandbox.deploy_profiles lists none (UnlistedNote); Removed is how many
	// handed values the scanner took out of what the tools wrote; UserSite
	// whether a brokered aws wrote ModuleNotFoundError (UserSiteNote).
	Unlisted bool
	Removed  int
	UserSite bool
	// Unbrokered are the calls that ran without the owner's credentials as
	// they need none or start containers outside every sandbox (UnbrokeredCall, T286 S4),
	// each "<label> (<why>)".
	Unbrokered []string
	// Substituted are the copies of the project's cdk whose place the
	// trusted cdk took (T286 S5), each once; ECR the labels of brokered
	// calls that may have logged docker in to ECR with sandbox.docker on
	// (ECRCall, L121).
	Substituted []CopyRun
	ECR         []string
	// CopyLeft are what the note says of the line's calls that ran the
	// project's copy beside the ones the trusted cdk took (L136 B2).
	CopyLeft []string
}

// UserSiteNote is what the run's note adds when a brokered aws wrote
// ModuleNotFoundError: the likely cause, an AWS CLI in the user site, and
// what the owner does.
const UserSiteNote = "a brokered aws stopped on ModuleNotFoundError: it runs with a private home and no user site, so an AWS CLI installed with pip install --user cannot load there; fix: the owner installs the AWS CLI system-wide or with its bundled installer"

// argStringLimit is the most one argument or variable of a program may
// hold when it starts: the kernel's MAX_ARG_STRLEN, 32 pages of 4 KiB.
const argStringLimit = 128 << 10

// oversizeProblem is why call's tool cannot start for its size, with what
// to shorten, "" when it fits: a variable or argument over
// argStringLimit, else all of them over limit, the most a program may
// start with (ArgLimit). The note names sizes in KiB, never a value.
func oversizeProblem(call BridgeCall, limit int) string {
	kib := func(n int) string { return strconv.Itoa(n>>10) + " KiB" }
	most := " the " + kib(argStringLimit) + " the kernel lets one variable or argument of a program hold"
	for _, kv := range call.Env {
		if name, value, _ := strings.Cut(kv, "="); len(kv) >= argStringLimit {
			return "its variable " + name + " holds " + kib(len(value)) + ", more than" + most + "; fix: shorten " + name + ", or put its value in a file the tool reads, then call it again"
		}
	}
	for i, a := range call.Args {
		if len(a) >= argStringLimit {
			return "its argument " + strconv.Itoa(i+1) + " holds " + kib(len(a)) + ", more than" + most + "; fix: shorten that argument, or put it in a file the tool reads (file://<path>), then call it again"
		}
	}
	type sized struct {
		name string
		n    int
	}
	var all []sized
	total := 0
	for _, kv := range call.Env {
		name, _, _ := strings.Cut(kv, "=")
		all = append(all, sized{name, len(kv)})
		total += len(kv) + 1 + 8
	}
	for i, a := range call.Args {
		all = append(all, sized{"argument " + strconv.Itoa(i+1), len(a)})
		total += len(a) + 1 + 8
	}
	if total <= limit {
		return ""
	}
	slices.SortStableFunc(all, func(a, b sized) int { return b.n - a.n })
	var largest []string
	for _, s := range all[:min(3, len(all))] {
		largest = append(largest, s.name+" ("+kib(s.n)+")")
	}
	return "its variables and arguments together hold " + kib(total) + ", more than the " + kib(limit) + " the kernel lets a program start with here; fix: shorten the largest (" + joinAnd(largest) + "), or put them in files the tool reads, then call it again"
}

// handedTo is how many times the calls of one label took the credentials
// of one profile.
type handedTo struct {
	profile, label string
	n              int
}

// addHanded is hs with n more handings of profile to label.
func addHanded(hs []handedTo, profile, label string, n int) []handedTo {
	if n == 0 {
		return hs
	}
	for i := range hs {
		if hs[i].profile == profile && hs[i].label == label {
			hs[i].n += n
			return hs
		}
	}
	return append(hs, handedTo{profile, label, n})
}

// handedSaid is hs as the note says them: per profile, in the order each
// was first handed, "credentials for profile <p> to <label> (<n> times)
// and …".
func handedSaid(hs []handedTo) []string {
	var profiles []string
	for _, h := range hs {
		if !slices.Contains(profiles, h.profile) {
			profiles = append(profiles, h.profile)
		}
	}
	var out []string
	for _, p := range profiles {
		var to []string
		for _, h := range hs {
			if h.profile == p {
				times := strconv.Itoa(h.n) + " times"
				if h.n == 1 {
					times = "1 time"
				}
				to = append(to, h.label+" ("+times+")")
			}
		}
		out = append(out, "credentials for profile "+p+" to "+joinAnd(to))
	}
	return out
}

// BridgeNote is the one line a run with a bridge ends with (T286 S2), in
// the deploy note's own words (DeployNoteAt): which tools ran in the
// sandbox and not outside it, with how many calls went through Jhon's
// bridge, each in a sandbox of its own without the owner's cloud
// credentials; why the tool was not outside and the fix; what the line's
// own judgement covered; what the bridge refused, each with its fix; and
// the guards' notes. deployNote is the line's own deploy note, "" when it
// has none: when one is given the two are one note, and with no call
// through the bridge it is that note alone; with none, the bridge says
// why itself (a script or program the line runs called the tool). "" when
// there is nothing to say.
func BridgeNote(e BridgeEnd, deployNote string) string {
	var parts []string
	if len(e.Ran) > 0 {
		total := 0
		var each []string
		for _, tool := range e.Ran {
			total += e.Counts[tool]
			each = append(each, tool+" "+calls(e.Counts[tool]))
		}
		// Each tool's calls by name: where the note names other tools.
		named := joinAnd(each) + ", each in a sandbox of its own"
		if total == 1 {
			named = joinAnd(each) + ", in a sandbox of its own"
		}
		said := named
		switch {
		case len(e.Ran) == 1 && total == 1:
			said = "1 call, in a sandbox of its own"
		case len(e.Ran) == 1:
			said = strconv.Itoa(total) + " calls, each in a sandbox of its own"
		}
		names := joinAnd(e.Ran)
		where := names + " ran in the sandbox, not outside it"
		creds := ", without the owner's cloud credentials"
		if len(e.Handed) > 0 {
			creds = ""
		}
		bridged := where + " (through Jhon's bridge: " + said + creds + ")"
		switch {
		case strings.Contains(deployNote, " ran in the sandbox, not outside it"):
			head, tail, _ := strings.Cut(deployNote, " ran in the sandbox, not outside it")
			if head != names {
				said = named
			}
			parts = append(parts, head+" ran in the sandbox, not outside it (through Jhon's bridge: "+said+creds+")"+tail)
		case deployNote != "":
			parts = append(parts, bridged+": "+deployNote)
		case len(e.Handed) > 0:
			parts = append(parts, bridged)
		default:
			it, run, own := "it", "runs", "its own"
			if len(e.Ran) > 1 {
				it, run, own = "them", "run", "their own"
			}
			parts = append(parts, bridged+": a script or program the line runs called "+it+", and "+names+" "+run+" outside the sandbox only on a line of "+own+"; fix: run the script in your own terminal, or each of its "+names+" lines alone")
		}
	} else if deployNote != "" {
		parts = append(parts, deployNote)
	}
	for _, r := range e.Substituted {
		parts = append(parts, r.said())
	}
	parts = append(parts, e.CopyLeft...)
	if len(e.Handed) > 0 {
		parts = append(parts, "the bridge handed "+strings.Join(e.Handed, "; "))
	}
	if len(e.ECR) > 0 {
		parts = append(parts, ECRNote(e.ECR...))
	}
	if e.Unlisted {
		parts = append(parts, UnlistedNote)
	}
	if len(e.Unbrokered) > 0 {
		parts = append(parts, "the bridge handed no credentials to "+strings.Join(e.Unbrokered, "; ")+": they ran without them, as before the broker; "+ContainerFix)
	}
	if e.Removed > 0 {
		values := "values"
		if e.Removed == 1 {
			values = "value"
		}
		parts = append(parts, "the bridge removed "+strconv.Itoa(e.Removed)+" credential "+values+" its tools printed")
	}
	// The deny list's names with why; the others a brokered aws gets by
	// allowlist only by name (L104 advisory a).
	var denied, unpassed []string
	for _, d := range e.Dropped {
		if brokerDenied(d) {
			denied = append(denied, d)
		} else {
			unpassed = append(unpassed, d)
		}
	}
	if len(denied) > 0 {
		parts = append(parts, "those calls ran without "+joinAnd(denied)+" from the script's environment, which move where requests or credentials go")
	}
	if len(unpassed) > 0 {
		parts = append(parts, unpassedNote(unpassed))
	}
	if e.UserSite {
		parts = append(parts, UserSiteNote)
	}
	if len(e.Covered) > 0 {
		parts = append(parts, "the line's own judgement covers "+joinAnd(e.Covered))
	}
	if len(e.Refused) > 0 {
		parts = append(parts, "the bridge refused "+calls(len(e.Refused))+": "+strings.Join(e.Refused, "; "))
	}
	if len(e.Noted) > 0 && len(e.Ran) > 0 {
		var said []string
		for _, n := range e.Noted {
			said = append(said, strings.TrimPrefix(n, "note (not a refusal; the call ran): "))
		}
		parts = append(parts, "the guards' notes on those calls: "+strings.Join(said, "; "))
	}
	return strings.Join(parts, "; ")
}

// calls is "1 call", "2 calls".
func calls(n int) string {
	if n == 1 {
		return "1 call"
	}
	return strconv.Itoa(n) + " calls"
}

// unpassedNamed is how many harmless variables the note names; past it,
// their count and the first unpassedShown (T313: a desktop session's
// environment holds over a hundred).
const unpassedNamed, unpassedShown = 5, 3

// unpassedNote says which variables of the script's environment a brokered
// call did not get, the deny-listed ones aside.
func unpassedNote(names []string) string {
	const tail = " of the script's environment were not passed to them"
	if len(names) <= unpassedNamed {
		return joinAnd(names) + tail
	}
	return strconv.Itoa(len(names)) + " variables" + tail + " (" + strings.Join(names[:unpassedShown], ", ") + " and " + strconv.Itoa(len(names)-unpassedShown) + " more)"
}

// joinAnd is a, b and c.
func joinAnd(xs []string) string {
	if len(xs) == 1 {
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}
