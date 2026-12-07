package sandbox

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Bridge is a run's bridge (NewBridge): its folder, its tools, its socket
// and the calls it serves.
type Bridge struct {
	view     BridgeView
	listener *net.UnixListener
	start    Starter
	judge    Judge
	// root is the run's bubblewrap, once it started (SetRoot): a call is
	// taken only from a process it started.
	root      int
	rootReady chan struct{}
	rootOnce  sync.Once
	// parent is the parent of a process (/proc/<pid>/stat), and
	// pidNamespace its PID namespace (/proc/<pid>/ns/pid); a test gives its
	// own.
	parent       func(pid int) (int, bool)
	pidNamespace func(pid int) (uint64, bool)

	mu      sync.Mutex
	ran     []string
	counts  map[string]int
	refused []string
	covered []string
	noted   []string
	audit   func(BridgeEnded)
	live    map[*exec.Cmd]struct{}
	// broker hands the owner's credentials to the AWS tools' calls
	// (SetBroker, S3a), nil for none; jhon is this program, which their
	// credential_process runs; callsDir holds each such call's folder.
	broker   *Broker
	jhon     string
	callsDir string
	// toolPath is the trusted PATH a brokered aws gets (OutsidePath).
	toolPath string
	nextCall int
	handed   []handedTo
	dropped  []string
	unlisted bool
	userSite bool
	// files is when the run started and its home, for judging the cdk and
	// sam calls' configuration files (T286 S4); unbrokered the calls that
	// ran without credentials (UnbrokeredCall).
	files      ToolFiles
	unbrokered []string
	removed    int
	// self is this program, which the shims run; docker is
	// sandbox.docker, for the ECR sentence (L121).
	self   string
	docker bool
	// copyNote is the line's note for the project's own cdk (S4's) in a
	// run that takes the copy's place (T286 S5, Substitute), and untaken
	// the line's spellings the node shim cannot take (ProjectCDK). Once a
	// call in the copy's place was taken (reached: run or refused), the end
	// note says, in place of copyNote, which calls ran the copy: untaken,
	// and fellBack, the calls the bridge did not take, each with why.
	// copies are the copies whose place the trusted cdk took and ran, in
	// the order each was first taken; ecr the labels of the brokered calls
	// that may have logged docker in to ECR (ECRCall); roots the run's
	// project roots, where a copy the note names must be (placeCopy).
	copyNote string
	untaken  []CopyUntaken
	reached  bool
	fellBack []string
	copies   []CopyRun
	ecr      []string
	roots    []string
	closed   bool
	calls    sync.WaitGroup
	slots    chan struct{}
}

// bridgeSlots is how many calls a bridge runs at once; one more waits.
const bridgeSlots = 16

// bridgeRoot is where each run's bridge folder is made, in the user's
// runtime dir: a private tmpfs in every sandbox, so only the run that
// binds its own folder there shows it.
func bridgeRoot(in Input) string { return filepath.Join(bridgeRuntimeDir(in), "jhon-bridge") }

// bridgeRuntimeDir is the runtime dir the bridge keeps its folders in: the
// one $XDG_RUNTIME_DIR names, resolved (a bind refuses a path through a
// link, L104 blocker 3), when it is an absolute folder of this user's,
// mode 0700 (privateRuntimeDir; both are a private tmpfs in every
// sandbox), else in.RuntimeDir.
func bridgeRuntimeDir(in Input) string {
	if v := in.Env["XDG_RUNTIME_DIR"]; filepath.IsAbs(v) {
		if real := privateRuntimeDir(v, os.Getuid()); real != "" {
			return real
		}
	}
	return in.RuntimeDir
}

