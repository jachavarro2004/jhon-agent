package sandbox

// The note of a line that runs the project's own cdk (T286 S4; the
// owner's choice D6, odd/tasks/phase2-guards.md L50: "Nota primero,
// sustitución después"). The owner's project runs its own copy of cdk
// (node_modules/.bin/cdk, through npx, npm, pnpm or yarn) in 47 of his 65
// measured deploy lines (L49). That copy lives in a folder the sandbox can
// write: it is the project's code, not the trusted tool, so the bridge,
// which carries only the cdk a line of its own runs (BridgeTools), never
// carries it, and it gets no credentials. The line says so, once, with the
// way forward: call cdk by its name, so the cdk on PATH runs through the
// bridge; and when Jhon runs the trusted cdk in the copy's place itself
// (S5, cdkcopy.go: CopyPlaceRule). A line whose copy's place the trusted
// cdk takes gets the bridge's note of that instead (Bridge.Substitute).
//
// The reader sees the line's text, the package.json scripts it runs and
// the shell scripts it runs, three levels deep, eight files and 1 MiB at
// most, each read outside the sandbox without blocking (ProjectCDKNote says
// which spellings).

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// copyDepth, copyFiles and copyBudget bound what the reader reads: how
// many levels of scripts, how many files and how many bytes in all;
// copyFileLimit how large one file may be. Every file is read through
// Host.ReadBounded (readBounded: without blocking, a regular file within
// the limit, L117 blocker 3), never whole before its size is known.
const (
	copyDepth     = 3
	copyFiles     = 8
	copyFileLimit = boundedfile.CopyFileLimit
	copyBudget    = 1 << 20
)

// copyReader finds a call of the project's own cdk in a line.
type copyReader struct {
	h     Host
	in    Input
	files int
	bytes int
	// trusted is the real path of the cdk a line of its own runs, "" for
	// none.
	trusted string
	// untaken are the spellings the node shim cannot take, or may not
	// (T286 S5's round, L136 B2); pathSet whether the text read so far set
	// PATH for what follows it.
	untaken []CopyUntaken
	pathSet bool
	// seen is how many programs of the text read ran a copy.
	seen int
}

// ProjectCDKNote is the note of a work run of argv in in whose line runs
// the project's own cdk, "" when it runs none or cdk is not one of
// in.DeployTools. It is said once for the line, at its end, whatever its
// exit (a cdk synth that needs no credentials runs as before, and says
// it). The spellings it sees, in the line, in a package.json script the
// line runs (npm run, pnpm run or pnpm <script>, yarn run or yarn
// <script>, bun run, with pre<script> and post<script>) and in a shell
// script the line runs (sh, bash, zsh or dash <file>, or a file by its
// path), as text, not where a variable, a function or another program
// (make, a Python or node script, nx) names it:
//
//   - a path to a cdk that is not the trusted file (node_modules/.bin/cdk,
//     ./node_modules/aws-cdk/bin/cdk), and node <such a path>;
//   - npx, npm exec (npm x), pnpm exec, yarn exec, bunx and bun x of cdk
//     or aws-cdk (with their options before it: --no-install, -y, -p
//     <package>, --), pnpm cdk and yarn cdk, when a node_modules/.bin/cdk
//     is in the line's folder or one above it: with none, npx may run npm's
//     global cdk, which can be the trusted one, so the reader says nothing;
//   - pnpm dlx and pnpx of cdk, which download a copy of their own;
//   - in a package.json script, and in a shell script such a script runs,
//     cdk by its name when a node_modules/.bin/cdk is there: npm, pnpm and
//     yarn put node_modules/.bin first on PATH for their scripts.
func ProjectCDKNote(h Host, in Input, argv []string) string {
	note, _ := ProjectCDK(h, in, argv)
	return note
}

