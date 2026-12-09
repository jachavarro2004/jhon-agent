package discover

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// Runnable are the paths of r's projects a full run has something to run
// for, or that may hold tests with no certain command (T316): a test
// command (discovered, or test_command_override), a code check, or
// testability unknown. None is "no project with tests": a full run there
// runs nothing, and an unknown project is never counted as having none.
func Runnable(r ResolvedProjects) []string {
	out := []string{}
	for _, p := range r.Projects {
		if p.Testability == Testable() && p.Command != nil || len(p.Checks) > 0 || p.Testability == Unknown() {
			out = append(out, p.Path)
		}
	}
	return out
}

// Exempts are the paths of r's projects that are structurally_exempt.
func Exempts(r ResolvedProjects) []string {
	out := []string{}
	for _, p := range r.Projects {
		if p.Testability == Exempt() {
			out = append(out, p.Path)
		}
	}
	return out
}

// namesRead are the file names discovery reads, or whose being there it
// checks, in any project folder: the markers, the workspace and lock files,
// the pytest and ruff configurations (T316). The layout's own paths
// (layoutPaths) count at the root only. A link of a commit's tree with one
// of these names is never written, and the tree is not read
// (ProjectsAtCommit). A test holds every file name discovery's sources
// spell to this list.
var namesRead = func() []string {
	names := []string{"pnpm-workspace.yaml", "nx.json", "uv.lock", "poetry.lock", "ruff.toml", ".ruff.toml"}
	for _, m := range Markers {
		names = append(names, m.File)
	}
	for _, c := range pytestConfigured {
		names = append(names, c.file)
	}
	return names
}()

// layoutPaths are the paths, from the root, discovery reads or checks of a
// layout (its folder, its config, its changes folder): nowhere else.
var layoutPaths = func() []string {
	var out []string
	for _, l := range layout.Layouts {
		out = append(out, l.Dir(), l.Config(), l.ChangesDir())
	}
	return out
}()

// linkSeen is, for a link at p in the root's tree, the name that lets
// discovery see it, so its presence could change what discovery
// concludes; ok is false for a link discovery never sees: one under a
// folder discovery never enters (its own skip list, excluded), and one
// whose name and folders are none it reads, counts or walks by name.
func linkSeen(p string) (name string, ok bool) {
	segs := strings.Split(p, "/")
	if slices.ContainsFunc(segs[:len(segs)-1], SkipDir) {
		return "", false
	}
	if slices.Contains(layoutPaths, p) {
		return p, true
	}
	for _, seg := range segs {
		if countedByName(seg) {
			return seg, true
		}
	}
	return "", false
}

// countedByName is whether discovery reads or counts an entry named name:
// one of namesRead, or a test or source file or folder of a stack by its
// convention (testability_test_conventions, testability_stack_sources).
func countedByName(name string) bool {
	if slices.Contains(namesRead, name) {
		return true
	}
	v := vocab()
	for _, m := range []map[string][]pattern{v.conventions, v.sources} {
		for _, ps := range m {
			for _, dir := range []bool{false, true} {
				if _, ok := find(ps, dir, name); ok {
					return true
				}
			}
		}
	}
	return false
}

// LinkError is a commit's tree left unread because of a link (Path): one
// discovery could see, so its presence could change what it concludes. It
// fails the same way at every read, until the link goes.
type LinkError struct {
	Path string
	msg  string
}

func (e *LinkError) Error() string { return e.msg }

// commitPrefix names the temporary folders ProjectsAtCommit writes.
const commitPrefix = "jhon-commit-"

// staleAfter is how old a folder of commitPrefix is when it is a killed
// run's: a run writes and reads one within its git reads' deadline.
const staleAfter = 10 * time.Minute

// writerBound is how long a signal's handler waits for the writer to stop
// between two entries; removeBound, how long it goes on removing the copy
// until it is gone; past both it gives the signal its course.
const (
	writerBound = 5 * time.Second
	removeBound = 5 * time.Second
)

// copyWriter is what writeTree and a signal's handler share (T316, the
// third look's B1): the writer holds the turn while it writes one entry
// and stops at the next once stop is set, so the copy is removed with no
// entry written after.
type copyWriter struct {
	turn chan struct{}
	stop atomic.Bool
}

