//go:build !windows

package typed_test

// T308 verifier probes (odd/tasks/phase2-guards.md T308): typed.Word's bare
// rule attacked in every position, every Plain non-ASCII rune in three
// locales, redirect targets, and interactive history expansion in bash -i
// and zsh -i. Each program a line runs is a stub that records its
// arguments; each shell runs in an empty folder with only PATH, HOME and
// the locale variable named.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

const vStub = "#!/bin/sh\nprintf '%s\\0' \"$#\" \"$@\" >> \"$VLOG\"\n"

type vShell struct {
	name string
	args []string
}

var vShells = []vShell{
	{"fish", []string{"--no-config", "-c"}},
	{"bash", []string{"--norc", "--noprofile", "-c"}},
	{"zsh", []string{"-f", "-c"}},
	{"sh", []string{"-c"}},
}

// vInstalled is vShells without the ones this machine does not have, each
// said once: a missing shell is not typed in, and is no failure.
func vInstalled(t *testing.T) []vShell {
	t.Helper()
	var out []vShell
	for _, sh := range vShells {
		if _, err := exec.LookPath(sh.name); err != nil {
			t.Logf("SKIPPED SHELL: %s", sh.name)
			continue
		}
		out = append(out, sh)
	}
	return out
}

// vRun runs bin args... (line as the last argument, or on stdin when
// stdin is set) in a new empty folder; it returns the stub p's calls, the
// folder's entries after the run, the error and stderr.
func vRun(t *testing.T, bin string, args []string, line, stdin string, env []string) (calls [][]string, entries []string, stderr string, err error) {
	t.Helper()
	path, lerr := exec.LookPath(bin)
	if lerr != nil {
		t.Logf("SKIPPED SHELL: %s", bin)
		return nil, nil, "", nil
	}
	stubs, dir, home := t.TempDir(), t.TempDir(), t.TempDir()
	if werr := os.WriteFile(filepath.Join(stubs, "p"), []byte(vStub), 0o755); werr != nil {
		t.Fatal(werr)
	}
	log := filepath.Join(t.TempDir(), "log")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	a := slices.Clone(args)
	if stdin == "" {
		a = append(a, line)
	}
	cmd := exec.CommandContext(ctx, path, a...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + stubs + ":/usr/bin:/bin", "HOME=" + home, "VLOG=" + log}, env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var eb bytes.Buffer
	cmd.Stderr = &eb
	// Its own session, so no controlling terminal: an interactive bash that finds one and is
	// not its foreground group stops itself (SIGTTIN) until it is, which under `jhon sync` in
	// the owner's terminal was the whole 60 s. The session's leader is its group's too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if b, rerr := os.ReadFile(log); rerr == nil {
		f := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		for len(f) >= 1 {
			n, cerr := strconv.Atoi(f[0])
			if cerr != nil || 1+n > len(f) {
				t.Fatalf("%s: unreadable log %q", bin, b)
			}
			calls = append(calls, slices.Clone(f[1:1+n]))
			f = f[1+n:]
		}
	}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		entries = append(entries, e.Name())
	}
	return calls, entries, eb.String(), err
}