// NewBridge makes the bridge of a run of in for tools (BridgeTools): its
// folder, the shims that run jhon (this program's path), and its socket.
// It first removes the folders of runs that are gone (a run killed before
// it could). nil with no error when there is no tool to carry, or no
// runtime dir to make the folder in: the run then sets up nothing.
func NewBridge(in Input, tools []BridgeTool, jhon string, start Starter, judge Judge) (*Bridge, error) {
	if len(tools) == 0 || !filepath.IsAbs(bridgeRuntimeDir(in)) {
		return nil, nil
	}
	if fi, err := os.Stat(bridgeRuntimeDir(in)); err != nil || !fi.IsDir() {
		return nil, nil
	}
	// A configuration file a cdk or sam call reads that changed from now on
	// is not the project's own (T286 S4, ToolOptionProblem).
	started := time.Now()
	root := bridgeRoot(in)
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	removeGoneBridges(root)
	folder := filepath.Join(root, strconv.Itoa(os.Getpid())+"-"+strconv.FormatUint(processStart(os.Getpid()), 10))
	if err := os.Mkdir(folder, 0o700); err != nil {
		return nil, err
	}
	b := &Bridge{view: BridgeView{Folder: folder, Tools: tools}, start: start, judge: judge, rootReady: make(chan struct{}),
		parent: procParent, pidNamespace: pidNamespace, counts: map[string]int{}, live: map[*exec.Cmd]struct{}{}, slots: make(chan struct{}, bridgeSlots),
		files: ToolFiles{Started: started, Home: in.Home}, self: jhon, docker: in.Docker, roots: in.Roots}
	fail := func(err error) (*Bridge, error) {
		os.RemoveAll(folder)
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(folder, "bin"), 0o700); err != nil {
		return fail(err)
	}
	for _, t := range tools {
		if err := os.WriteFile(b.view.Shim(t.Name), []byte(BridgeShim(jhon, b.view.Socket(), t.Name)), 0o500); err != nil {
			return fail(err)
		}
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: b.view.Socket(), Net: "unix"})
	if err != nil {
		return fail(err)
	}
	l.SetUnlinkOnClose(false)
	b.listener = l
	go b.serve()
	return b, nil
}

