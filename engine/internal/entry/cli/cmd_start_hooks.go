package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// The launch check (T266, odd/tasks/v0-1-release.md, the owner's decision
// in L1742; T265 folded in). A sandboxed command can write a file that an
// agent runtime runs outside the sandbox later: a hook in a sibling
// worktree's .claude/settings.local.json, a pi extension in another
// project inside sandbox.allow_write, a `.mcp.json` where there was none.
// Mounts cannot close that without costing ordinary work, so `jhon start`
// checks before it launches: what runs outside the sandbox in each root
// the runtime reads (the working folder and its repository's top) is
// compared with what the owner last approved for that root, a record under
// jhon's state folder (<state>/jhon/hook-approvals/<sha256 of the
// root>.json), which the sandbox keeps read-only and the guards keep from
// every agent (grant.InGrants). When it differs the start shows what
// changed and asks; with no terminal to ask on it starts nothing and names
// `--approve-hooks`.
//
// Only what runs counts, so the question stays rare (the owner's 30 days:
// 10 commits touched .claude/ in one project, every one of them rules,
// skills' prose or an agent's prose, none a hook, a server or a setting
// that names a command):
//   - .claude/settings.json and settings.local.json without the keys that
//     run nothing and that Claude Code itself writes in ordinary work
//     (inertClaudeKeys: permissions, the .mcp.json servers enabled);
//   - .claude/hooks/**, .pi/extensions/** and .pi/skills/**, every file;
//   - .claude/skills, agents and commands: only a markdown file's
//     frontmatter hooks and mcpServers, read as YAML, and its lines that
//     run a command (!`…`);
//   - .mcp.json, .pi/mcp.json and .pi/settings.json, all of them;
//   - a file (a folder too, for pi's extensions, skills and packages) that
//     one of those settings names, read as the shell reads a command
//     (`"$CLAUDE_PROJECT_DIR"/tools/guard.sh`), inside the root or, when
//     the owner can write it, anywhere.
//
// A root never approved records without asking only when nothing runs
// there (L1768: a commit is no approval, as a sandboxed command can
// commit), or when every file that runs there equals what an approved
// sibling worktree of the same repository has on record (siblingShared,
// L1782); anything else asks once, "(first start here)", showing only the
// files no approved sibling shares. `jhon sync`,
// from the owner's terminal, seeds the roots he never started in
// (seedHooks).

// approveHooksFlag approves what changed without asking, then starts.
const approveHooksFlag = "--approve-hooks"

// inertClaudeKeys are the top-level keys of Claude Code's settings that
// run nothing outside the sandbox: permissions (the guards and the sandbox
// still judge every call), the model and output style, and the switches of
// the .mcp.json servers, whose commands the check compares itself. Claude
// Code writes several of them into settings.local.json in ordinary work.
var inertClaudeKeys = []string{"$schema", "permissions", "enabledMcpjsonServers", "disabledMcpjsonServers",
	"enableAllProjectMcpServers", "model", "outputStyle", "includeCoAuthoredBy", "cleanupPeriodDays",
	"spinnerTipsEnabled", "alwaysThinkingEnabled"}

// A hookFile is one counted file of a root: its path from the root (an
// absolute path outside it), the sha256 of what runs in it, and the lines
// the question shows (secrets hidden).
type hookFile struct {
	Path  string   `json:"path"`
	Sum   string   `json:"sha256"`
	Shown []string `json:"shown"`
	// unmasked is a file whose Shown lines are still as read: a start whose
	// files equal the record never shows them, so masked only when shown or
	// recorded (masked).
	unmasked bool
}

// A hookRecord is what the owner approved for a root.
type hookRecord struct {
	Root string `json:"root"`
	// Common is the root's git common dir when it was approved, as
	// project.ReadRepo proved it from the disk: what makes another root a
	// worktree of the same repository (siblingShared).
	Common     string     `json:"common,omitempty"`
	ApprovedAt string     `json:"approved_at"`
	Files      []hookFile `json:"files"`
}

// hookLimits bound what one root's check reads, so a start stays cheap
// whatever a sandboxed command plants: a file's bytes, the bytes of every
// file read together, and the files counted one by one. A file past a byte
// limit is compared by its size, times and inode (the kernel sets its
// ctime, which no user can set back); the files past the count limit are
// folded into one entry, compared the same way.
const (
	hookFileMax  = 1 << 20
	hookTotalMax = 16 << 20
	hookFilesMax = 1000
	shownMax     = 40
)

