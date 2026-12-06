// T302 (S9; phase2-guards L161, L162, the owner's "Nota en sync, pregunta
// solo en approve-hooks (recomendado)"): Jhon's own command run through
// `go run`. `… start --approve-hooks` gets the ask the command gets by its
// name, for every caller and mode; `… sync` keeps its verdict and gets a
// note naming the tree it builds and installs from (the one release.Locate
// takes for a program go run builds: JHON_ROOT when a checkout, else
// JHON_SOURCE, else the install record's checkout, else ~/dev/jhon; never
// the folder the line runs in by itself). Every other go-run line keeps its
// verdict, and a cmd/jhon of another module is not Jhon's.

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t302SG is ownSG with a checkout of Jhon's module (<JH>, a git
// repository), another module with a cmd/jhon of its own (<OTH>) and a
// checkout the install record names (<SRC>); JHON_ROOT and JHON_SOURCE are
// empty in the hook's environment unless a case sets them.
func goRunOwnerActionsSG(t *testing.T) (s sgEnv, jh, oth, src string, x func(string) string) {
	t.Helper()
	s, _, ownX := ownSG(t)
	jh, oth, src = filepath.Join(s.scratch, "jh"), filepath.Join(s.scratch, "oth"), filepath.Join(s.scratch, "src")
	support.Write(t, jh, map[string]string{"go.mod": "module github.com/jachavarro2004/jhon-agent\n\ngo 1.27.0\n", "engine/cmd/jhon/main.go": "package main\n"})
	support.GitInit(t, jh)
	support.Write(t, oth, map[string]string{"go.mod": "module example.com/oth\n", "cmd/jhon/main.go": "package main\n"})
	mkdir(t, src)
	support.GitInit(t, src)
	support.Write(t, filepath.Join(s.state, "jhon"), map[string]string{"install.json": `{"installed_at":"2026-11-30T00:00:00.000Z","commit":"0123abc","source":"` + src + `"}` + "\n"})
	s.env = append(append([]string{}, s.env...), "JHON_ROOT=", "JHON_SOURCE=")
	return s, jh, oth, src, func(c string) string {
		return strings.NewReplacer("<JH>", jh, "<OTH>", oth, "<SRC>", src).Replace(ownX(c))
	}
}

// t302Approve are the spellings of Jhon's own command package that go run
// builds, each with --approve-hooks.
var goRunOwnerActionsApprove = []string{
	"go run ./engine/cmd/jhon start --approve-hooks",
	"go run ./engine/cmd/jhon/ start --approve-hooks",
	"go run -race -tags 'a b' ./engine/cmd/jhon start --approve-hooks",
	"go run -C engine/cmd/jhon . start --approve-hooks",
	"cd <JH>/engine/cmd/jhon && go run . start --approve-hooks",
	"cd engine/cmd/jhon && go run main.go start --approve-hooks",
	"go run github.com/jachavarro2004/jhon-agent/engine/cmd/jhon@latest start --approve-hooks",
	"timeout 600 go run ./engine/cmd/jhon start --approve-hooks",
	"go run ./engine/cmd/jhon start --approve-hooks=true",
	// The confirmation round (L170): go's own -C before run, `--`, go's
	// debug flags, and a pattern the reader cannot place (fail closed).
	"go -C engine/cmd/jhon run . start --approve-hooks",
	"timeout 60 go --C=engine/cmd/jhon run . start --approve-hooks",
	"go run -race -- ./engine/cmd/jhon start --approve-hooks",
	"go run -debug-trace t.out ./engine/cmd/jhon start --approve-hooks",
	"go run ./engine/cmd/... start --approve-hooks",
	"go run -zzz ./engine/cmd/jhon start --approve-hooks",
	// An absolute path to the package is asked too, beside the class rule's
	// unreadable ask the line already gets on main (gorun_test.go).
}

func TestGoRunApproveHooksIsAskedAsByItsName(t *testing.T) {
	t.Parallel()
	s, jh, _, _, x := goRunOwnerActionsSG(t)
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		code(t, support.Jhon(t, jh, s.env, "mode", mode), 0, "mode "+mode)
		for who, o := range ownCallers {
			o.cwd = jh
			want := s.bash(t, "jhon start --approve-hooks", o)
			if who == "top-default" {
				if why := askedWhy(t, want.Stdout, "by name"); !strings.Contains(why, "jhon start --approve-hooks: it approves") {
					t.Fatalf("%s: jhon start --approve-hooks by name is not asked: %q", mode, why)
				}
			}
			for _, line := range goRunOwnerActionsApprove {
				got := s.bash(t, x(line), o)
				if got.Code != want.Code || got.Stdout != want.Stdout || got.Stderr != want.Stderr {
					t.Errorf("%s, %s, %s: exit %d %s%s; want what the name gets: exit %d %s%s", mode, who, line,
						got.Code, got.Stdout, got.Stderr, want.Code, want.Stdout, want.Stderr)
				}
			}
		}
	}
}