// removeGoneBridges removes the folders in root of runs whose process is
// gone (<pid>-<start>, alive): what a run killed before its end left.
func removeGoneBridges(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, start, ok := strings.Cut(e.Name(), "-")
		p, err1 := strconv.Atoi(pid)
		s, err2 := strconv.ParseUint(start, 10, 64)
		if !ok || err1 != nil || err2 != nil || !e.IsDir() || alive(p, s) {
			continue
		}
		os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

// View is what the run's sandbox shows of b (Input.Bridge).
func (b *Bridge) View() *BridgeView {
	v := b.view
	return &v
}

// SetRoot gives b the run's bubblewrap once it started: calls wait for it.
func (b *Bridge) SetRoot(pid int) {
	b.rootOnce.Do(func() {
		b.root = pid
		close(b.rootReady)
	})
}

// Substitute has b run the trusted cdk in the place of the project's own
// copy for this run (T286 S5, cdkcopy.go), when it can: b carries cdk,
// hands the owner's credentials (a broker with a profile listed in
// sandbox.deploy_profiles), and the first node on in's PATH is one Jhon
// may shadow (trustedNode: outside every writable area, really named
// node, a program file, not a dispatcher shim). The view then shows the
// node shim (NodeShimScript) over that node's real file and that node in
// b's folder. Whether it does; why, with the fix, when only the first
// node on PATH keeps it from it (for the line's note); set before the run
// starts (View).
func (b *Bridge) Substitute(h Host, in Input) (bool, string) {
	b.mu.Lock()
	brokered := b.broker != nil && len(b.broker.Listed) > 0
	b.mu.Unlock()
	cdk := slices.IndexFunc(b.view.Tools, func(t BridgeTool) bool { return t.Name == "cdk" })
	if !brokered || cdk < 0 || b.view.Node != nil || in.Stat == nil || slices.ContainsFunc(b.view.Tools, func(t BridgeTool) bool { return t.Name == "node" }) {
		return false, ""
	}
	real, why := trustedNode(h, in)
	if real == "" {
		return false, why
	}
	shim, inner := b.view.Shim("node"), filepath.Join(b.view.Folder, "bin", "node.real")
	if os.WriteFile(shim, []byte(NodeShimScript(b.self, b.view.Socket(), inner, b.view.Tools[cdk].Real)), 0o500) != nil {
		return false, ""
	}
	if os.WriteFile(inner, nil, 0o400) != nil {
		os.Remove(shim)
		return false, ""
	}
	b.view.Node = &NodeShim{Real: real, Inner: inner}
	return true, ""
}

// SetCopyNote gives b the line's note for the project's own cdk (S4's,
// ProjectCDK) of a run that takes the copy's place (Substitute), and the
// line's spellings the node shim cannot take: once a call in the copy's
// place was taken, the end note says those, and the calls the bridge did
// not take, in place of the note (EndNote).
func (b *Bridge) SetCopyNote(note string, untaken []CopyUntaken) {
	b.mu.Lock()
	b.copyNote, b.untaken = note, untaken
	b.mu.Unlock()
}

// Note is what the bridge says at the run's end, alone (BridgeNote).
func (b *Bridge) Note() string { return b.EndNote("") }

// EndNote is the one line the run ends with (BridgeNote): the bridge's
// note and deployNote, the line's own deploy note ("" for none), as one.
// Once a call in the copy's place was taken (run or refused: T286 S5),
// the project's cdk note (SetCopyNote) leaves deployNote, whose "it runs
// in the sandbox" no longer holds for the line as a whole, and the note
// says in its place which calls ran the copy: each spelling the node shim
// cannot take (CopyUntaken), and each call the bridge did not take, with
// why (L136 B2); T285's "so which cdk runs is not known" leaves it too
// once the trusted cdk ran in the copy's place.
func (b *Bridge) EndNote(deployNote string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var left []string
	if b.copyNote != "" && b.reached {
		deployNote = strings.TrimSuffix(strings.Replace(deployNote, "; "+b.copyNote, "", 1), b.copyNote)
		for _, u := range b.untaken {
			left = append(left, u.said())
		}
		left = append(left, b.fellBack...)
	}
	if len(b.copies) > 0 {
		deployNote = strings.ReplaceAll(deployNote, unknownCdkSaid, ", not by its name")
	}
	return BridgeNote(BridgeEnd{Ran: b.ran, Counts: b.counts, Refused: b.refused, Covered: b.covered, Noted: b.noted, Handed: handedSaid(b.handed), Dropped: b.dropped, Unlisted: b.unlisted, Removed: b.removed, UserSite: b.userSite, Unbrokered: b.unbrokered,
		Substituted: b.copies, CopyLeft: left, ECR: b.ecr}, deployNote)
}

// callProfile is the AWS profile call uses: its own (CallProfile), and for
// cdk the one its configuration names when its line names none, which cdk
// takes over AWS_PROFILE (T286 S4).
func (b *Bridge) callProfile(call BridgeCall) string {
	profile := CallProfile(call)
	if call.Tool == "cdk" && !ArgProfile(call) {
		if p := CDKConfigProfile(call, b.files.Home); p != "" {
			profile = p
		}
	}
	return profile
}

// noCredentials is why the broker would hand call none of the owner's
// credentials, "" when it would: a tool it brokers, no credentials of the
// script's own, a profile sandbox.deploy_profiles lists and the owner's
// config names (T286 S5: a call in a copy's place is taken only then).
func (b *Bridge) noCredentials(call BridgeCall) string {
	switch {
	case b.broker == nil || len(b.broker.Listed) == 0 || !slices.Contains(BrokeredTools, call.Tool):
		return "the bridge hands no credentials in this run"
	case OwnCredentials(call.Env):
		return "it has AWS credentials of the script's own"
	}
	profile := b.callProfile(call)
	if ListedProblem(profile, b.broker.Listed) != "" {
		return "its profile " + profile + " is not one sandbox.deploy_profiles lists"
	}
	if ProfileProblem(profile, b.broker.Profiles) != "" {
		return "its profile " + profile + " is not in the owner's AWS config"
	}
	return ""
}

// copyRun is what the note says of call, one in a copy's place: the
// trusted cdk's file and version, and the copy's, named only as a file of
// the run's project (placeCopy) and its version read only from its own
// package folder (cdkPackageVersion).
func (b *Bridge) copyRun(call BridgeCall) CopyRun {
	copy := placeCopy(call.Copy, b.roots)
	r := CopyRun{Trusted: call.File, Copy: copy}
	if copy != "" {
		r.CopyVersion = cdkPackageVersion(copy)
	}
	for _, t := range b.view.Tools {
		if t.Name == call.Tool {
			r.TrustedVersion = cdkPackageVersion(t.Real)
		}
	}
	return r
}

// Audit gives b what records each call once it ended or was refused
// (T286 S2); set before the run starts (SetRoot), as no call is served
// before.
func (b *Bridge) Audit(record func(BridgeEnded)) {
	b.mu.Lock()
	b.audit = record
	b.mu.Unlock()
}

// ended hands e to the audit, when b has one.
func (b *Bridge) ended(e BridgeEnded) {
	b.mu.Lock()
	record := b.audit
	b.mu.Unlock()
	if record != nil {
		record(e)
	}
}

// Close stops b: no call is taken any more, every tool still running is
// killed, and its folder is removed.
func (b *Bridge) Close() {
	b.mu.Lock()
	b.closed = true
	for cmd := range b.live {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
	}
	b.mu.Unlock()
	b.listener.Close()
	done := make(chan struct{})
	go func() { b.calls.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	os.RemoveAll(b.view.Folder)
	if b.broker != nil {
		b.broker.Forget()
		os.RemoveAll(b.callsDir)
	}
}

// serve takes each call until b is closed.
func (b *Bridge) serve() {
	for {
		conn, err := b.listener.AcceptUnix()
		if err != nil {
			return
		}
		b.calls.Add(1)
		go func() {
			defer b.calls.Done()
			defer conn.Close()
			b.slots <- struct{}{}
			defer func() { <-b.slots }()
			b.call(conn)
		}()
	}
}

// refuse records why a call was refused, tells the caller on its stderr
// when it is this sandbox's (stderr not nil) or in the answer when it is
// not, and answers 126, a shell's "cannot execute". The record names the
// call (BridgeCallLabel) and why, its fix included, for the run's note,
// in the words the caller was told.
func (b *Bridge) refuse(conn *net.UnixConn, stderr *os.File, call BridgeCall, why string) {
	name := BridgeCallLabel(call)
	if call.Tool == "" {
		name = "a call"
	}
	b.mu.Lock()
	b.refused = append(b.refused, name+": "+why)
	b.mu.Unlock()
	end := bridgeEnd{Exit: 126}
	if stderr != nil {
		fmt.Fprintf(stderr, "jhon sandbox: the bridge refused %s: %s\n", name, why)
	} else {
		end.Why = why
	}
	writeMessage(conn, end)
}

// call serves one connection: the call is read with its descriptors, its
// caller checked, the call judged, and its tool run in its own sandbox;
// then the caller gets its end.
func (b *Bridge) call(conn *net.UnixConn) {
	call, stdio, err := receiveCall(conn)
	defer func() {
		for _, f := range stdio {
			if f != nil {
				f.Close()
			}
		}
	}()
	// A caller outside this sandbox is told nothing on its descriptors.
	if why := b.peerProblem(conn, call.Tool, b.rootReady, func() int { return b.root }); why != "" {
		b.refuse(conn, nil, call, why)
		b.ended(BridgeEnded{Call: call, Refused: "a caller outside its sandbox"})
		return
	}
	if err != nil {
		b.refuse(conn, stdio[2], call, "the call could not be read ("+err.Error()+"); fix: call it again")
		return
	}
	if why := callProblem(call, b.view.Tools); why != "" {
		b.refuse(conn, stdio[2], call, why)
		b.ended(BridgeEnded{Call: call, Refused: "not a tool it carries"})
		return
	}
	for _, t := range b.view.Tools {
		if t.Name == call.Tool {
			call.File = t.File
		}
	}
	// A call in the place of the project's own copy of cdk (T286 S5): the
	// trusted cdk runs, as for cdk by its name, only for a call the broker
	// hands the owner's credentials; for any other the shim runs node on
	// the copy itself, in the script's sandbox, as before.
	var copyRun CopyRun
	if call.Copy != "" {
		if why := copyCallProblem(call, b.view.Node); why != "" {
			b.refuse(conn, stdio[2], call, why)
			b.ended(BridgeEnded{Call: call, Refused: "not a copy it takes the place of"})
			return
		}
		if why := b.noCredentials(call); why != "" {
			b.mu.Lock()
			if s := fellBackSaid(BridgeCallLabel(call), why); !slices.Contains(b.fellBack, s) {
				b.fellBack = append(b.fellBack, s)
			}
			b.mu.Unlock()
			writeMessage(conn, bridgeEnd{Fallback: true})
			return
		}
		b.mu.Lock()
		b.reached = true
		b.mu.Unlock()
		copyRun = b.copyRun(call)
	}
	var verdict Verdict
	if b.judge != nil {
		verdict = b.judge(call)
		if verdict.Refusal != "" {
			b.refuse(conn, stdio[2], call, verdict.Refusal)
			b.ended(BridgeEnded{Call: call, Refused: verdict.Kind})
			return
		}
	}
	// An AWS tool's call gets the owner's credentials through a folder and
	// a socket of its own (S3a), unless the script gave it its own.
	var cl *callListener
	if b.broker != nil && slices.Contains(BrokeredTools, call.Tool) && !OwnCredentials(call.Env) {
		profile := b.callProfile(call)
		// With no profile listed (S3b, L92) the broker hands nothing: the
		// call runs as before it, and the note says how to list one.
		listed := len(b.broker.Listed) > 0
		why, container := "", ""
		if listed {
			why = MintingProblem(call)
			if why == "" {
				why = BrokerOptionProblem(call)
			}
			// cdk's and sam's own options and configuration (T286 S4).
			if why == "" {
				why = ToolOptionProblem(call, b.files)
			}
			// A sam call that needs no credentials, or starts containers
			// outside every sandbox, runs without the owner's credentials,
			// said in the note (UnbrokeredCall).
			if why == "" {
				if container = UnbrokeredCall(call); container != "" {
					listed = false
					b.mu.Lock()
					if c := BridgeCallLabel(call) + " (" + container + ")"; !slices.Contains(b.unbrokered, c) {
						b.unbrokered = append(b.unbrokered, c)
					}
					b.mu.Unlock()
				}
			}
		}
		if listed {
			if why == "" {
				why = ListedProblem(profile, b.broker.Listed)
			}
			if why == "" {
				why = ProfileProblem(profile, b.broker.Profiles)
			}
			// The credentials are fetched when the tool first asks
			// (callListener.answer), not here (L89 residual 4).
			if why == "" {
				var err error
				if cl, err = b.newCallListener(call, profile); err != nil {
					why = "its credentials cannot be set up (" + err.Error() + "); fix: run the command again"
				}
			}
		} else if container == "" {
			b.mu.Lock()
			b.unlisted = true
			b.mu.Unlock()
		}
		if why != "" {
			b.refuse(conn, stdio[2], call, why)
			b.ended(BridgeEnded{Call: call, Refused: "credentials", Profile: profile})
			return
		}
	}
	if cl != nil {
		defer cl.close()
		// aws by allowlist, with a trusted PATH and a private HOME (L100
		// B2); cdk and sam run the project's own code by design (L49), so
		// they keep the script's environment less the deny list.
		var kept, dropped []string
		if call.Tool == "aws" {
			kept, dropped = AWSToolEnv(call.Env, b.toolPath, cl.home)
		} else {
			kept, dropped = BrokerEnv(call.Env)
			kept = append(kept, BrokerSet()...)
		}
		call.Env = append(kept, "AWS_CONFIG_FILE="+cl.config, "AWS_SHARED_CREDENTIALS_FILE="+cl.creds)
		call.Broker = cl.dir
		b.mu.Lock()
		for _, d := range dropped {
			if !slices.Contains(b.dropped, d) {
				b.dropped = append(b.dropped, d)
			}
		}
		b.mu.Unlock()
	}
	cmd, done, problem := b.start(call)
	if problem != "" {
		b.refuse(conn, stdio[2], call, problem)
		return
	}
	defer done()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdio[0], stdio[1], stdio[2]
	// What a brokered tool writes passes through the scanner, which takes
	// out every credential the call was handed (S3b).
	if cl != nil {
		cl.mu.Lock()
		cl.out, cl.err = NewScanner(stdio[1]), NewScanner(stdio[2])
		// A brokered aws that cannot load its own Python modules (an AWS
		// CLI in the user site, which it runs without) is said in the note.
		if call.Tool == "aws" {
			cl.err.Watch("ModuleNotFoundError")
		}
		// A trusted cdk in a copy's place that cannot read the assembly
		// the project's app made gets one line after its error (T286 S5).
		if call.Copy != "" {
			cl.err.Watch(cdkMismatch)
		}
		cmd.Stdout, cmd.Stderr = cl.out, cl.err
		cl.mu.Unlock()
		cmd.WaitDelay = 5 * time.Second
	}
	// The tool ends with this process, killed or not: its parent-death
	// signal is tied to the thread that starts it, which stays this
	// goroutine's until it ended.
	DieWithParent(cmd)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		b.refuse(conn, stdio[2], call, "the run that holds the bridge is ending; fix: run the command again")
		return
	}
	// A variable or argument over the kernel's limit for one never starts
	// (L104 advisory b): the call is told what to shorten.
	if why := oversizeProblem(call, int(^uint(0)>>1)); why != "" {
		b.mu.Unlock()
		b.refuse(conn, stdio[2], call, why)
		return
	}
	if err := cmd.Start(); err != nil {
		b.mu.Unlock()
		why := "it cannot start (" + err.Error() + "); fix: run the command again; if it fails the same way, run that " + call.Tool + " line alone"
		if errors.Is(err, syscall.E2BIG) {
			if why = oversizeProblem(call, argLimit()); why == "" {
				why = "its variables and arguments are more than the kernel lets a program start with; fix: shorten the largest, or put them in files the tool reads, then call it again"
			}
		}
		b.refuse(conn, stdio[2], call, why)
		return
	}
	b.live[cmd] = struct{}{}
	if cl != nil {
		cl.setRoot(cmd.Process.Pid)
	}
	if b.counts[call.Tool] == 0 {
		b.ran = append(b.ran, call.Tool)
	}
	b.counts[call.Tool]++
	if verdict.Note != "" && !slices.Contains(b.noted, verdict.Note) {
		b.noted = append(b.noted, verdict.Note)
	}
	if c := BridgeCallLabel(call) + " (" + verdict.Covered + ")"; verdict.Covered != "" && !slices.Contains(b.covered, c) {
		b.covered = append(b.covered, c)
	}
	if call.Copy != "" {
		i := slices.IndexFunc(b.copies, func(r CopyRun) bool { return r.Copy == copyRun.Copy })
		if i < 0 {
			b.copies = append(b.copies, copyRun)
			i = len(b.copies) - 1
		}
		b.copies[i].Calls++
	}
	// With sandbox.docker on, a brokered deploy that publishes image
	// assets may log docker in to ECR (L121): said, not refused.
	if l := ECRCall(call); cl != nil && b.docker && l != "" && !slices.Contains(b.ecr, l) {
		b.ecr = append(b.ecr, l)
	}
	b.mu.Unlock()
	began := time.Now()
	// The caller's signals go to the tool; the caller gone ends it.
	go func() {
		for {
			var s bridgeSignal
			if err := readMessage(conn, nil, &s); err != nil {
				cmd.Process.Kill()
				return
			}
			if s.Signal > 0 && s.Signal < 65 {
				cmd.Process.Signal(syscall.Signal(s.Signal))
			}
		}
	}()
	_ = cmd.Wait()
	b.mu.Lock()
	delete(b.live, cmd)
	b.mu.Unlock()
	end := bridgeEnd{Exit: 1}
	if st := cmd.ProcessState; st != nil {
		end.Exit = st.ExitCode()
		if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			end.Exit, end.Killed = 128+int(ws.Signal()), int(ws.Signal())
		}
	}
	if cl != nil {
		cl.out.Close()
		cl.err.Close()
		if cl.err.Saw() && call.Tool == "aws" {
			b.mu.Lock()
			b.userSite = true
			b.mu.Unlock()
		}
		if cl.err.Saw() && call.Copy != "" {
			fmt.Fprintln(stdio[2], mismatchLine(copyRun))
		}
	}
	writeMessage(conn, end)
	ended := BridgeEnded{Call: call, Exit: end.Exit, Duration: time.Since(began)}
	if cl != nil {
		ended.Profile, ended.Handed = cl.profile, cl.count()
		b.mu.Lock()
		b.handed = addHanded(b.handed, cl.profile, BridgeCallLabel(call), ended.Handed)
		b.removed += cl.out.Removed() + cl.err.Removed()
		b.mu.Unlock()
	}
	b.ended(ended)
}