// ProjectCDK is ProjectCDKNote's note, and the spellings of the project's
// own cdk the line runs that the node shim cannot take, or may not (T286
// S5): node's own options before the file, a PATH the line sets for it, a
// runner that may start its own node (yarn 2 and later) or runs it in
// another runtime (bun --bun). Every line and every program is read, not
// only the first spelling.
func ProjectCDK(h Host, in Input, argv []string) (string, []CopyUntaken) {
	if !slices.Contains(in.DeployTools, "cdk") || len(argv) < 3 || argv[1] != "-c" || !slices.Contains(shells, filepath.Base(argv[0])) || in.Stat == nil {
		return "", nil
	}
	r := copyReader{h: h, in: in}
	trustedFile := TrustedTool(h, in, "cdk")
	if trustedFile != "" {
		r.trusted, _, _ = in.Stat(trustedFile)
	}
	// The line, and the words after its $0, where the Claude Code wrap
	// passes the command (as linePrograms reads them; T286 S5: S4 read the
	// first alone, and so said nothing of a line Claude Code ran).
	lines := []string{argv[2]}
	if len(argv) > 4 {
		lines = append(lines, argv[4:]...)
	}
	spelling := ""
	for _, line := range lines {
		dir := in.Cwd
		if folder, ok := leadingCd(line); ok {
			dir = project.Resolve(in.Cwd, homeExpandedIn(folder, in.Home))
		}
		if s := r.line(line, dir, 0, false); spelling == "" {
			spelling = s
		}
	}
	if spelling == "" {
		return "", nil
	}
	fix := "fix: call cdk by its name, not through npx, npm, pnpm, yarn or a path (they run node_modules/.bin/cdk first), so that the cdk on PATH (" + trustedFile + ") runs, through the bridge"
	if trustedFile == "" {
		fix = "fix: install cdk outside the project, in a folder the sandbox cannot write (npm install --global aws-cdk), and call it by its name, not through npx, npm, pnpm or yarn, so that it runs through the bridge"
	}
	// One program alone runs a copy: a call taken in the copy's place was
	// that program's, so what it only may not have taken is not said.
	untaken := r.untaken
	if r.seen == 1 {
		untaken = slices.DeleteFunc(untaken, func(u CopyUntaken) bool { return u.Maybe })
	}
	return "the line runs the project's own cdk (" + spelling + "), a copy in a folder the sandbox can write, not the trusted cdk: it runs in the sandbox, as the project's code, and the bridge hands it no AWS credentials; " + fix + "; " + CopyPlaceRule, untaken
}

// homeExpandedIn is p with a leading ~/ as home.
func homeExpandedIn(p, home string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok && home != "" {
		return filepath.Join(home, rest)
	}
	return p
}

// line is the first spelling of the project's own cdk text runs in dir,
// "" for none; npm is whether text is a package manager's script, where
// node_modules/.bin comes first on PATH. It reads every program of text,
// and notes each spelling the node shim cannot take (untakenWhy); a PATH
// text sets holds for what follows it in text only.
func (r *copyReader) line(text, dir string, depth int, npm bool) string {
	saved := r.pathSet
	defer func() { r.pathSet = saved }()
	programs, err := shellparse.JudgeString(text, nil, nil, shellparse.Opts{})
	if err != nil {
		cmds, err := shellparse.Parse(text)
		if err != nil {
			return ""
		}
		programs = nil
		for _, c := range cmds {
			programs = append(programs, shellparse.Program{Argv: c.Words})
		}
	}
	first := ""
	for _, p := range programs {
		s := r.program(p.Argv, dir, depth, npm)
		if s == "" {
			if setsPath(p) {
				r.pathSet = true
			}
			continue
		}
		r.seen++
		if first == "" {
			first = s
		}
		if why, maybe := r.untakenWhy(p); why != "" && !slices.ContainsFunc(r.untaken, func(u CopyUntaken) bool { return u.Spelling == s && u.Why == why }) {
			r.untaken = append(r.untaken, CopyUntaken{Spelling: s, Why: why, Maybe: maybe})
		}
	}
	return first
}

// setsPath is whether p, which runs no copy of cdk, sets PATH for what
// follows it: an assignment alone, or export, declare, typeset or readonly
// of PATH.
func setsPath(p shellparse.Program) bool {
	if len(p.Argv) == 0 {
		return slices.Contains(p.Env, "PATH")
	}
	switch filepath.Base(p.Argv[0]) {
	case "export", "declare", "typeset", "readonly":
		return slices.ContainsFunc(p.Argv[1:], func(a string) bool { return strings.HasPrefix(a, "PATH=") })
	}
	return false
}