// vLiteral types "p w1 w2 …" (each typed.Word) in the four shells under
// each locale and fails unless p got exactly the values, once.
func vLiteral(t *testing.T, what string, values []string, locales [][]string) {
	t.Helper()
	const maxLine = 100 << 10
	var batches [][]string
	var cur []string
	size := 0
	for _, v := range values {
		w := typed.Word(v)
		if size+len(w)+1 > maxLine && len(cur) > 0 {
			batches, cur, size = append(batches, cur), nil, 0
		}
		cur, size = append(cur, v), size+len(w)+1
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	for _, env := range locales {
		for _, sh := range vInstalled(t) {
			for bi, b := range batches {
				words := make([]string, len(b))
				for i, v := range b {
					words[i] = typed.Word(v)
				}
				calls, entries, stderr, err := vRun(t, sh.name, sh.args, "p "+strings.Join(words, " "), "", env)
				if err == nil && len(entries) == 0 && len(calls) == 1 && slices.Equal(calls[0], b) {
					continue
				}
				msg := ""
				if len(calls) == 1 {
					for i := range min(len(calls[0]), len(b)) {
						if calls[0][i] != b[i] {
							msg = strconv.Quote(b[i]) + " (Word " + strconv.Quote(typed.Word(b[i])) + ") arrived as " + strconv.Quote(calls[0][i])
							break
						}
					}
					if msg == "" {
						msg = "got " + strconv.Itoa(len(calls[0])) + " args, want " + strconv.Itoa(len(b))
					}
				}
				t.Errorf("%s, %s %v, batch %d: %v, entries %q, %d calls, %s, stderr %.300q", what, sh.name, env, bi, err, entries, len(calls), msg, stderr)
			}
		}
	}
}

var vLocales = [][]string{nil, {"LC_ALL=C.UTF-8"}, {"LC_ALL=en_US.UTF-8"}}

// vBoundaryRanges are the ranges the two rune sweeps reach across: the
// sweep itself, UTF-8's two-byte runes, the surrogates utf8.ValidRune
// skips, the private use block (fish encodes raw bytes at U+F600-U+F6FF),
// fish's noncharacters U+FDD0-U+FDEF, the variation selectors, and each
// plane (its last two are noncharacters; the last two planes private use).
var vBoundaryRanges = func() [][2]rune {
	out := [][2]rune{{0x80, utf8.MaxRune}, {0x80, 0x7ff}, {0xd800, 0xdfff}, {0xe000, 0xf8ff}, {0xf600, 0xf6ff}, {0xfdd0, 0xfdef}, {0xfe00, 0xfe0f}, {0xe0100, 0xe01ef}}
	for p := rune(0); p <= 0x10; p++ {
		out = append(out, [2]rune{p << 16, p<<16 | 0xfffd}, [2]rune{p<<16 | 0xfffe, p<<16 | 0xffff})
	}
	return out
}()

// vBoundaries are the runes at each end of every vBoundaryRanges range and
// just outside it.
func vBoundaries() map[rune]bool {
	b := map[rune]bool{}
	for _, r := range vBoundaryRanges {
		b[r[0]-1], b[r[0]], b[r[1]], b[r[1]+1] = true, true, true, true
	}
	return b
}

// vStride is the sample's step through the runes between the boundaries:
// a prime, so it lands at every offset of a 256-rune block in turn.
const vStride = 251

// vSample is what a rune sweep types: under -short (the sync preflight,
// bounded at 300 s) the values that are a boundary rune or every vStride-th
// rune from U+0080, never random; otherwise every value. The values are the
// sweep's own, so the sample passed the same predicates.
func vSample(values []string, short bool) []string {
	if !short {
		return values
	}
	bounds := vBoundaries()
	var out []string
	for _, v := range values {
		if r, _ := utf8.DecodeRuneInString(v); bounds[r] || (r-0x80)%vStride == 0 {
			out = append(out, v)
		}
	}
	return out
}

// TestTheShortSweepIsAFixedSampleWithEveryBoundary: under -short each rune
// sweep types a strict subset of its runes holding every boundary rune it
// has, the same on every run; otherwise every rune, as before.
func TestTheShortSweepIsAFixedSampleWithEveryBoundary(t *testing.T) {
	bounds := vBoundaries()
	for _, c := range []struct {
		name string
		full []string
	}{{"typable", typableRunes(t)}, {"bare", bareRunes(t)}} {
		if got := vSample(c.full, false); !slices.Equal(got, c.full) {
			t.Errorf("%s: the full sweep types %d runes, want all %d", c.name, len(got), len(c.full))
		}
		sample := vSample(c.full, true)
		if again := vSample(c.full, true); !slices.Equal(sample, again) {
			t.Errorf("%s: two samples differ", c.name)
		}
		in := map[string]bool{}
		for _, v := range c.full {
			in[v] = true
		}
		for _, v := range sample {
			if !in[v] {
				t.Errorf("%s: the sample holds %q, which the sweep does not", c.name, v)
			}
		}
		if len(c.full) > 0 && len(sample) >= len(c.full) {
			t.Errorf("%s: the sample holds %d of %d runes, want fewer", c.name, len(sample), len(c.full))
		}
		got := map[string]bool{}
		for _, v := range sample {
			got[v] = true
		}
		for r := range bounds {
			if s := string(r); in[s] && !got[s] {
				t.Errorf("%s: the sample lacks the boundary %U", c.name, r)
			}
		}
		t.Logf("%s: %d of %d runes under -short", c.name, len(sample), len(c.full))
	}
}

// Every non-ASCII rune Word leaves bare, alone (so first and last in its
// word), reaches the program as itself in each shell and locale. Under
// -short (the sync preflight) it types vSample's fixed sample.
func TestEveryBareNonASCIIRuneIsLiteral(t *testing.T) {
	values := bareRunes(t)
	t.Logf("%d bare non-ASCII runes", len(values))
	vLiteral(t, "bare rune", vSample(values, testing.Short()), vLocales)
}

// bareRunes is every non-ASCII rune Word leaves bare.
func bareRunes(t *testing.T) []string {
	t.Helper()
	var values []string
	for r := rune(0x80); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(r)
		if typed.Plain(s) {
			if typed.Word(s) != s {
				t.Fatalf("Plain %U but Word quotes it", r)
			}
			values = append(values, s)
		}
	}
	return values
}

