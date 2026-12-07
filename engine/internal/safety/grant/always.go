package grant

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// "Always" is the owner's answer that authorizes a class in a project until
// he revokes it (T274a, L222: "La clase, en este proyecto"). The project is
// the caller's (workspace.Project: a repository's main worktree, or the
// primary of a workspace a member joined), so a worktree and a member match
// and another repository does not; it is a path, so a repository re-created
// at the same path inherits it. outside-write is the exception (S6): its
// always names one folder outside the project, and covers writes below it
// from that project alone. destroy, publish and deploy are never always
// (NeverAlways), by any path: GrantAlways refuses them and Always ignores a
// record of one. A record is one file under AlwaysDir, named by the hash of
// its project, class and folder (a copy under another name grants
// nothing), read and written without following a link; Jhon's state is
// read-only inside the sandbox and kept from every agent (InGrants). Each
// grant and revocation is appended to the always history beside them, with
// ExpiresAt Forever, under ScopeAlways. The folder is a sibling of the
// grants', which no released jhon reads: an older one would read a folder
// inside grants/ as one more project's, and its history's lines as grants
// for a while.

// ScopeAlways marks a record of an always grant, in its file and in the history.
const ScopeAlways = "always"

// AlwaysRecord is an always grant's record file and history line: a
// Record, with ExpiresAt Forever, its scope (ScopeAlways), and the folder
// of an outside-write one.
type AlwaysRecord struct {
	Record
	Scope  string `json:"scope"`
	Folder string `json:"folder,omitempty"`
}

// Forever is the expiry an always grant carries until it is revoked.
const Forever = "9999-12-31T23:59:59.999Z"

// NeverAlways are the classes no one grants always: asked each time, or
// granted for a while.
var NeverAlways = []string{"destroy", "publish", "deploy"}

// AlwaysError is why cls is never granted always, saying what is offered
// instead (S11); nil for a class that admits it.
func AlwaysError(cls string) error {
	if !slices.Contains(NeverAlways, cls) {
		return nil
	}
	return fmt.Errorf("%s is never granted always (the owner's rule: destroy, publish and deploy are asked each time): answer its ask once, or grant it for a while with %s",
		cls, typed.Code("jhon grant "+typed.Word(cls)+" --for 30m", cls))
}

// AlwaysDir is where always grants live: beside the grants, in jhon's state.
func AlwaysDir() string { return filepath.Join(filepath.Dir(Dir()), ScopeAlways) }

// AlwaysHistoryFile is every always grant and revocation, one line each.
func AlwaysHistoryFile() string { return filepath.Join(AlwaysDir(), "history.jsonl") }

// AlwaysFile is the record file of the always grant of cls for project,
// and of folder for outside-write.
func AlwaysFile(proj, cls, folder string) string {
	sum := sha256.Sum256([]byte(proj + "\n" + cls + "\n" + folder))
	return filepath.Join(AlwaysDir(), hex.EncodeToString(sum[:])+".json")
}

// AlwaysFence is why the sandbox never opens folder for writing, "" when it
// may: sandbox.OpenProblem, which the cli sets as it sets workspace.Fence
// (T273b), the judgement the guards' openings and sandbox.allow_write
// already take. It holds the hard line on the home's side (S10): the paths
// the sandbox hides or keeps read-only (the credentials and framework
// folders of guard.ProtectedHome, Jhon's settings and state) and the XDG
// configuration, data and state homes, a folder in one or holding one, and
// a hidden part (where programs keep their configuration). nil, in a
// binary that links no sandbox, admits no folder.
var AlwaysFence func(folder string) string

// place is one place the hard line keeps from an always (S10): a folder
// that is it, is inside it (unless inside is admitted: the home's own
// folders) or holds it is refused.
type place struct {
	path, what string
	inside     bool
}

// places are the hard line's places: /var (but for /var/tmp, apart) and
// the system's other folders, /run and the user's runtime directory (where
// the session's sockets live), the home itself, and jhon's state. /opt,
// /srv, /mnt and /var/tmp are none: an always there is the owner's
// explicit act.
func places() []place {
	var out []place
	for _, s := range []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/dev", "/proc", "/sys", "/var", "/run"} {
		out = append(out, place{s, "a system folder", false})
	}
	for _, r := range []string{os.Getenv("XDG_RUNTIME_DIR"), fmt.Sprintf("/run/user/%d", os.Getuid())} {
		if filepath.IsAbs(r) {
			out = append(out, place{filepath.Clean(r), "the user's runtime directory", false})
		}
	}
	out = append(out, place{filepath.Clean(project.Home()), "the home folder", true},
		place{filepath.Dir(Dir()), "jhon's state", false})
	return out
}

// homesFolders hold the users' homes: one in them that is not the home is
// another user's.
var homesFolders = []string{"/home", "/Users", "/root"}

