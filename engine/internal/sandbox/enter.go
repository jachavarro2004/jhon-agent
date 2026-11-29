package sandbox

import (
	"path/filepath"
	"strconv"
	"strings"
)

// `jhon sandbox enter` (T248, the owner's option A, L4) is the first
// program of every sandbox `jhon sandbox run` starts, and the last step of
// its setup: bubblewrap runs it from a descriptor of jhon's own program
// (/proc/self/fd/<n>), with one --expect for each bind and each hidden
// path. It checks, inside the sandbox, that each destination is a mount
// whose folder is the one Jhon checked, or the empty tmpfs or null device
// that hides it, and only then replaces itself with the program, which gets
// its argv and environment as bubblewrap would have given them. It is not
// on the usage: no one runs it but the sandbox, and anyone who does gets
// that check and the program, nothing else.

// enterUsage is enter's usage, for arguments it does not take.
const enterUsage = "usage: jhon sandbox enter [--started <fd>] [--expect <path>=<fd>|tmpfs|null[,ro]]... -- <program> [args...]\n"

// expectation is one mount enter checks: the path bubblewrap mounted it on
// (absolute, clean), what it holds, and whether the mount is read-only.
// What it holds is the folder or file Jhon checked, by the descriptor fd (3
// or above) of it, for a bind; an empty tmpfs (tmpfs) for a hidden folder
// and the private runtime dir; the null device (null) for a hidden file;
// an empty regular file (empty) for a file a credential variable names.
type expectation struct {
	dest string
	fd   int
	kind string
	ro   bool
}

// Kinds of an expectation besides a bind's descriptor.
const (
	expectTmpfs = "tmpfs"
	expectNull  = "null"
	expectEmpty = "empty"
)

// Command is what follows bubblewrap's options (Args) for program: `--`,
// enter run from jhon's own program, an --expect for each bind, `--` and
// the program.
func (b *Bound) Command(program []string) []string {
	out := []string{"--", "/proc/self/fd/" + strconv.Itoa(int(b.self.Fd())), "sandbox", "enter"}
	if b.started != nil {
		out = append(out, "--started", strconv.Itoa(int(b.started.Fd())))
	}
	for _, e := range b.expect {
		out = append(out, "--expect", e)
	}
	return append(append(out, "--"), program...)
}

// parseEnter reads enter's arguments: --started once at most, each
// --expect, then `--` and the program; ok is false for anything else.
// started is -1 without --started.
func parseEnter(args []string) (expects []expectation, program []string, started int, ok bool) {
	started = -1
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--":
			if i+1 >= len(args) {
				return nil, nil, -1, false
			}
			return expects, args[i+1:], started, true
		case "--started":
			if i+1 >= len(args) || started >= 0 {
				return nil, nil, -1, false
			}
			i++
			fd, err := strconv.Atoi(args[i])
			if err != nil || fd < 3 {
				return nil, nil, -1, false
			}
			started = fd
		case "--expect":
			if i+1 >= len(args) {
				return nil, nil, -1, false
			}
			i++
			v, ro := strings.CutSuffix(args[i], ",ro")
			k := strings.LastIndexByte(v, '=')
			if k < 0 {
				return nil, nil, -1, false
			}
			dest, what := v[:k], v[k+1:]
			if !filepath.IsAbs(dest) || filepath.Clean(dest) != dest || dest == "/" {
				return nil, nil, -1, false
			}
			e := expectation{dest: dest, kind: what, ro: ro}
			if what != expectTmpfs && what != expectNull && what != expectEmpty {
				fd, err := strconv.Atoi(what)
				if err != nil || fd < 3 {
					return nil, nil, -1, false
				}
				e.fd, e.kind = fd, ""
			}
			expects = append(expects, e)
		default:
			return nil, nil, -1, false
		}
	}
	return nil, nil, -1, false
}

// enterRefused is enter's note for dest, a bind that is not the folder
// checked.
func enterRefused(dest string) string {
	return "jhon sandbox: " + dest + " is not the folder Jhon checked (it changed while bubblewrap mounted it), so nothing was run; fix: run the command again\n"
}