// receiveCall reads a call and the caller's three standard descriptors,
// which come with its first bytes.
func receiveCall(conn *net.UnixConn) (BridgeCall, [3]*os.File, error) {
	var stdio [3]*os.File
	var call BridgeCall
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	defer conn.SetReadDeadline(time.Time{})
	buf := make([]byte, 4096)
	oob := make([]byte, syscall.CmsgSpace(3*4))
	n, oobn, _, _, err := conn.ReadMsgUnix(buf, oob)
	if err != nil {
		return call, stdio, err
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return call, stdio, err
	}
	var fds []int
	for _, m := range msgs {
		got, err := syscall.ParseUnixRights(&m)
		if err == nil {
			fds = append(fds, got...)
		}
	}
	for i, fd := range fds {
		if i < 3 {
			stdio[i] = os.NewFile(uintptr(fd), "caller-"+strconv.Itoa(i))
		} else {
			syscall.Close(fd)
		}
	}
	if len(fds) != 3 {
		return call, stdio, errors.New("it came with " + strconv.Itoa(len(fds)) + " descriptors, not the caller's standard three")
	}
	err = readMessage(conn, buf[:n], &call)
	return call, stdio, err
}

// peerProblem is why the caller on conn may not call, "" when it may: the
// same user as this run, and a process the run's bubblewrap started, in a
// PID namespace that is not the run's own (L49). Its
// process is held by a pidfd where the kernel gives one (SO_PEERPIDFD), so
// a pid that a new process took meanwhile is not taken for the caller.
func (b *Bridge) peerProblem(conn *net.UnixConn, tool string, ready <-chan struct{}, rootOf func() int) string {
	from := "; fix: call " + tool + " from the command this run started"
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		return "the sandbox it came from never started; fix: run the command again"
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return "its caller cannot be read; fix: call it again"
	}
	var cred *syscall.Ucred
	pidfd := -1
	raw.Control(func(fd uintptr) {
		cred, err = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if v, e := syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, soPeerPidfd); e == nil {
			pidfd = v
		}
	})
	if pidfd >= 0 {
		defer syscall.Close(pidfd)
	}
	if err != nil || cred == nil {
		return "its caller cannot be read; fix: call it again"
	}
	if int(cred.Uid) != os.Getuid() {
		return "it came from another user's process" + from
	}
	pid := int(cred.Pid)
	if pidfd >= 0 {
		pid = pidOfPidfd(pidfd)
	}
	if !descends(pid, rootOf(), b.parent) {
		return "it came from a process outside this run's sandbox" + from
	}
	// The run's bubblewrap starts its program in a PID namespace of its own
	// (--unshare-pid): a caller in the run's, or one whose namespace cannot
	// be read, is none of its sandbox's processes.
	mine, ok := b.pidNamespace(os.Getpid())
	theirs, ok2 := b.pidNamespace(pid)
	if !ok || !ok2 {
		return "it came from a process whose PID namespace cannot be read" + from
	}
	if mine == theirs {
		return "it came from a process outside this run's sandbox (its PID namespace is the run's own)" + from
	}
	// The pid is still the caller's: no new process took it meanwhile.
	if pidfd >= 0 && pidOfPidfd(pidfd) != pid {
		return "it came from a process outside this run's sandbox" + from
	}
	return ""
}