// pastLimit is the entry the files past hookFilesMax fold into.
var pastLimit = fmt.Sprintf("(files past the first %d)", hookFilesMax)

// hooksApproved is the launch check for runtime (named as the question
// names it), whose own start command is cmd: whether the start may go on,
// and its exit code when not.
func hooksApproved(runtime, cmd string, approve bool) (int, bool) {
	type pending struct {
		root  string
		rec   *hookRecord
		files []hookFile
		// shared are the files of a first-seen root that an approved
		// sibling worktree has on record, which the question leaves out.
		shared []hookFile
	}
	var asks []pending
	var silent []hookRecord
	for _, root := range hookRoots() {
		files := hookSignature(root)
		rec, _ := readHookRecord(root)
		switch {
		case rec != nil && sameHooks(rec.Files, files):
		case rec != nil:
			asks = append(asks, pending{root, rec, masked(files), nil})
		default:
			shared := siblingShared(root, files)
			if len(shared) == len(files) {
				silent = append(silent, newHookRecord(root, masked(files)))
			} else {
				asks = append(asks, pending{root, nil, masked(files), shared})
			}
		}
	}
	for _, r := range silent {
		_ = writeHookRecord(r)
	}
	if len(asks) == 0 {
		return 0, true
	}
	o := out()
	var b strings.Builder
	b.WriteString(o.R + "jhon:" + o.Z + " what runs outside the sandbox here changed since you last approved it:\n")
	for _, p := range asks {
		var before []hookFile
		if p.rec != nil {
			before = p.rec.Files
			fmt.Fprintf(&b, "  %s\n", typed.Shown(p.root))
		} else {
			before = p.shared
			fmt.Fprintf(&b, "  %s (first start here)\n", typed.Shown(p.root))
		}
		// What a project's settings run, in words (T317).
		b.WriteString(typed.Prose(hookChanges(before, p.files)))
	}
	fmt.Fprint(o.E, b.String())
	approveAll := func() (int, bool) {
		for _, p := range asks {
			if err := writeHookRecord(newHookRecord(p.root, p.files)); err != nil {
				fmt.Fprintf(o.E, "%sjhon:%s %s not started: the approval cannot be recorded: %v\n", o.R, o.Z, runtime, err)
				return 1, false
			}
		}
		return 0, true
	}
	switch {
	case approve:
		code, ok := approveAll()
		if ok {
			fmt.Fprintf(o.E, "%sjhon:%s approved with %s\n", o.R, o.Z, approveHooksFlag)
		}
		return code, ok
	case !isTerminal(os.Stdin) || sandbox.Inside():
		fmt.Fprintf(o.E, "%sjhon:%s %s not started: no terminal to ask on; to approve these and start, run `%s %s`\n", o.R, o.Z, runtime, cmd, approveHooksFlag)
		return 1, false
	}
	fmt.Fprintf(o.E, "%sjhon:%s approve these and start %s? [y/N] ", o.R, o.Z, runtime)
	if !yes(readAnswer(os.Stdin)) {
		fmt.Fprintf(o.E, "%sjhon:%s %s not started; nothing was approved\n", o.R, o.Z, runtime)
		return 1, false
	}
	return approveAll()
}

// yes is whether an answer is y or yes.
func yes(answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// readAnswer is one line of f, read a byte at a time so nothing after it
// is taken from the runtime that starts next.
func readAnswer(f *os.File) string {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := f.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			line = append(line, b[0])
		}
		if err != nil || len(line) > 64 {
			break
		}
	}
	return string(line)
}

// hookRoots are the roots the runtime reads: the working folder and the
// top of its repository, each once. The home is none: its .claude is the
// owner's own settings, which no project names (project.ReadRepo).
func hookRoots() []string {
	here := project.Realish(cwd())
	var roots []string
	if here != project.Realish(project.Home()) {
		roots = append(roots, here)
	}
	if top := project.ReadRepo(here).Top; top != "" && top != here {
		roots = append(roots, top)
	}
	return roots
}

// hookRecordDir is where the approvals live: jhon's state folder, which
// the sandbox keeps read-only.
func hookRecordDir() string { return filepath.Join(filepath.Dir(grant.Dir()), "hook-approvals") }

