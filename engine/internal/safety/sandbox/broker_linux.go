package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// brokerCallsRoot is where each run keeps the folders of its calls that
// get the owner's credentials: in the user's runtime dir, beside the
// bridges' folders and never bound into the script's sandbox, so a
// script sees none of them.
func brokerCallsRoot(in Input) string {
	return filepath.Join(bridgeRuntimeDir(in), "jhon-bridge-calls")
}

// SetBroker gives b the broker of the run's owner (S3a) and jhon, the
// program the calls' credential_process runs; set before the run starts.
// It makes the run's folder for its calls, removing first the ones of runs
// that are gone.
func (b *Bridge) SetBroker(br *Broker, in Input, jhon string) error {
	root := brokerCallsRoot(in)
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	removeGoneBridges(root)
	dir := filepath.Join(root, filepath.Base(b.view.Folder))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	// The trusted PATH a brokered aws gets: the run's own, less every
	// folder a sandboxed command may change (an Input with no disk, a
	// test's, gets the system's).
	toolPath := "/usr/bin:/bin"
	if in.Stat != nil {
		toolPath = OutsidePath(in)
	}
	b.mu.Lock()
	b.broker, b.jhon, b.callsDir, b.toolPath = br, jhon, dir, toolPath
	b.mu.Unlock()
	return nil
}

// callListener is the socket of one call that gets the owner's
// credentials, in a folder of its own with the call's generated AWS config
// and an empty shared credentials file, which the call's sandbox shows
// read-only (Input.BrokerFolder). It answers a credential_process (`jhon
// sandbox credentials`) of that call's sandbox, for that call's profile.
type callListener struct {
	b                          *Bridge
	call                       BridgeCall
	profile                    string
	dir, config, creds, socket string
	// home is the private empty HOME of a brokered aws (AWSToolEnv).
	home   string
	l      *net.UnixListener
	root   int
	ready  chan struct{}
	once   sync.Once
	mu     sync.Mutex
	handed int
	served sync.WaitGroup
	// out and err scan what the tool writes (Scanner): every credential
	// handed for this call is added to them before the tool gets it.
	out, err *Scanner
}

// credentialsRequest is what `jhon sandbox credentials` asks; and
// credentialsAnswer the answer: the credentials, or why there are none.
type credentialsRequest struct {
	Profile string `json:"profile"`
}

type credentialsAnswer struct {
	Credentials *Credentials `json:"credentials,omitempty"`
	Why         string       `json:"why,omitempty"`
}

// newCallListener makes call's folder, its files and its socket.
func (b *Bridge) newCallListener(call BridgeCall, profile string) (*callListener, error) {
	b.mu.Lock()
	b.nextCall++
	n := b.nextCall
	b.mu.Unlock()
	dir := filepath.Join(b.callsDir, strconv.Itoa(n))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	cl := &callListener{b: b, call: call, profile: profile, dir: dir, config: filepath.Join(dir, "config"), creds: filepath.Join(dir, "credentials"),
		socket: filepath.Join(dir, "sock"), home: filepath.Join(dir, "home"), ready: make(chan struct{})}
	fail := func(err error) (*callListener, error) {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := os.WriteFile(cl.config, []byte(BrokerConfig(b.broker.Profiles, b.jhon, cl.socket)), 0o400); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(cl.creds, nil, 0o400); err != nil {
		return fail(err)
	}
	if err := os.Mkdir(cl.home, 0o500); err != nil {
		return fail(err)
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: cl.socket, Net: "unix"})
	if err != nil {
		return fail(err)
	}
	l.SetUnlinkOnClose(false)
	cl.l = l
	go cl.serve()
	return cl, nil
}

// setRoot gives cl the call's bubblewrap: a request is answered only for a
// process it started.
func (cl *callListener) setRoot(pid int) {
	cl.once.Do(func() {
		cl.root = pid
		close(cl.ready)
	})
}

// count is how many times cl handed the credentials.
func (cl *callListener) count() int {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return cl.handed
}