// insidePlace is why path (a folder or a write's target) is a place of the
// hard line or inside one, "" when it is in none: what an always may never
// cover, whatever folder it names (AlwaysCoversWrite).
func insidePlace(path string) string {
	home := project.Realish(project.Home())
	for _, p := range []string{filepath.Clean(path), project.Realish(path)} {
		top := strings.SplitN(strings.TrimPrefix(p, string(filepath.Separator)), string(filepath.Separator), 2)[0]
		if p == string(filepath.Separator) {
			return "it is /"
		}
		if strings.HasPrefix(top, "lib") {
			return "it is a system folder"
		}
		for _, q := range places() {
			for _, at := range []string{q.path, project.Realish(q.path)} {
				switch {
				case q.inside && p == at:
					return "it is " + q.what + " (" + q.path + ")"
				case !q.inside && project.Within(p, at) && !(q.path == "/var" && project.Within(p, "/var/tmp")):
					return "it is " + q.what + " (" + q.path + ") or inside it"
				}
			}
		}
		if slices.ContainsFunc(homesFolders, func(h string) bool { return project.Within(p, h) }) && !project.Within(p, home) && !project.Within(p, project.Home()) {
			return "it is another user's home"
		}
	}
	return ""
}

// hardLine is why folder is one no always may name (S10), "" when it may:
// a place of the hard line or inside one (insidePlace), a folder that holds
// one, or holds the users' homes, or one the sandbox's fence refuses.
func hardLine(folder string) string {
	if why := insidePlace(folder); why != "" {
		return why
	}
	for _, p := range []string{filepath.Clean(folder), project.Realish(folder)} {
		for _, q := range places() {
			for _, at := range []string{q.path, project.Realish(q.path)} {
				if project.Within(at, p) {
					return "it holds " + q.what + " (" + q.path + ")"
				}
			}
		}
		for _, h := range homesFolders {
			if project.Exists(h) && project.Within(h, p) {
				return "it holds the users' homes (" + h + ")"
			}
		}
	}
	if AlwaysFence == nil {
		return "no fence of the sandbox judges it in this program"
	}
	return AlwaysFence(folder)
}

// AlwaysFolder is the folder an outside-write always of dir would name, by
// its real path, or why none may (hardLine): a folder that exists and that
// the hard line does not cover. The error says what is offered instead.
func AlwaysFolder(dir string) (string, error) {
	return AlwaysFolderFor("", dir)
}

// AlwaysFolderFor is AlwaysFolder for project proj's always: besides the
// hard line, the project's own folders (its main worktree, its worktrees'
// folder), and a folder that holds one, take none; its writes need none.
func AlwaysFolderFor(proj, dir string) (string, error) {
	folder := project.Realish(project.Resolve("", dir))
	why := ""
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		why = "it is not a folder"
	} else {
		why = hardLine(folder)
	}
	if why == "" && proj != "" {
		for _, own := range []string{proj, proj + "-worktrees"} {
			if project.Within(folder, own) || project.Within(own, folder) {
				why = "it is the project's own folder, or holds it, whose writes need no always"
				break
			}
		}
	}
	if why != "" {
		return "", fmt.Errorf("%s takes no outside-write always: %s; answer its ask once or for this session instead", dir, why)
	}
	return folder, nil
}

// alwaysProblem is why an always grant of cls for project (and folder) is
// none: an unknown class, one of NeverAlways, outside-write without a
// folder or another class with one, or no project.
func alwaysProblem(proj, cls, folder string) error {
	switch {
	case !slices.Contains(Classes, cls):
		return fmt.Errorf("unknown class '%s'", cls)
	case AlwaysError(cls) != nil:
		return AlwaysError(cls)
	case cls == "outside-write" && folder == "":
		return errors.New("outside-write always is per folder: name it with --folder <path>")
	case cls != "outside-write" && folder != "":
		return errors.New("--folder goes with outside-write alone")
	case proj == "":
		return errors.New("an always grant names a project: " + noProjectNote)
	}
	return nil
}

// noProjectNote says which places are no project.
const noProjectNote = "a folder that is not a git repository is none"

// GrantAlways records the owner's always grant of cls for project (folder
// for outside-write: an AlwaysFolderFor the project), and appends it to
// the history. It refuses a class of NeverAlways, whoever calls it.
func GrantAlways(proj, cls, folder string) (AlwaysRecord, error) {
	if err := alwaysProblem(proj, cls, folder); err != nil {
		return AlwaysRecord{}, err
	}
	if folder != "" {
		f, err := AlwaysFolderFor(proj, folder)
		if err != nil {
			return AlwaysRecord{}, err
		}
		folder = f
	}
	rec := AlwaysRecord{Record{Class: cls, Root: proj, GrantedAt: isodate.Format(time.Now()), ExpiresAt: Forever}, ScopeAlways, folder}
	if err := alwaysDirReady(); err != nil {
		return rec, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		return rec, err
	}
	file := AlwaysFile(proj, cls, folder)
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := boundedfile.WriteNew(tmp, b.Bytes(), 0o600); err != nil {
		return rec, err
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return rec, err
	}
	return rec, appendLine(AlwaysHistoryFile(), rec)
}

