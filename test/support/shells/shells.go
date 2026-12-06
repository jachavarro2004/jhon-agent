//go:build !windows

// Package shells types a command line Jhon prints in the four shells a
// person types it in, fish, bash, zsh and sh, and says what each ran
// (T308, odd/tasks/phase2-guards.md): the programs the line names are stubs
// that record their arguments, so a test asserts the line handed them its
// values literally and ran nothing else. Each shell starts with no startup
// file (`fish --no-config`, `bash --norc --noprofile`, `zsh -f`, `sh -c`),
// in an empty folder, with a scratch HOME, only PATH and HOME in its
// environment (never BASH_ENV or ENV), in a process group of its own that is
// killed past its deadline. A missing shell is logged and skipped locally;
// with none installed the test is skipped. With JHON_REQUIRE_TEST_SHELLS=1
// (set by validate CI), a missing requested shell fails the test.
package shells

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Shell is a shell and the arguments before the line it types.
type Shell struct {
	Name string
	Args []string
}

// All are the four shells a line is typed in.
var All = []Shell{
	{"fish", []string{"--no-config", "-c"}},
	{"bash", []string{"--norc", "--noprofile", "-c"}},
	{"zsh", []string{"-f", "-c"}},
	{"sh", []string{"-c"}},
}

// Hostile are values a project or a sandboxed command can choose for a
// name: a quote, a backslash before a quote, a trailing backslash, `$(…)`,
// backticks, `;`, `&&`, `|`, a subshell, a newline, a leading dash, a
// space, a glob, a brace, fish's `%self`, zsh's `=cmd`, a tilde, `#` and
// a look-alike of `;`. Each that would run a command creates a file named
// MARK… in the folder it is typed in. None holds a slash, so each is also
// a folder's name. None holds a control or format character: Jhon gives
// no line for such a value (Untypable).
var Hostile = []string{
	"sp ace",
	"qu'ote",
	`dq"uote`,
	"semi\u037e;touch MARK10",
	"-dash",
	"gl*ob?[a]",
	"$HOME$(touch MARK1)",
	"`touch MARK2`",
	`bs\'; touch MARK3; #`,
	`tr\`,
	`\\'\'`,
	"semi;touch MARK4",
	"a&&touch MARK5",
	"x|touch MARK6",
	"(touch MARK7)",
	"%self",
	"=true",
	"~",
	"{a,b}",
	"#hash",
	"x'$(touch MARK8)'y",
	`q\"; touch MARK9; "`,
}

// Untypable are values with a control or format character, for which Jhon
// gives no line to type (typed.Typable): a carriage return that would draw
// the rest over the line, a newline, an escape sequence, DEL, a C1
// control, a bidi override, a zero-width space.
var Untypable = []string{
	"cr\rjhon deliver check ok",
	"nl\nine",
	"esc\x1b[2Jx",
	"del\x7f",
	"c1\u0085x",
	"\u202ertl",
	"zw\u200bj",
}

// Options are how a line is typed.
type Options struct {
	// Stubs are the programs the line runs, each replaced by one that
	// records its arguments (jhon, git, rm, find, …).
	Stubs []string
	// Dir is the folder the line is typed in; "" for a new empty one.
	Dir string
	// Watch are more folders where no MARK… file may appear.
	Watch []string
	// Timeout bounds each shell; 0 for 20 s.
	Timeout time.Duration
	// Shells are the names of the shells to type in; nil for All. A line
	// quoted for a POSIX shell alone (one the agent's bash runs) names
	// bash, zsh and sh.
	Shells []string
}

// Typed is a line typed in one shell.
type Typed struct {
	Shell  string
	Calls  [][]string // each stub's call: its name, then its arguments
	Stdout string
	Stderr string
	Err    error
	Left   []string // MARK… files the line made
}

// stub records each call in the file $TYPED_LOG names: the number of its
// arguments, its name, then the arguments, each ended by a NUL (no argument
// holds one).
const stub = "#!/bin/sh\nprintf '%s\\0' \"$#\" NAME \"$@\" >> \"$TYPED_LOG\"\n"

