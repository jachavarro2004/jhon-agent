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
func brokerCallsRoot(in Input) string { return filepath.Join(in.RuntimeDir, "jhon-bridge-calls") }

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
	b.mu.Lock()
	b.broker, b.jhon, b.callsDir = br, jhon, dir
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
	l                          *net.UnixListener
	root                       int
	ready                      chan struct{}
	once                       sync.Once
	mu                         sync.Mutex
	handed                     int
	served                     sync.WaitGroup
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
		socket: filepath.Join(dir, "sock"), ready: make(chan struct{})}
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
	if why := cl.b.peerProblem(conn, cl.call.Tool, cl.ready, func() int { return cl.root }); why != "" {
		refuse(why)
		return
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var req credentialsRequest
	if err := readMessage(conn, nil, &req); err != nil {
		refuse("the request could not be read (" + err.Error() + "); fix: run the command again")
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
	cl.mu.Unlock()
	writeMessage(conn, credentialsAnswer{Credentials: &c})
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
	if err := writeMessage(conn, credentialsRequest{Profile: profile}); err != nil {
		return none("the request could not be sent (" + err.Error() + "); fix: run the command again")
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	var a credentialsAnswer
	if err := readMessage(conn, nil, &a); err != nil {
		return none("the bridge's answer could not be read (" + err.Error() + "); fix: run the command again")
	}
	if a.Credentials == nil {
		return none(a.Why)
	}
	c := *a.Credentials
	c.Version = 1
	out, err := json.Marshal(c)
	if err != nil {
		return none(err.Error())
	}
	os.Stdout.Write(append(out, '\n'))
	return 0
}