// untakenWhy is why the node shim cannot take the copy p runs, or may not
// (maybe), "" when it takes it.
func (r *copyReader) untakenWhy(p shellparse.Program) (why string, maybe bool) {
	name, args := filepath.Base(p.Argv[0]), p.Argv[1:]
	switch {
	case name == "node" && len(args) > 0 && strings.HasPrefix(args[0], "-"):
		return "node's own options come before the file", false
	case (name == "bun" || name == "bunx") && slices.Contains(args, "--bun"):
		return "bun --bun runs it in bun, not in node", false
	case r.pathSet || slices.Contains(p.Env, "PATH"):
		return "the line sets PATH for it, so the node that starts it may be another", true
	case name == "yarn":
		return "yarn 2 and later start their own node binary", true
	}
	return "", false
}

// program is the spelling of the project's own cdk argv runs, "" for none.
func (r *copyReader) program(argv []string, dir string, depth int, npm bool) string {
	if len(argv) == 0 {
		return ""
	}
	name, args := filepath.Base(argv[0]), argv[1:]
	local := func() bool { return localCDK(r.in, dir) != "" }
	switch {
	case strings.Contains(argv[0], "/") && name == "cdk":
		if r.copyFile(project.Resolve(dir, argv[0])) {
			return argv[0]
		}
		return ""
	case name == "cdk":
		if npm && local() {
			return "cdk by its name in a script, which runs node_modules/.bin/cdk"
		}
		return ""
	case name == "node":
		if f := firstWord(args); f != "" && (filepath.Base(f) == "cdk" || strings.HasSuffix(f, "aws-cdk/bin/cdk")) && r.copyFile(project.Resolve(dir, f)) {
			return "node " + f
		}
		return ""
	case name == "npx" || name == "bunx":
		if cdkPackage(execCommand(args)) && local() {
			return name + " cdk"
		}
	case name == "pnpx":
		if cdkPackage(execCommand(args)) {
			return "pnpx cdk"
		}
	}
	sub, rest := firstWordRest(args)
	switch name {
	case "npm":
		switch sub {
		case "exec", "x":
			if cdkPackage(execCommand(rest)) && local() {
				return "npm " + sub + " cdk"
			}
		case "run", "run-script":
			return r.script(dir, firstWord(rest), "npm "+sub+" ", depth)
		}
	case "pnpm", "yarn":
		switch sub {
		case "exec":
			if cdkPackage(execCommand(rest)) && local() {
				return name + " exec cdk"
			}
		case "dlx":
			if cdkPackage(execCommand(rest)) {
				return name + " dlx cdk"
			}
		case "run":
			return r.script(dir, firstWord(rest), name+" run ", depth)
		case "":
		default:
			if s := r.script(dir, sub, name+" ", depth); s != "" {
				return s
			}
			if cdkPackage(sub) && local() {
				return name + " cdk"
			}
		}
	case "bun":
		switch sub {
		case "x":
			if cdkPackage(execCommand(rest)) && local() {
				return "bun x cdk"
			}
		case "run":
			return r.script(dir, firstWord(rest), "bun run ", depth)
		}
	}
	// A shell script the line runs, by a shell or by its path.
	file := ""
	if slices.Contains(shells, name) && !slices.ContainsFunc(args, func(a string) bool {
		return a == "-c" || strings.HasPrefix(a, "-") && strings.Contains(a, "c") && !strings.HasPrefix(a, "--")
	}) {
		file = firstWord(args)
	} else if strings.Contains(argv[0], "/") {
		file = argv[0]
	}
	if file != "" {
		return r.shellScript(project.Resolve(dir, file), dir, depth, npm)
	}
	return ""
}

// copyFile is whether p is a cdk that is there and is not the trusted one.
func (r *copyReader) copyFile(p string) bool {
	real, dir, ok := r.in.Stat(p)
	return ok && !dir && real != r.trusted
}