// close stops cl and removes its folder.
func (cl *callListener) close() {
	cl.l.Close()
	cl.setRoot(0)
	done := make(chan struct{})
	go func() { cl.served.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	os.RemoveAll(cl.dir)
}

// serve answers each request until cl is closed.
func (cl *callListener) serve() {
	for {
		conn, err := cl.l.AcceptUnix()
		if err != nil {
			return
		}
		cl.served.Add(1)
		go func() {
			defer cl.served.Done()
			defer conn.Close()
			cl.answer(conn)
		}()
	}
}

// answer answers one request: credentials for a process of the call's own
// sandbox (the same check as a call's caller: uid, pidfd, descent from the
// call's bubblewrap, a PID namespace not the run's) asking for the call's
// own profile; nothing else, and the refusal goes to the audit and the
// run's note.
func (cl *callListener) answer(conn *net.UnixConn) {
	label := BridgeCallLabel(cl.call)
	refuse := func(why string) {
		writeMessage(conn, credentialsAnswer{Why: why})
		cl.b.mu.Lock()
		cl.b.refused = append(cl.b.refused, "a credentials request for "+label+": "+why)
		cl.b.mu.Unlock()
		cl.b.ended(BridgeEnded{Call: cl.call, Refused: "a credentials request", Profile: cl.profile})
	}
	// The request is read first, whatever the peer check says (L96): an
	// answer written and the socket closed before the caller's write would
	// meet that write with a broken pipe, and the caller would never read
	// why. Its frame is small and briefly waited for.
	conn.SetReadDeadline(time.Now().Add(credentialsRequestWait))
	var req credentialsRequest
	readErr := readMessageLimit(conn, nil, &req, credentialsRequestLimit)
	conn.SetReadDeadline(time.Time{})
	// The peer check comes before anything is fetched, as before: a caller
	// it refuses never makes the owner's CLI run.
	if why := cl.b.peerProblem(conn, cl.call.Tool, cl.ready, func() int { return cl.root }); why != "" {
		refuse(why)
		return
	}
	if readErr != nil {
		refuse("the request could not be read (" + readErr.Error() + "); fix: let the call's own tool ask, through the credential_process of its config")
		return
	}
	if req.Profile != cl.profile {
		refuse("it asked for profile " + strconv.Quote(req.Profile) + ", and this call was started for profile " + cl.profile + "; fix: name the profile with --profile on the call itself")
		return
	}
	c, err := cl.b.broker.Get(cl.profile)
	if err != nil {
		refuse(err.Error())
		return
	}
	cl.mu.Lock()
	cl.handed++
	out, errs := cl.out, cl.err
	cl.mu.Unlock()
	for _, s := range []*Scanner{out, errs} {
		if s != nil {
			s.Add(c.AccessKeyID, c.SecretAccessKey, c.SessionToken)
		}
	}
	writeMessage(conn, credentialsAnswer{Credentials: &c})
}

// askCredentials asks the call's socket on conn for profile's
// credentials: the credentials, or nil and why there are none.
// A write that fails does not end it: the listener may have answered
// already, and its answer says why (L96).
func askCredentials(conn *net.UnixConn, profile string) (*Credentials, string) {
	writeErr := writeMessage(conn, credentialsRequest{Profile: profile})
	conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	var a credentialsAnswer
	if err := readMessage(conn, nil, &a); err != nil {
		if writeErr != nil {
			err = writeErr
		}
		return nil, noAnswer(err)
	}
	if a.Credentials == nil {
		return nil, a.Why
	}
	return a.Credentials, ""
}

// CredentialsMain is `jhon sandbox credentials --socket <socket>
// <profile>`, the credential_process of a call's generated AWS config
// (BrokerConfig): it asks the call's socket for profile's credentials and
// prints them as a credential_process does, or says why there are none and
// exits 1. Outside Jhon's sandbox it asks nothing.
func CredentialsMain(args []string) int {
	if len(args) != 3 || args[0] != "--socket" {
		os.Stderr.WriteString("usage: jhon sandbox credentials --socket <socket> <profile>\n")
		return 2
	}
	socket, profile := args[1], args[2]
	none := func(why string) int {
		fmt.Fprintf(os.Stderr, "jhon sandbox: no credentials for profile %s: %s\n", profile, why)
		return 1
	}
	if !Inside() {
		return none("credentials runs only inside Jhon's sandbox, as the credential_process of a call through the bridge; fix: outside it, the AWS tools read the owner's own configuration")
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return none("the bridge of this call cannot be reached (" + err.Error() + "); fix: run the command again")
	}
	defer conn.Close()
	got, why := askCredentials(conn, profile)
	if got == nil {
		return none(why)
	}
	c := *got
	c.Version = 1
	out, err := json.Marshal(c)
	if err != nil {
		return none(err.Error())
	}
	os.Stdout.Write(append(out, '\n'))
	return 0
}

// credentialsRequestWait is how long a call's listener waits for a
// request's frame, and credentialsRequestLimit how large one may be.
const (
	credentialsRequestWait  = 2 * time.Second
	credentialsRequestLimit = 4 << 10
)

// noAnswer is what a caller that got no answer frame is told (S11): what
// happened, that the bridge hands credentials only to the call's own tool,
// and the fix that is true for each who may see it.
func noAnswer(err error) string {
	return "no answer came from this call's bridge (" + err.Error() + "): it hands credentials only to the call's own tool, through the credential_process of the config it gave that call; fix: let the aws, cdk or sam call itself ask for them; a process outside that call gets none"
}