// soPeerPidfd is SO_PEERPIDFD (Linux 6.5).
const soPeerPidfd = 77

// pidOfPidfd is the pid a pidfd holds (/proc/self/fdinfo, Pid:), -1 for a
// process that ended or one that cannot be read.
func pidOfPidfd(fd int) int {
	data, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(fd))
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "Pid:"); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return -1
			}
			return n
		}
	}
	return -1
}

// descends is whether root started pid, at any depth (parent), root itself
// not counted.
func descends(pid, root int, parent func(int) (int, bool)) bool {
	if pid <= 1 || root <= 1 || pid == root {
		return false
	}
	for range 256 {
		p, ok := parent(pid)
		if !ok || p <= 0 {
			return false
		}
		if p == root {
			return true
		}
		if p == 1 {
			return false
		}
		pid = p
	}
	return false
}

// pidNamespace is the PID namespace pid lives in, as the inode of
// /proc/<pid>/ns/pid; false when it cannot be read.
func pidNamespace(pid int) (uint64, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat("/proc/"+strconv.Itoa(pid)+"/ns/pid", &st); err != nil {
		return 0, false
	}
	return st.Ino, true
}

// procParent is the parent of pid as /proc/<pid>/stat gives it, in this
// process's PID namespace.
func procParent(pid int) (int, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	s := string(data)
	fields := strings.Fields(s[strings.LastIndex(s, ")")+1:])
	if len(fields) < 2 {
		return 0, false
	}
	p, err := strconv.Atoi(fields[1])
	return p, err == nil
}