// localCDK is the nearest node_modules/.bin/cdk in dir or a folder above
// it, as npx and the package managers find it; "" for none.
func localCDK(in Input, dir string) string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		p := filepath.Join(d, "node_modules", ".bin", "cdk")
		if _, isDir, ok := in.Stat(p); ok && !isDir {
			return p
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// cdkPackage is whether w names cdk to npx and its kin: cdk, aws-cdk, or
// aws-cdk with a version.
func cdkPackage(w string) bool {
	return w == "cdk" || w == "aws-cdk" || strings.HasPrefix(w, "aws-cdk@")
}

// execCommand is the command npx, npm exec and their kin run in args: the
// first word after their options (-p and --package take a value), or the
// one after --; the first word of -c's command line.
func execCommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case a == "-c" || a == "--call":
			if i+1 < len(args) {
				return firstWord(strings.Fields(args[i+1]))
			}
			return ""
		case a == "-p" || a == "--package":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

// firstWord is the first word of args that is no option, "" for none.
func firstWord(args []string) string {
	w, _ := firstWordRest(args)
	return w
}

// firstWordRest is firstWord and the words after it.
func firstWordRest(args []string) (string, []string) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a, args[i+1:]
		}
	}
	return "", nil
}

// readFile is the text of the file at p, when the reader may still read
// one (copyFiles, copyBudget), it is a regular file of at most
// copyFileLimit bytes (Host.ReadBounded: never blocking, never read past
// the limit) that holds no NUL, and neither the path nor the file opened,
// through every link, is a credentials file (S10): a line that runs one as
// a script is not read for this note.
func (r *copyReader) readFile(p string) (string, bool) {
	if r.files >= copyFiles || r.bytes >= copyBudget || r.h.ReadBounded == nil {
		return "", false
	}
	credentials := credentialPath
	real, dir, ok := r.in.Stat(p)
	if !ok || dir || credentials(p) || credentials(real) {
		return "", false
	}
	r.files++
	data, opened, ok := r.h.ReadBounded(p, int64(min(copyFileLimit, copyBudget-r.bytes)))
	r.bytes += len(data)
	if !ok || credentials(opened) || strings.ContainsRune(string(data), 0) {
		return "", false
	}
	return string(data), true
}

// script is the spelling of the project's own cdk that the package.json
// script name of dir runs, with its pre and post scripts, as runAs
// names it (npm run ); "" for none.
func (r *copyReader) script(dir, name, runAs string, depth int) string {
	if name == "" || depth >= copyDepth {
		return ""
	}
	text, ok := r.readFile(filepath.Join(dir, "package.json"))
	if !ok {
		return ""
	}
	var pkg struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal([]byte(text), &pkg) != nil {
		return ""
	}
	for _, k := range []string{"pre" + name, name, "post" + name} {
		body, _ := pkg.Scripts[k].(string)
		if body == "" {
			continue
		}
		if s := r.line(body, dir, depth+1, true); s != "" {
			return runAs + name + ", whose script " + k + " runs " + s
		}
	}
	return ""
}

// shellScript is the spelling of the project's own cdk the shell script
// at p runs, "" for none or for a file that is not a shell script (its
// first line a #! that names no sh, bash, zsh or dash).
func (r *copyReader) shellScript(p, dir string, depth int, npm bool) string {
	if depth >= copyDepth {
		return ""
	}
	if real, _, ok := r.in.Stat(p); !ok || real == r.trusted {
		return ""
	}
	text, ok := r.readFile(p)
	if !ok {
		return ""
	}
	if first, _, _ := strings.Cut(text, "\n"); strings.HasPrefix(first, "#!") && !slices.ContainsFunc(shells, func(s string) bool {
		f := strings.Fields(strings.TrimPrefix(first, "#!"))
		return slices.ContainsFunc(f, func(w string) bool { return filepath.Base(w) == s })
	}) {
		return ""
	}
	if s := r.line(text, dir, depth+1, npm); s != "" {
		return filepath.Base(p) + ", which runs " + s
	}
	return ""
}