// Every word of 1 to 3 characters over the bare ASCII punctuation (with a
// letter, a digit and ~) is literal: `..`, `-`, `@x`, `+1`, `:`, `,,`,
// `a%`, `a=`, `-=`, `~`, `~+`, `~-`, `.~` …
func TestBareASCIIPunctuationInEveryPosition(t *testing.T) {
	alpha := []string{"a", "0", "_", ".", "/", "@", "+", ":", ",", "-", "%", "=", "~"}
	var values []string
	for _, x := range alpha {
		values = append(values, x)
		for _, y := range alpha {
			values = append(values, x+y)
			for _, z := range alpha {
				values = append(values, x+y+z)
			}
		}
	}
	values = append(values, "a%self", "/x/%self", "x=~", "a:~", "~root", "~+", "~-", "--", "-", "-e", "-n", "-c", "--help", "@(a)", "+(a)", "a,b,c", "...", "../..", "x@{u}", "HEAD@{1}", "%1", "+1", "-1", "a=b=c", "=", "%")
	vLiteral(t, "ascii", values, vLocales[:2])
}

// The same words as redirect targets (`p x > W`): each shell creates
// exactly the file W names, nothing else.
func TestWordAsARedirectTarget(t *testing.T) {
	alpha := []string{"a", "0", "_", ".", "@", "+", ":", ",", "-", "%", "=", "~"}
	var values []string
	for _, x := range alpha {
		values = append(values, x)
		for _, y := range alpha {
			values = append(values, x+y)
		}
	}
	values = append(values, shells.Hostile...)
	values = append(values, "ñandú", "日本語", "é", "ㅤ", "\u202e")
	var keep []string
	for _, v := range values {
		if v != "." && v != ".." && !strings.Contains(v, "/") && !slices.Contains(keep, v) {
			keep = append(keep, v)
		}
	}
	var line []string
	for _, v := range keep {
		line = append(line, "p x > "+typed.Word(v))
	}
	want := slices.Clone(keep)
	sort.Strings(want)
	for _, sh := range vInstalled(t) {
		calls, entries, stderr, err := vRun(t, sh.name, sh.args, strings.Join(line, "; "), "", []string{"LC_ALL=C.UTF-8"})
		sort.Strings(entries)
		if err != nil || len(calls) != len(keep) || !slices.Equal(entries, want) {
			var extra, missing []string
			for _, e := range entries {
				if !slices.Contains(want, e) {
					extra = append(extra, e)
				}
			}
			for _, w := range want {
				if !slices.Contains(entries, w) {
					missing = append(missing, w)
				}
			}
			t.Errorf("%s: %v, %d calls of %d, extra %q, missing %q, stderr %.300q", sh.name, err, len(calls), len(keep), extra, missing, stderr)
		}
	}
}