func newCopyWriter() *copyWriter { return &copyWriter{turn: make(chan struct{}, 1)} }

// begin takes the turn to write one entry; false once a signal stopped the
// writing.
func (w *copyWriter) begin() bool {
	w.turn <- struct{}{}
	if w.stop.Load() {
		<-w.turn
		return false
	}
	return true
}

func (w *copyWriter) end() { <-w.turn }

// errStopped is the writing a signal stopped.
var errStopped = errors.New("a signal stopped its copy")

// afterWrite, when set (tests), is called with the folder once the tree is
// written and before it is discovered; onEntry, when set (tests), after
// writeTree wrote the entry of index i.
var (
	afterWrite func(dir string)
	onEntry    func(i int)
)

// subtreeRead is the object `git rev-parse --verify --quiet <spec>` names
// in top, and how git answered: 0 found, 1 git's plain answer that there is
// none (it said nothing on stderr), -1 anything else (git did not run, or
// said why it failed). A variable so a test gives git's answers.
var subtreeRead = func(top, spec string) (string, int) {
	out, err := project.ReadGitCmd(top, "rev-parse", "--verify", "--quiet", spec).Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return strings.TrimSpace(string(out)), 0
	case errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0:
		return "", 1
	}
	return "", -1
}

// ProjectsAtCommit is ProjectsFor of root as commit holds it (T316): the
// files of root's folder in that commit are read from the real repository
// with the git reads every Jhon read uses (ls-tree, cat-file: no attribute,
// filter or hook of the repository runs), written into a private temporary
// folder, and discovered there with the LDD config the commit holds; no
// program at all is started for, in or under that folder (discover with no
// VCS state: git would take a tree holding HEAD, refs/ and a config as a
// repository and run what its config names). The tree reads as a checkout
// of the commit would, without submodule contents, or it is unread: every
// folder is made, the parent folders of a link or a submodule too; a
// submodule is an empty folder of its name, as a checkout makes it; a link
// is never written nor followed, and one where its presence could change
// what discovery concludes makes the tree unread (LinkError): its name or
// a folder above it is one discovery reads, counts or walks by name, or it
// is a layout's own path (linkSeen; one under a folder discovery never
// enters is never seen), or the tree declares workspace members (a
// member's path could go through any link). A folder gone, or another, when
// discovery ends (removed by a signal's handler or a second read's
// removeStale) is unread, never "no project". Each file is at most boundedfile.FileLimit (a
// larger one is written at its size, which discovery's bounded read
// refuses as it refuses the real one), all of them at most
// boundedfile.CommitTreeLimit. The folder is removed when the read ends,
// and on SIGINT, SIGTERM or SIGHUP before the signal takes its course,
// once the writer stopped (removeOnSignal; but for a signal the process
// ignored from its start, which is left ignored);
// one a killed run left is removed by the next read, after staleAfter, when
// it is this user's. No
// project when git answers that root's folder is not in the commit
// (subtreeRead's code 1); a folder git could not read is a tree not read.
// The error says why the tree was not read: a commit, a folder, a listing
// or an object git cannot give, a path no checkout writes, a link as above,
// a tree over the limit.
func ProjectsAtCommit(root, commit string) (ResolvedProjects, error) {
	top := vcs.GitTopLevel(root)
	if top == "" {
		return ResolvedProjects{}, errors.New("not a git repository")
	}
	if _, ok := project.ReadGit(top, "rev-parse", "--verify", "--quiet", commit+"^{commit}"); !ok {
		return ResolvedProjects{}, fmt.Errorf("%s is not a commit of this repository", commit)
	}
	out, err := project.ReadGitCmd(root, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return ResolvedProjects{}, errors.New("git cannot say where the project's folder is in the repository")
	}
	prefix := strings.TrimSuffix(string(out), "\n")
	short := commit[:min(12, len(commit))]
	tree, code := subtreeRead(top, commit+":"+prefix)
	switch code {
	case 0:
	case 1:
		return ResolvedProjects{Projects: []ResolvedProject{}, Notes: []string{}}, nil
	default:
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: git could not read the folder %q in it", short, prefix)
	}
	entries, err := listTree(top, tree)
	if err != nil {
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: %w", short, err)
	}
	removeStale()
	dir, err := os.MkdirTemp("", commitPrefix)
	if err != nil {
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: its copy could not be written (%v)", short, err)
	}
	w := newCopyWriter()
	defer removeOnSignal(dir, w)()
	link, err := writeTree(top, entries, dir, w)
	if err == nil && link != "" && len(declaredPatterns(dir)) > 0 {
		err = &LinkError{link, "it declares workspace members and holds links, which a member's path could go through: a link is never followed"}
	}
	var pathErr *fs.PathError
	switch {
	case err == nil:
	case errors.As(err, &pathErr) || errors.Is(err, errStopped):
		// What the OS said of the copy, in Jhon's words first (A3).
		if _, gone := os.Lstat(dir); gone != nil || errors.Is(err, errStopped) {
			return ResolvedProjects{}, fmt.Errorf("the tree of %s: its copy went away while it was read (%v)", short, err)
		}
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: its copy could not be written (%v)", short, err)
	default:
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: %w", short, err)
	}
	written, err := os.Lstat(dir)
	if err != nil {
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: its copy went away while it was read (%v)", short, err)
	}
	if afterWrite != nil {
		afterWrite(dir)
	}
	config, err := ConfigFor(dir)
	if err != nil {
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: its LDD config: %w", short, err)
	}
	r := ResolveProjects(discover(dir, false), config)
	if now, err := os.Lstat(dir); err != nil || !os.SameFile(written, now) {
		return ResolvedProjects{}, fmt.Errorf("the tree of %s: its copy went away while it was read", short)
	}
	return r, nil
}