// ToolSandbox is the Starter of a run of in with bubblewrap: each call's
// tool runs in a sandbox of its own, in's view read anew with no bridge in
// it, in the call's folder, with the caller's environment, through jhon
// sandbox enter as every run (Open, Bound.Command); its file is the one a
// line of its own runs (BridgeCall.File).
//
// Bubblewrap itself runs outside the sandbox: it starts with a fixed
// environment of the run's own (ToolSandboxEnv), never the call's, so no
// variable of the script's (LD_PRELOAD, a loader's or a locale's path)
// reaches a process outside (L100 B1); the call's variables enter only as
// bubblewrap's --setenv for what runs inside, the fixed ones it lacks as
// --unsetenv, before the sandbox's own options (which win).
func ToolSandbox(bwrap string, in Input) Starter {
	fixed := ToolSandboxEnv(in)
	return func(call BridgeCall) (*exec.Cmd, func(), string) {
		bound, p := Open(toolInput(in.Fresh(), call))
		if p != nil {
			return nil, nil, "its sandbox cannot be set up: " + p.Reason + "; fix: " + p.Fix
		}
		argv := append(append(append([]string{bwrap}, toolEnvArgs(fixed, call.Env)...), bound.Args...), bound.Command(append([]string{call.File}, call.Args...))...)
		return &exec.Cmd{Path: bwrap, Args: argv, Env: fixed, ExtraFiles: bound.ExtraFiles()}, bound.Close, ""
	}
}