func hookRecordPath(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(hookRecordDir(), hex.EncodeToString(sum[:])+".json")
}

func readHookRecord(root string) (*hookRecord, error) {
	b, err := os.ReadFile(hookRecordPath(root))
	if err != nil {
		return nil, err
	}
	var r hookRecord
	if err := json.Unmarshal(b, &r); err != nil || r.Root != root {
		return nil, errors.New("not a record of this root")
	}
	return &r, nil
}

func newHookRecord(root string, files []hookFile) hookRecord {
	r := hookRecord{Root: root, Common: project.ReadRepo(root).Common, ApprovedAt: isodate.Format(time.Now()), Files: files}
	if r.Files == nil {
		r.Files = []hookFile{}
	}
	return r
}

// siblingShared are the files of a root never approved that equal, by
// path and content, a file an approved sibling worktree has on record: a
// record of another root whose common dir, proven when the owner approved
// it, is the one project.ReadRepo proves for root now (no git program
// runs). The records live in jhon's state folder, which the sandbox mounts
// read-only, so a sandboxed command can plant no sibling; and a root that
// only claims the repository gains nothing the owner did not approve. The
// owner makes a worktree per task (L1782): one equal to an approved
// sibling starts with no question.
func siblingShared(root string, files []hookFile) []hookFile {
	common := project.ReadRepo(root).Common
	if common == "" || len(files) == 0 {
		return nil
	}
	type key struct{ path, sum string }
	approved := map[key]bool{}
	entries, _ := os.ReadDir(hookRecordDir())
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		file := filepath.Join(hookRecordDir(), e.Name())
		b, err := os.ReadFile(file)
		var r hookRecord
		if err != nil || json.Unmarshal(b, &r) != nil || r.Root == root || r.Common != common || hookRecordPath(r.Root) != file {
			continue
		}
		for _, f := range r.Files {
			approved[key{f.Path, f.Sum}] = true
		}
	}
	var shared []hookFile
	for _, f := range files {
		if approved[key{f.Path, f.Sum}] {
			shared = append(shared, f)
		}
	}
	return shared
}

// writeHookRecord replaces root's record, written beside it and renamed.
func writeHookRecord(r hookRecord) error {
	dir := hookRecordDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".record-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(b, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), hookRecordPath(r.Root)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// sameHooks is whether a and b count the same files with the same sums.
func sameHooks(a, b []hookFile) bool {
	return slices.EqualFunc(a, b, func(x, y hookFile) bool { return x.Path == y.Path && x.Sum == y.Sum })
}

// hookSignature is what runs outside the sandbox in root, its files sorted
// by path.
func hookSignature(root string) []hookFile {
	s := &signer{root: root, home: project.Home(), seen: map[string]bool{}, past: sha256.New()}
	for _, name := range []string{".claude/settings.json", ".claude/settings.local.json"} {
		s.json(name, inertClaudeKeys, root, nil)
	}
	for _, name := range []string{".mcp.json", ".pi/mcp.json"} {
		s.json(name, nil, root, nil)
	}
	// pi resolves a project setting's resources from .pi; its prompts and
	// themes run nothing.
	s.json(".pi/settings.json", nil, filepath.Join(root, ".pi"), piResource)
	for _, dir := range []string{".claude/hooks", ".pi/extensions", ".pi/skills"} {
		s.tree(dir, func(string) bool { return true }, s.whole)
	}
	for _, dir := range []string{".claude/skills", ".claude/agents", ".claude/commands"} {
		s.tree(dir, func(p string) bool { return strings.HasSuffix(p, ".md") }, s.markdown)
	}
	for _, r := range s.refs {
		if r.dir {
			s.tree(r.name, func(string) bool { return true }, s.whole)
		} else {
			s.count(r.name, nil, s.whole)
		}
	}
	if s.pastN > 0 {
		s.files = append(s.files, hookFile{Path: pastLimit, Sum: hex.EncodeToString(s.past.Sum(nil)),
			Shown: []string{fmt.Sprintf("%d more files, not read: compared by name, size, times and inode", s.pastN)}})
	}
	sort.Slice(s.files, func(i, j int) bool { return s.files[i].Path < s.files[j].Path })
	return s.files
}