// removeOnSignal removes dir on SIGINT, SIGTERM or SIGHUP, then gives the
// signal its course (its default, or the caller's own handler): it stops w
// first and waits, up to writerBound, for the entry being written, then
// removes dir until it is gone, up to removeBound (T316, the third look's
// B1: a removal racing the writer left a partial copy). A signal the
// process ignores (a background job's SIGINT) is left ignored, as handling
// it would end the run it was not to end. The function it returns stops
// that and removes dir.
func removeOnSignal(dir string, w *copyWriter) func() {
	sigs := make(chan os.Signal, 1)
	done := make(chan struct{})
	ended := make(chan struct{})
	var handled []os.Signal
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			handled = append(handled, s)
		}
	}
	if len(handled) > 0 {
		signal.Notify(sigs, handled...)
	}
	go func() {
		defer close(ended)
		select {
		case s := <-sigs:
			w.stop.Store(true)
			idle := false
			select {
			case w.turn <- struct{}{}:
				idle = true
			case <-time.After(writerBound):
			}
			removeGone(dir, removeBound)
			if idle {
				<-w.turn
			}
			signal.Stop(sigs)
			if p, err := os.FindProcess(os.Getpid()); err == nil {
				_ = p.Signal(s)
			}
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-ended
		signal.Stop(sigs)
		os.RemoveAll(dir)
	}
}