// Interactive bash and zsh expand `!` history on each line read; a quoted
// value holding `!` (also after a quote or a backslash closes and reopens
// the quoting) reaches p as itself. A bare `p !!` first proves the
// expansion is on.
func TestInteractiveHistoryExpansion(t *testing.T) {
	values := []string{"!!", "x!!", "!-1", "!$", "!#", "!p", "a'!!", "q'!-1", `bs\!!`, `\!!`, `!\`, "!'", "a'b'!!", "a\"!!\"", "!{p}", "^p^q", "x^p^q", "!?p?", "'!!'", `\'!!`}
	for _, sh := range []vShell{{"bash", []string{"--norc", "--noprofile", "-i"}}, {"zsh", []string{"-f", "-i"}}} {
		if _, lerr := exec.LookPath(sh.name); lerr != nil {
			t.Logf("SKIPPED SHELL: %s", sh.name)
			continue
		}
		for _, f := range []struct {
			name string
			q    func(string) string
		}{{"Quote", typed.Quote}, {"Word", typed.Word}} {
			in := "p first\np !!\n"
			for _, v := range values {
				in += "p " + f.q(v) + "\n"
			}
			in += "exit\n"
			calls, entries, stderr, err := vRun(t, sh.name, sh.args, "", in, nil)
			if len(calls) < 2 || !slices.Equal(calls[1], []string{"p", "first"}) {
				t.Fatalf("%s: history expansion is not on (control `p !!` gave %q); stderr %.300q", sh.name, calls, stderr)
			}
			got := calls[2:]
			if err != nil || len(entries) > 0 || len(got) != len(values) {
				t.Errorf("%s %s: %v, entries %q, %d calls for %d values, stderr %.500q", sh.name, f.name, err, entries, len(got), len(values), stderr)
			}
			for i := range min(len(got), len(values)) {
				if !slices.Equal(got[i], []string{values[i]}) {
					t.Errorf("%s %s: %q typed as %q arrived as %q", sh.name, f.name, values[i], f.q(values[i]), got[i])
				}
			}
		}
	}
}

// The bare ASCII words and the hostile names, one line each, typed in
// interactive bash and zsh (history expansion on, zsh's comments off).
func TestInteractiveEveryWord(t *testing.T) {
	alpha := []string{"a", "0", "_", ".", "/", "@", "+", ":", ",", "-", "%", "=", "~", "!", "#", "^"}
	var values []string
	for _, x := range alpha {
		values = append(values, x)
		for _, y := range alpha {
			values = append(values, x+y)
		}
	}
	values = append(values, shells.Hostile...)
	for _, sh := range []vShell{{"bash", []string{"--norc", "--noprofile", "-i"}}, {"zsh", []string{"-f", "-i"}}} {
		if _, lerr := exec.LookPath(sh.name); lerr != nil {
			t.Logf("SKIPPED SHELL: %s", sh.name)
			continue
		}
		in := "p first\np !!\n"
		for _, v := range values {
			in += "p " + typed.Word(v) + "\n"
		}
		in += "exit\n"
		calls, entries, stderr, err := vRun(t, sh.name, sh.args, "", in, nil)
		if len(calls) < 2 || !slices.Equal(calls[1], []string{"p", "first"}) {
			t.Fatalf("%s: history expansion is not on (control gave %q)", sh.name, calls)
		}
		got := calls[2:]
		if err != nil || len(entries) > 0 || len(got) != len(values) {
			t.Errorf("%s: %v, entries %q, %d calls for %d values, stderr %.500q", sh.name, err, entries, len(got), len(values), stderr)
		}
		for i := range min(len(got), len(values)) {
			if !slices.Equal(got[i], []string{values[i]}) {
				t.Errorf("%s: %q typed as %q arrived as %q", sh.name, values[i], typed.Word(values[i]), got[i])
			}
		}
	}
}

// Controls: the harness sees what an unquoted word does (fish's %self is
// its pid, zsh's =true a path, bash's !! the last line), so a pass above is
// not a blind runner.
func TestControlsDetectExpansion(t *testing.T) {
	for _, c := range []struct {
		sh   vShell
		word string
	}{{vShells[0], "%self"}, {vShells[2], "=true"}, {vShells[1], "~"}, {vShells[1], "$HOME"}} {
		calls, _, _, _ := vRun(t, c.sh.name, c.sh.args, "p "+c.word, "", nil)
		if len(calls) == 1 && slices.Equal(calls[0], []string{c.word}) {
			t.Errorf("%s: bare %q arrived as itself: the harness cannot see expansion", c.sh.name, c.word)
		}
	}
}
