package audit

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// Call is one tool call of a recent session as the guards were given it
// (T345): its runtime (pi or claude-code), tool, input as JSON, and working
// folder; Agent and AgentType name a sub-agent's call ("" on the main
// thread), Launch is its launch prompt; Transcript and Session are the
// session's main transcript and id.
type Call struct {
	Runtime, Tool, Input, Cwd string
	Agent, AgentType, Launch  string
	Transcript, Session       string
}

// RecentCalls are the distinct tool calls keep takes of the sessions under
// home modified since since (Claude Code's ~/.claude/projects, Jhon's pi
// sessions under ~/.pi/jhon/sessions): newest session first, a session's
// last call first, at most max. A session that cannot be read is skipped;
// the reading ends with ctx.
func RecentCalls(ctx context.Context, home string, since time.Time, max int, keep func(Call) bool) []Call {
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, glob := range []string{filepath.Join(home, ".claude", "projects", "*", "*.jsonl"), filepath.Join(home, ".pi", "jhon", "sessions", "*", "*.jsonl")} {
		paths, _ := filepath.Glob(glob)
		for _, p := range paths {
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && !st.ModTime().Before(since) {
				files = append(files, file{p, st.ModTime()})
			}
		}
	}
	slices.SortStableFunc(files, func(a, b file) int { return b.mod.Compare(a.mod) })
	seen := map[Call]bool{}
	var out []Call
	for _, f := range files {
		if ctx.Err() != nil {
			return out
		}
		if !plainSession(f.path) {
			continue
		}
		// A read the checks cannot bound (a file swapped meanwhile) still
		// ends with ctx; it is left behind.
		read := make(chan []Call, 1)
		go func() { read <- readSession(f.path) }()
		var calls []Call
		select {
		case calls = <-read:
		case <-ctx.Done():
			return out
		}
		for _, c := range calls {
			if len(out) >= max || ctx.Err() != nil {
				return out
			}
			if key := (Call{Runtime: c.Runtime, Tool: c.Tool, Input: c.Input, Cwd: c.Cwd, AgentType: c.AgentType, Agent: map[bool]string{true: "sub"}[c.Agent != ""]}); !seen[key] && keep(c) {
				seen[key] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// maxSessionFile is the largest session file read (F1, L429).
const maxSessionFile = 64 << 20

// plainFile is whether p is a regular file, not a link, of at most
// maxSessionFile bytes.
func plainFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Size() <= maxSessionFile
}

// plainSession is whether every file the readers open for the session at
// path is a plain file: the transcript, and each entry of its subagents/
// (the sub-agents' transcripts and meta files) and tool-results/ folders.
// A FIFO, a device, a link or a file over the cap skips the session whole.
func plainSession(path string) bool {
	if !plainFile(path) {
		return false
	}
	base := strings.TrimSuffix(path, ".jsonl")
	if fi, err := os.Lstat(base); err == nil && !fi.IsDir() {
		return false
	}
	for _, sub := range []string{"subagents", "tool-results"} {
		dir := filepath.Join(base, sub)
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		es, rerr := os.ReadDir(dir)
		if err != nil || !fi.IsDir() || rerr != nil {
			return false
		}
		for _, e := range es {
			if !plainFile(filepath.Join(dir, e.Name())) {
				return false
			}
		}
	}
	return true
}

// readSession reads a session's calls (a variable for the tests).
var readSession = sessionCalls

// sessionCalls are the tool calls of the session at path, its last first;
// none when it cannot be read.
func sessionCalls(path string) (out []Call) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	s, _ := LoadSession(path)
	if s == nil || s.Main == nil {
		return nil
	}
	add := func(t *Transcript, launch string, sub bool) {
		for _, e := range t.Entries {
			for _, u := range e.ToolUses {
				c := Call{Runtime: s.Runtime, Tool: u.Name, Input: jscompat.StringifyValueCompact(u.Input), Cwd: e.Cwd, Transcript: path, Session: s.SessionID}
				if sub {
					c.Agent, c.AgentType, c.Launch = t.Agent, t.AgentType, launch
				}
				out = append(out, c)
			}
		}
	}
	add(s.Main, "", false)
	for _, a := range s.Subagents {
		add(&a.Transcript, a.LaunchPrompt, true)
	}
	slices.Reverse(out)
	return out
}
