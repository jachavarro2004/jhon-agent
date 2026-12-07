package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
)

// formatTimeout bounds one formatter run.
const formatTimeout = 20 * time.Second

// FormatEdit is the PostToolUse hook on a writer's edits (docket AY B2): it
// rewrites the edited file with its project's own formatter
// (discover.FormatterFor), so style is never the agent's call. It never
// fails the edit: a file no project formats, a formatter that is missing or
// refuses the file (a syntax error the format check will report), and a
// payload it cannot read all exit 0 silently. When the file changed it tells
// the agent, whose copy of the file is now stale. With the sandbox on the
// formatter runs inside it (formatArgv, T293 U2).
func FormatEdit(_ []string, io IO) int {
	p, ok := read(io.In)
	if !ok {
		return 0
	}
	file := p.Obj("tool_input").Str("file_path")
	if file == "" {
		return 0
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(p.Cwd(), file)
	}
	f := discover.FormatterFor(file)
	if f == nil {
		return 0
	}
	before, err := boundedfile.ReadFile(file)
	if err != nil {
		return 0
	}
	argv, why := formatArgv(f)
	if why != "" {
		formatNote(io, notRun(f, why))
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), formatTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = f.Dir
	// The last few KiB only (A1): a formatter that floods its output cannot
	// hold the hook's memory.
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// `jhon sandbox run` refused or could not start the sandbox
		// (sandboxRefused): said, never run outside instead. Any other
		// failure is the formatter's own (a syntax error the format check
		// reports): silent, as before.
		if len(argv) != len(f.Argv) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == formatRefused {
			formatNote(io, notRun(f, lastLine(string(stderr.b))))
		}
		return 0
	}
	if after, err := boundedfile.ReadFile(file); err != nil || bytes.Equal(before, after) {
		return 0
	}
	formatNote(io, fmt.Sprintf("jhon: %s reformatted %s; read it again before the next edit", f.Tool, f.Argv[len(f.Argv)-1]))
	return 0
}

// noFormatter is whether format-edit, given the payload of an edit or a
// write, can have nothing to run for its file whatever else exists: the
// file names no path, or its extension is one no formatter takes
// (discover.MayFormat). Not whether its project states one now: pi judges
// every sibling call of a message before any of them runs, so a go.mod or
// a prettier a sibling writes may give the file a formatter by the time
// the call's result comes (T276).
func noFormatter(p Payload) bool {
	file := p.Obj("tool_input").Str("file_path")
	return file == "" || !discover.MayFormat(file)
}

// formatNote is the PostToolUse answer that tells the agent note.
func formatNote(io IO, note string) {
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "PostToolUse",
		"additionalContext": note,
	}})
	fmt.Fprintln(io.Out, string(out))
}

// notRun is the note on f's file when the sandbox could not run f (S11):
// what happened, that nothing ran outside instead, and where to look.
func notRun(f *discover.Formatter, why string) string {
	return fmt.Sprintf("jhon: %s did not reformat %s: the sandbox cannot run it here (%s), and a formatter the project names never runs outside it; the file is as you wrote it (jhon sandbox status says why)", f.Tool, f.Argv[len(f.Argv)-1], why)
}

// formatRefused is `jhon sandbox run`'s exit when it runs nothing: the
// sandbox cannot start, or refuses the run (the cli's sandboxRefused).
const formatRefused = 126

// formatArgv is what runs f (T293 U2, the owner's choice L107): a formatter
// the project names is the project's own program (node_modules/.bin, a
// venv through uv or poetry), which a sandboxed command may have planted,
// so with the sandbox on it runs in the project's work sandbox, as the
// agent's own line would: `<jhon> sandbox run [--project <pinned>]
// --profile work -- <argv>`, in f.Dir. With the sandbox off, or the default
// off where it cannot run, it is f.Argv as before. why is set, and nothing
// runs, when the sandbox is on and cannot run here.
func formatArgv(f *discover.Formatter) (argv []string, why string) {
	folder, pinned := sandbox.ProjectFolder(os.Getenv(sandbox.ProjectEnv))
	if !pinned {
		folder = ""
	}
	effective := sandbox.Mode(sandboxHost(), func() sandbox.Input { return SandboxInput(f.Dir, folder) })
	if effective.Mode != "on" {
		return f.Argv, ""
	}
	if p := effective.Problem; p != nil && !p.TimedOut {
		return nil, p.Reason
	}
	jhon, err := os.Executable()
	if err != nil || !filepath.IsAbs(jhon) {
		return nil, "jhon cannot name its own program"
	}
	argv = []string{jhon, "sandbox", "run"}
	if pinned {
		argv = append(argv, "--project", os.Getenv(sandbox.ProjectEnv))
	}
	return append(append(argv, "--profile", sandbox.Work, "--"), f.Argv...), ""
}

// lastLine is text's last line that is not blank, or "it ran nothing".
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return strings.TrimPrefix(l, "jhon: ")
	}
	return "it ran nothing"
}

// tailMax is how much of a formatter's error output the hook keeps.
const tailMax = 4 << 10

// tail is a writer that keeps the last tailMax bytes written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > tailMax {
		p = p[len(p)-tailMax:]
	}
	t.b = append(t.b, p...)
	if len(t.b) > tailMax {
		t.b = append(t.b[:0], t.b[len(t.b)-tailMax:]...)
	}
	return n, nil
}