// bridgeForwarded are the signals the shim hands to the tool.
var bridgeForwarded = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// BridgeCallMain is `jhon sandbox bridge-call --socket <socket> [--copy
// <bin> --node <node>] -- <tool> [args...]`, the shim's (BridgeShim, and
// the node shim's, NodeShimScript, with the copy of cdk whose place the
// call takes and the trusted node): it hands the call to the run's bridge
// with this process's standard descriptors, and ends as the tool ended,
// its exit code or its signal; a call in a copy's place the bridge does
// not take (bridgeEnd.Fallback) becomes node running the copy, here, in
// the script's sandbox, as before (T286 S5). Outside Jhon's sandbox it
// runs nothing. 2 for arguments it does not take; 126 when the bridge
// cannot be reached or refuses the call.
func BridgeCallMain(args []string) int {
	usage := func() int {
		os.Stderr.WriteString("usage: jhon sandbox bridge-call --socket <socket> [--copy <bin> --node <node>] -- <tool> [args...]\n")
		return 2
	}
	if len(args) < 4 || args[0] != "--socket" {
		return usage()
	}
	socket, rest := args[1], args[2:]
	copy, node := "", ""
	for len(rest) >= 2 && (rest[0] == "--copy" || rest[0] == "--node") {
		if rest[0] == "--copy" {
			copy = rest[1]
		} else {
			node = rest[1]
		}
		rest = rest[2:]
	}
	if len(rest) < 2 || rest[0] != "--" || (copy == "") != (node == "") {
		return usage()
	}
	tool, toolArgs := rest[1], rest[2:]
	if !Inside() {
		fmt.Fprintf(os.Stderr, "jhon sandbox: the bridge did not run %s: bridge-call runs only inside Jhon's sandbox, where it carries a deploy tool's call; fix: outside it, run %s itself\n", tool, tool)
		return 126
	}
	fail := func(why string) int {
		fmt.Fprintf(os.Stderr, "jhon sandbox: the bridge did not run %s: %s; fix: run the script in your own terminal, or each of its %s lines alone\n", tool, why, tool)
		return 126
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail("the folder it was called in cannot be named (" + err.Error() + ")")
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return fail("the bridge of this sandbox cannot be reached (" + err.Error() + ")")
	}
	defer conn.Close()
	data, err := jsonCall(BridgeCall{Tool: tool, Args: toolArgs, Cwd: cwd, Env: os.Environ(), Copy: copy})
	if err != nil {
		return fail(err.Error())
	}
	fds, closeFds := standardFds()
	defer closeFds()
	msg := frame(data)
	n, _, err := conn.WriteMsgUnix(msg, syscall.UnixRights(fds...), nil)
	if err == nil && n < len(msg) {
		_, err = conn.Write(msg[n:])
	}
	if err != nil {
		// The bridge may have refused it already: its answer says why (L96).
		var end bridgeEnd
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if readMessage(conn, nil, &end) == nil && end.Why != "" {
			fmt.Fprintf(os.Stderr, "jhon sandbox: the bridge refused %s: %s\n", BridgeCallLabel(BridgeCall{Tool: tool, Args: toolArgs}), end.Why)
			return end.Exit
		}
		return fail("the call could not be sent (" + err.Error() + ")")
	}
	closeFds()
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, bridgeForwarded...)
	go func() {
		for s := range signals {
			if n, ok := s.(syscall.Signal); ok {
				writeMessage(conn, bridgeSignal{Signal: int(n)})
			}
		}
	}()
	var end bridgeEnd
	if err := readMessage(conn, nil, &end); err != nil {
		if errors.Is(err, io.EOF) {
			return fail("the bridge ended before the tool did")
		}
		return fail("the bridge's answer could not be read (" + err.Error() + ")")
	}
	if end.Fallback && copy != "" {
		signal.Stop(signals)
		err := syscall.Exec(node, append([]string{"node", copy}, toolArgs...), os.Environ())
		return fail("node could not run the project's copy of cdk (" + err.Error() + ")")
	}
	if end.Why != "" {
		fmt.Fprintf(os.Stderr, "jhon sandbox: the bridge refused %s: %s\n", BridgeCallLabel(BridgeCall{Tool: tool, Args: toolArgs}), end.Why)
	}
	if end.Killed > 0 && end.Killed < 65 {
		signal.Reset(syscall.Signal(end.Killed))
		syscall.Kill(os.Getpid(), syscall.Signal(end.Killed))
		time.Sleep(100 * time.Millisecond)
	}
	return end.Exit
}