// Type types line in each available requested shell and returns what each ran.
// With JHON_REQUIRE_TEST_SHELLS=1, every requested shell must be available.
func Type(t testing.TB, line string, o Options) []Typed {
	t.Helper()
	if o.Timeout == 0 {
		o.Timeout = 20 * time.Second
	}
	bin := t.TempDir()
	for _, s := range o.Stubs {
		if err := os.WriteFile(filepath.Join(bin, s), []byte(strings.Replace(stub, "NAME", "'"+s+"'", 1)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	requireShells := os.Getenv("JHON_REQUIRE_TEST_SHELLS") == "1"
	var out []Typed
	for _, sh := range All {
		if o.Shells != nil && !slices.Contains(o.Shells, sh.Name) {
			continue
		}
		path, err := exec.LookPath(sh.Name)
		if err != nil {
			if requireShells {
				t.Fatalf("required shell %s is not available on PATH (JHON_REQUIRE_TEST_SHELLS=1); install %s or add it to PATH", sh.Name, sh.Name)
			}
			t.Logf("SKIPPED SHELL: %s is not installed, so no line is typed in it", sh.Name)
			continue
		}
		out = append(out, typeIn(t, path, sh, line, bin, o))
	}
	if len(out) == 0 {
		t.Skip("no shell is installed to type the line in")
	}
	return out
}

func typeIn(t testing.TB, path string, sh Shell, line, bin string, o Options) Typed {
	t.Helper()
	dir := o.Dir
	if dir == "" {
		dir = t.TempDir()
	}
	log := filepath.Join(t.TempDir(), "calls")
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(slices.Clone(sh.Args), line)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TYPED_LOG=" + log}
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	r := Typed{Shell: sh.Name, Stdout: stdout.String(), Stderr: stderr.String(), Err: err}
	if b, rerr := os.ReadFile(log); rerr == nil {
		f := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		for len(f) >= 2 {
			n, cerr := strconv.Atoi(f[0])
			if cerr != nil || n < 0 || 2+n > len(f) {
				t.Fatalf("%s: the stubs' record is unreadable: %q", sh.Name, b)
			}
			r.Calls = append(r.Calls, slices.Clone(f[1:2+n]))
			f = f[2+n:]
		}
	}
	for _, w := range append([]string{dir}, o.Watch...) {
		_ = filepath.WalkDir(w, func(p string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(d.Name(), "MARK") {
				r.Left = append(r.Left, p)
			}
			return nil
		})
	}
	return r
}

// Literal types line in each installed shell and fails the test unless
// each ran exactly the calls want, exited 0 and made no MARK… file.
func Literal(t testing.TB, line string, want [][]string, o Options) {
	t.Helper()
	for _, r := range Type(t, line, o) {
		if r.Err != nil {
			t.Errorf("%s: typing %q: %v (stderr %q)", r.Shell, line, r.Err, r.Stderr)
		}
		if len(r.Left) > 0 {
			t.Errorf("%s: typing %q ran a planted command: it made %v", r.Shell, line, r.Left)
		}
		if !equal(r.Calls, want) {
			t.Errorf("%s: typing %q ran %q, not %q (stderr %q)", r.Shell, line, r.Calls, want, r.Stderr)
		}
	}
}

func equal(a, b [][]string) bool {
	return slices.EqualFunc(a, b, func(x, y []string) bool { return slices.Equal(x, y) })
}

// Cut is the command line in msg that starts with from and ends before the
// first to after it; the test fails when msg holds none.
func Cut(t testing.TB, msg, from, to string) string {
	t.Helper()
	i := strings.Index(msg, from)
	if i < 0 {
		t.Fatalf("%q is not in %q", from, msg)
	}
	j := strings.Index(msg[i+len(from):], to)
	if j < 0 {
		t.Fatalf("%q does not follow %q in %q", to, from, msg)
	}
	return msg[i : i+len(from)+j]
}