func TestGoRunSyncKeepsItsVerdictAndNamesTheTree(t *testing.T) {
	t.Parallel()
	s, jh, _, src, x := goRunOwnerActionsSG(t)
	const tail = "; a program go run builds does not run from the checkout, so sync takes JHON_ROOT, then JHON_SOURCE, then the checkout it last installed from; `jhon sync` by name is the owner's: asked at the top level, refused to a sub-agent"
	note := func(tree string) string {
		return "go run …/cmd/jhon sync: it builds and installs Jhon from " + tree + tail
	}
	release := "go run ./engine/cmd/jhon test ./... && go run ./engine/cmd/jhon sync && go run ./engine/cmd/jhon publish"
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		code(t, support.Jhon(t, jh, s.env, "mode", mode), 0, "mode "+mode)
		for who, o := range ownCallers {
			o.cwd = jh
			for line, tree := range map[string]string{
				// The release flow in a checkout of Jhon: the tree is the
				// install record's checkout, not the one the line runs in.
				release: src + ", the checkout it last installed from",
				"timeout 900 go run ./engine/cmd/jhon sync":                        src + ", the checkout it last installed from",
				"JHON_ROOT=<JH> go run ./engine/cmd/jhon sync":                     jh,
				"JHON_SOURCE=$S go run ./engine/cmd/jhon sync":                     "a tree the guard cannot read (JHON_SOURCE=$S)",
				"JHON_SOURCE=<SRC>/gone go run ./engine/cmd/jhon sync":             src + "/gone, which the guard cannot resolve",
				"cd <JH> && go run ./engine/cmd/jhon/ sync":                        src + ", the checkout it last installed from",
				"go run github.com/jachavarro2004/jhon-agent/engine/cmd/jhon sync": src + ", the checkout it last installed from",
				"go -C engine/cmd/jhon run ./ sync":                                src + ", the checkout it last installed from",
				// A lone `.` word reads as `. file` (T293's lineReach), which
				// may set any variable: the record's place is not known.
				"go -C engine/cmd/jhon run . sync": "a tree the guard cannot read (the line may drop or replace XDG_STATE_HOME)",
				"go run -- ./engine/cmd/jhon sync": src + ", the checkout it last installed from",
			} {
				r := s.bash(t, x(line), o)
				got := advisory(t, r, mode+", "+who+", "+line)
				if want := "advisory (not a refusal; the call ran): " + note(x(tree)); got != want {
					t.Errorf("%s, %s, %s: note %q, want %q", mode, who, line, got, want)
				}
			}
		}
	}
	// pre-tool, the hook both runtimes call, carries it once.
	for _, o := range []sgOpts{{cwd: jh}, {top: true, cwd: jh}} {
		got := advisory(t, s.preTool(t, x(release), o), "pre-tool")
		if strings.Count(got, "go run …/cmd/jhon sync:") != 1 || !strings.Contains(got, note(src+", the checkout it last installed from")) {
			t.Errorf("pre-tool, the release flow: note %q", got)
		}
	}
}

// PRESERVE: every other go-run subcommand the owner's lines run keeps main's
// verdict and prints no note; the names keep their asks; a cmd/jhon of
// another module is not Jhon's.
func TestOtherGoRunLinesKeepMainsVerdict(t *testing.T) {
	t.Parallel()
	s, jh, oth, _, x := goRunOwnerActionsSG(t)
	for _, c := range []struct {
		line, cwd string
		exit      int
		decision  string
	}{
		{"go run ./engine/cmd/jhon test ./...", jh, 0, ""},
		{"go run ./engine/cmd/jhon publish", jh, 0, ""},
		{"go run ./engine/cmd/jhon validate", jh, 0, ""},
		{"go run ./engine/cmd/jhon --help", jh, 0, ""},
		{"go run ./engine/cmd/jhon audit --json", jh, 0, ""},
		{"go run ./engine/cmd/jhon grant push", jh, 2, ""},
		{"go run ./engine/cmd/jhon doctor", jh, 0, ""},
		{"go run ./engine/cmd/jhon palette", jh, 0, ""},
		{"go run ./engine/cmd/jhon help", jh, 0, ""},
		{"go run ./engine/cmd/jhon render-engine", jh, 0, ""},
		{"go run ./engine/cmd/jhon setup", jh, 2, ""},
		{"go run ./engine/cmd/jhon update", jh, 2, ""},
		{"go run ./engine/cmd/jhon update --check", jh, 0, ""},
		{"go run ./engine/cmd/jhon render", jh, 0, ""},
		{"go run ./engine/cmd/jhon status --json", jh, 0, ""},
		{"go run ./engine/cmd/jhon check", jh, 0, ""},
		{"go run ./engine/cmd/jhon context", jh, 0, ""},
		{"go run ./engine/cmd/jhon profile list", jh, 0, ""},
		{"go run ./engine/cmd/jhon version", jh, 0, ""},
		{"go run ./engine/cmd/jhon start", jh, 0, ""},
		{"go run ./engine/cmd/jhon sync --help", jh, 0, ""},
		{"go run ./engine/cmd/jhon settings set sandbox.mode off", jh, 2, ""},
		{"jhon sync", jh, 0, "ask"},
		{"jhon start --approve-hooks", jh, 0, "ask"},
		{"go run ./cmd/jhon start --approve-hooks", oth, 0, ""},
		{"go run ./cmd/jhon sync", oth, 0, ""},
		{"go run example.com/oth/cmd/jhon start --approve-hooks", oth, 0, ""},
	} {
		r := s.bash(t, x(c.line), sgOpts{top: true, cwd: c.cwd})
		d, _, _ := decision(t, r.Stdout)
		if r.Code != c.exit || d != c.decision || strings.Contains(r.Stdout, "additionalContext") {
			t.Errorf("%s: exit %d, decision %q, want exit %d, decision %q and no note: %s%s", c.line, r.Code, d, c.exit, c.decision, r.Stdout, r.Stderr)
		}
	}
}