// standardFds are this process's descriptors 0, 1 and 2, each one that is
// closed replaced by the null device, and what closes those replacements.
func standardFds() ([]int, func()) {
	var opened []int
	fds := []int{0, 1, 2}
	for i := range fds {
		if _, err := fcntl(i, syscall.F_GETFD, 0); err != nil {
			if fd, err := syscall.Open("/dev/null", syscall.O_RDWR|syscall.O_CLOEXEC, 0); err == nil {
				fds[i] = fd
				opened = append(opened, fd)
			}
		}
	}
	return fds, func() {
		for _, fd := range opened {
			syscall.Close(fd)
		}
		opened = nil
	}
}

// privateRuntimeDir is p resolved (every link followed), when that is an
// absolute folder uid owns with mode 0700; "" otherwise.
func privateRuntimeDir(p string, uid int) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil || !filepath.IsAbs(real) {
		return ""
	}
	var st syscall.Stat_t
	if syscall.Lstat(real, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != uid || st.Mode&0o777 != 0o700 {
		return ""
	}
	return real
}

// argLimit is the most a program's arguments and environment may hold
// together when it starts: a quarter of the stack's limit, at most 6 MiB
// and at least argStringLimit, as the kernel reckons it.
func argLimit() int {
	limit := 6 << 20
	var r syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_STACK, &r) == nil && r.Cur/4 < uint64(limit) {
		limit = int(r.Cur / 4)
	}
	return max(limit, argStringLimit)
}