// alwaysDirReady makes AlwaysDir, and refuses one that is a link or no folder.
func alwaysDirReady() error {
	if err := os.MkdirAll(filepath.Dir(AlwaysDir()), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(AlwaysDir(), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, err := os.Lstat(AlwaysDir()); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder (a link is none): no always grant is written there", AlwaysDir())
	}
	return nil
}

// RevokeAlways removes the always grant of cls for project (and folder),
// and records it in the history; an absent one is no error. A folder is
// taken by its real path, as GrantAlways recorded it.
func RevokeAlways(proj, cls, folder string) error {
	if folder != "" {
		folder = project.Realish(project.Resolve("", folder))
	}
	if err := os.Remove(AlwaysFile(proj, cls, folder)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := alwaysDirReady(); err != nil {
		return err
	}
	now := isodate.Format(time.Now())
	return appendLine(AlwaysHistoryFile(), AlwaysRecord{Record{Class: cls, Root: proj, GrantedAt: now, ExpiresAt: now}, ScopeAlways, folder})
}

// readAlways is the record at file when the guards honour it: a valid
// always grant whose file is its own (AlwaysFile of its fields), read
// without following a link, and for outside-write a folder the hard line
// and the project still admit (AlwaysFolderFor). It is the one reader of
// the store: what it refuses grants nothing and is not listed (A2).
func readAlways(file string) (AlwaysRecord, bool) {
	b, err := boundedfile.Read(file, 64<<10, boundedfile.NoFollow)
	var rec AlwaysRecord
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Scope != ScopeAlways || rec.ExpiresAt != Forever ||
		alwaysProblem(rec.Root, rec.Class, rec.Folder) != nil || AlwaysFile(rec.Root, rec.Class, rec.Folder) != file {
		return AlwaysRecord{}, false
	}
	if rec.Folder != "" {
		if f, err := AlwaysFolderFor(rec.Root, rec.Folder); err != nil || f != rec.Folder {
			return AlwaysRecord{}, false
		}
	}
	return rec, true
}

// Always is whether the owner's always grant of cls covers project; never
// for outside-write, whose always is per folder (AlwaysCoversWrite), nor a
// class of NeverAlways.
func Always(proj, cls string) bool {
	if proj == "" || cls == "outside-write" {
		return false
	}
	_, ok := readAlways(AlwaysFile(proj, cls, ""))
	return ok
}

// AlwaysCoversWrite is the folder of the owner's outside-write always for
// project that holds abs by its real path (a link out of the folder lends
// nothing), the folder itself or one above it; "" for none. The target is
// judged too, apart from the folder: one in a place of the hard line
// (insidePlace) is never covered. A hidden folder below a granted one is
// not such a place: the owner's always names the folder and what is in it.
func AlwaysCoversWrite(proj, abs string) string {
	if proj == "" || abs == "" {
		return ""
	}
	real := project.Realish(abs)
	if insidePlace(real) != "" {
		return ""
	}
	for d := real; d != filepath.Dir(d); d = filepath.Dir(d) {
		if rec, ok := readAlways(AlwaysFile(proj, "outside-write", d)); ok && rec.Folder == d {
			return d
		}
	}
	return ""
}

// AlwaysRecords are every always grant the guards honour (readAlways), by
// project, class and folder.
func AlwaysRecords() []AlwaysRecord {
	out := []AlwaysRecord{}
	entries, _ := os.ReadDir(AlwaysDir())
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if rec, ok := readAlways(filepath.Join(AlwaysDir(), e.Name())); ok {
			out = append(out, rec)
		}
	}
	slices.SortFunc(out, func(a, b AlwaysRecord) int {
		return strings.Compare(a.Root+"\n"+a.Class+"\n"+a.Folder, b.Root+"\n"+b.Class+"\n"+b.Folder)
	})
	return out
}

// alwaysHistory is the always history's lines, each revocation applied.
func alwaysHistory() []AlwaysRecord { return historyOf(AlwaysHistoryFile()) }

// byGrantedAt orders history records as they were granted, stably.
func byGrantedAt(recs []AlwaysRecord) []AlwaysRecord {
	slices.SortStableFunc(recs, func(a, b AlwaysRecord) int { return cmp.Compare(a.GrantedAt, b.GrantedAt) })
	return recs
}