// removeGone removes dir until it is gone, within bound.
func removeGone(dir string, bound time.Duration) {
	end := time.Now().Add(bound)
	for {
		os.RemoveAll(dir)
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) || time.Now().After(end) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// owned is whether a folder is this user's (ownedByMe; tests replace it).
var owned = ownedByMe

// removeStale removes the folders of commitPrefix in the temporary folder
// older than staleAfter: a killed run's (each a folder of this user's,
// never a link).
func removeStale() {
	tmp := os.TempDir()
	es, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range es {
		if !strings.HasPrefix(e.Name(), commitPrefix) {
			continue
		}
		p := filepath.Join(tmp, e.Name())
		if st, err := os.Lstat(p); err == nil && st.IsDir() && owned(st) && time.Since(st.ModTime()) > staleAfter {
			os.RemoveAll(p)
		}
	}
}

// treeEntry is one entry of `git ls-tree -r -l -z`.
type treeEntry struct {
	mode, kind, oid, path string
	size                  int64
}

// writeTree writes entries' files (blobs of top's repository) under dir,
// confined to it (os.Root), as a checkout writes them but for links and
// submodule contents: every folder (a link's or a submodule's parents
// too), files with their contents, a submodule as an empty folder of its
// name; no link. links is the tree's first link, "" with none; the error is a
// link whose name, or a folder above it, discovery reads, counts or walks
// by name (countedByName).
func writeTree(top string, entries []treeEntry, dir string, w *copyWriter) (links string, err error) {
	var want []string
	var total int64
	seen := map[string]bool{}
	for _, e := range entries {
		if e.kind == "blob" && e.mode == "120000" {
			segs := strings.Split(e.path, "/")
			if links == "" && !slices.ContainsFunc(segs[:len(segs)-1], SkipDir) {
				links = e.path
			}
			if name, seen := linkSeen(e.path); seen {
				return links, &LinkError{e.path, fmt.Sprintf("it holds %q as a link, under %q, a name discovery reads, counts or walks: a link is never followed", e.path, name)}
			}
			continue
		}
		if e.kind == "blob" && e.size <= boundedfile.FileLimit && !seen[e.oid] {
			seen[e.oid] = true
			want = append(want, e.oid)
			total += e.size
		}
	}
	if total > boundedfile.CommitTreeLimit {
		return links, fmt.Errorf("its files hold more than %d MiB", boundedfile.CommitTreeLimit>>20)
	}
	contents, err := readBlobs(top, want)
	if err != nil {
		return links, err
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		return links, err
	}
	defer rt.Close()
	for i, e := range entries {
		if onEntry != nil && i > 0 {
			onEntry(i - 1)
		}
		if !w.begin() {
			return links, errStopped
		}
		err := writeEntry(rt, e, contents)
		w.end()
		if err != nil {
			return links, err
		}
	}
	return links, nil
}

// writeEntry writes one entry of a commit's tree under rt, as writeTree
// says: its folders, its file and contents, a submodule's empty folder; a
// link nothing.
func writeEntry(rt *os.Root, e treeEntry, contents map[string][]byte) error {
	if e.kind != "blob" && e.kind != "commit" {
		return fmt.Errorf("%q is a %s, which no checkout writes", e.path, e.kind)
	}
	if d := path.Dir(e.path); d != "." {
		if err := rt.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	switch {
	case e.kind == "commit":
		// A submodule: an empty folder of its name, as a checkout makes it.
		return rt.MkdirAll(e.path, 0o755)
	case e.mode == "120000":
		return nil
	}
	f, err := rt.OpenFile(e.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if e.size > boundedfile.FileLimit {
		// Its size alone: discovery refuses to read it, as the real one.
		err = f.Truncate(e.size)
	} else {
		_, err = f.Write(contents[e.oid])
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// listTree is `git ls-tree -r -l -z` of tree in top, each path checked as
// one a checkout writes: relative, with no empty, `.`, `..` or `.git`
// segment.
func listTree(top, tree string) ([]treeEntry, error) {
	out, err := project.ReadGitCmd(top, "ls-tree", "-r", "-l", "-z", "--full-tree", tree).Output()
	if err != nil {
		return nil, errors.New("git cannot list it")
	}
	var entries []treeEntry
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			return nil, errors.New("git listed it in a form Jhon does not read")
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
				return nil, fmt.Errorf("it holds the path %q, which no checkout writes", p)
			}
		}
		e := treeEntry{mode: f[0], kind: f[1], oid: f[2], path: p}
		if f[3] != "-" {
			n, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil || n < 0 {
				return nil, errors.New("git listed it in a form Jhon does not read")
			}
			e.size = n
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// readBlobs are the contents of the blobs oids names, by `git cat-file
// --batch` in top.
func readBlobs(top string, oids []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(oids) == 0 {
		return out, nil
	}
	cmd := project.ReadGitCmd(top, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.New("git cannot read its files")
	}
	r := bufio.NewReader(pipe)
	readErr := func() error {
		for range oids {
			header, err := r.ReadString('\n')
			if err != nil {
				return err
			}
			f := strings.Fields(header)
			if len(f) != 3 || f[1] != "blob" {
				return errors.New("an object is missing")
			}
			n, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil || n < 0 || n > boundedfile.FileLimit {
				return errors.New("an object has an unexpected size")
			}
			b := make([]byte, n+1)
			if _, err := io.ReadFull(r, b); err != nil || b[n] != '\n' {
				return errors.New("an object was cut short")
			}
			out[f[0]] = b[:n]
		}
		return nil
	}()
	_, _ = io.Copy(io.Discard, r)
	if err := cmd.Wait(); err != nil || readErr != nil {
		return nil, errors.New("git cannot read its files")
	}
	return out, nil
}
