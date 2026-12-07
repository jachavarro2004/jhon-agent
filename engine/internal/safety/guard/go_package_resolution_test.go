package guard

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

// T302's confirmation round (phase2-guards L170): go's flags as the
// installed toolchain defines them, the reader failing closed where it
// cannot place the package, and the install record read where and as jhon
// reads it.

// goFlagSources are the files of the installed toolchain that define
// `go run`'s flags, under GOROOT/src/cmd/go/internal, with the functions
// that register them.
var goFlagSources = map[string][]string{
	"work/build.go": {"func AddBuildFlags(", "func AddCoverFlags("},
	"base/flag.go":  {"func AddBuildFlagsNX(", "func AddChdirFlag(", "func AddModFlag(", "func AddModCommonFlags("},
	"run/run.go":    {"func init("},
}

// goRunFlags are the value and boolean flags `go run` takes, read from the
// toolchain's sources; ok is false when GOROOT holds none of them.
func goRunFlags(t *testing.T) (values, bools []string, ok bool) {
	t.Helper()
	root := os.Getenv("GOROOT")
	if root == "" {
		out, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			return nil, nil, false
		}
		root = strings.TrimSpace(string(out))
	}
	dir := filepath.Join(root, "src", "cmd", "go", "internal")
	read := func(f string) string {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return ""
		}
		return string(b)
	}
	// A Var whose value's type has IsBoolFlag returning true is a boolean
	// (base/goflags.go's boolFlag, as package flag reads it).
	if !strings.Contains(read("base/goflags.go"), "IsBoolFlag() bool") {
		return nil, nil, false
	}
	boolType := regexp.MustCompile(`func \(\w+ \*?(\w+)\) IsBoolFlag\(\) bool \{ return true \}`)
	var boolTypes []string
	for _, f := range []string{"work/build.go", "base/flag.go", "base/goflags.go"} {
		for _, m := range boolType.FindAllStringSubmatch(read(f), -1) {
			boolTypes = append(boolTypes, m[1])
		}
	}
	call := regexp.MustCompile(`\.(BoolVar|IntVar|StringVar|Var)\(([^"]*), "([a-z-]+)", `)
	fn := regexp.MustCompile(`\.Func\("([A-Za-z-]+)",`)
	if !strings.Contains(read("run/run.go"), "work.AddCoverFlags(CmdRun, nil)") || !strings.Contains(read("run/run.go"), "work.AddBuildFlags(CmdRun, work.DefaultBuildFlags)") {
		t.Fatal("run/run.go no longer registers its flags as this test reads them: read it again")
	}
	for f, funcs := range goFlagSources {
		src := read(f)
		if src == "" {
			return nil, nil, false
		}
		for _, name := range funcs {
			i := strings.Index(src, name)
			if i < 0 {
				t.Fatalf("%s: %s is gone: read go's flags again", f, name)
			}
			body := src[i:]
			body = body[:strings.Index(body, "\n}\n")]
			for _, l := range strings.Split(body, "\n") {
				if m := fn.FindStringSubmatch(l); m != nil {
					values = append(values, m[1])
				}
				m := call.FindStringSubmatch(l)
				// -coverprofile is go test's: run passes AddCoverFlags no profile.
				if m == nil || m[3] == "coverprofile" {
					continue
				}
				isBool := m[1] == "BoolVar" || (m[1] == "Var" && slices.ContainsFunc(boolTypes, func(ty string) bool { return strings.Contains(m[2], ty) }))
				if isBool {
					bools = append(bools, m[3])
				} else {
					values = append(values, m[3])
				}
			}
		}
	}
	slices.Sort(values)
	slices.Sort(bools)
	return slices.Compact(values), slices.Compact(bools), true
}

func TestGoFlagTablesAreGosOwn(t *testing.T) {
	values, bools, ok := goRunFlags(t)
	if !ok {
		t.Skip("GOROOT holds no source of cmd/go")
	}
	if len(values) < 15 || len(bools) < 10 {
		t.Fatalf("read %d value and %d boolean flags: the reading broke", len(values), len(bools))
	}
	var table []string
	for f := range goValueFlags {
		table = append(table, f)
	}
	slices.Sort(table)
	if !slices.Equal(table, values) {
		t.Errorf("goValueFlags %q; go run's value flags are %q", table, values)
	}
	jh, _, _ := gorunTrees(t)
	var boolTable []string
	for f := range goBoolFlags {
		boolTable = append(boolTable, f)
	}
	slices.Sort(boolTable)
	if !slices.Equal(boolTable, bools) {
		t.Errorf("goBoolFlags %q; go run's boolean flags are %q", boolTable, bools)
	}
	// Each flag is read as go reads it: the package after it is placed, and
	// a sync there is noted.
	for _, f := range append(slices.Clone(values), bools...) {
		if f == "C" || f == "modfile" {
			continue
		}
		line := "go run -" + f + " ./engine/cmd/jhon sync"
		if slices.Contains(values, f) {
			line = "go run -" + f + " x ./engine/cmd/jhon sync"
		}
		if gorunFind(Classify(line, ContextOf(jh)), "note", "go run …/cmd/jhon sync") == nil {
			t.Errorf("%s: no sync note, so -%s was not read as go reads it", line, f)
		}
	}
}

// Where the reader cannot place the package, --approve-hooks is judged on
// the words if one could be Jhon's command; a sync there gets no note.
func TestFailsClosedWhereThePackageCannotBePlaced(t *testing.T) {
	jh, oth, bare := gorunTrees(t)
	want := gorunFind(Classify("jhon start --approve-hooks", ContextOf(jh)), "ask", "jhon start --approve-hooks")
	for _, c := range []struct{ line, cwd string }{
		{"go run -zzz ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run $X ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run ./engine/cmd/... start --approve-hooks", jh},
		{"go run ./engine/cmd/jh... start --approve-hooks", jh},
		{"go run ./engine/... start --approve-hooks", jh},
		{"go run ./... start --approve-hooks", jh},
		{"cd engine && go run ./cmd/... start --approve-hooks", jh},
		{"go run github.com/jachavarro2004/jhon-agent/engine/cmd/... start --approve-hooks", oth},
		{"go run github.com/jachavarro2004/jhon-agent/...@latest start --approve-hooks", oth},
		{"go run ./... start --approve-hooks", bare},
	} {
		got := gorunFind(Classify(c.line, ContextOf(c.cwd)), "ask", "jhon start --approve-hooks")
		if got == nil || got.Why != want.Why || got.Cls != want.Cls {
			t.Errorf("%s (in %s): %+v, want the by-name ask", c.line, filepath.Base(c.cwd), got)
		}
	}
	for _, c := range []struct{ line, cwd string }{
		{"go run ./... start --approve-hooks", oth},
		{"go run ./tools/... start --approve-hooks", jh},
		{"go run example.com/oth/... start --approve-hooks", oth},
		{"go run -zzz ./engine/cmd/tool start --approve-hooks", jh},
		{"go run ./engine/cmd/... version", jh},
	} {
		if fs := Classify(c.line, ContextOf(c.cwd)); gorunFind(fs, "ask", "jhon start --approve-hooks") != nil {
			t.Errorf("%s (in %s): %+v, want no --approve-hooks ask", c.line, filepath.Base(c.cwd), fs)
		}
	}
	for _, line := range []string{"go run -zzz ./engine/cmd/jhon sync", "go run ./engine/cmd/... sync"} {
		for _, f := range Classify(line, ContextOf(jh)) {
			if f.Level != "note" && f.Level != "" {
				t.Errorf("%s: %+v, want main's verdict", line, f)
			}
			if f.What == "go run …/cmd/jhon sync" {
				t.Errorf("%s: %+v, want no note where the package is not placed", line, f)
			}
		}
	}
}

// t302Record is a real install record (session.WriteInstall's shape).
func gorunR3Record(source string) string {
	return `{"installed_at":"2026-11-30T00:00:00.000Z","commit":"0123abc","source":"` + source + `"}` + "\n"
}

// The install record is read where session.InstallPath places it for the
// HOME and XDG_STATE_HOME the line gives jhon, and as session reads it: a
// record session rejects names no tree. A relative JHON_SOURCE resolves
// where go runs jhon.
func TestTheInstallRecordIsReadAsJhonReadsIt(t *testing.T) {
	t.Setenv("JHON_ROOT", "")
	t.Setenv("JHON_SOURCE", "")
	jh, _, _ := gorunTrees(t)
	root := filepath.Dir(jh)
	src, h, st := filepath.Join(root, "src"), filepath.Join(root, "h"), filepath.Join(root, "st")
	t.Setenv("HOME", h)
	note := func(line, cwd string) string {
		f := gorunFind(Classify(line, ContextOf(cwd)), "note", "go run …/cmd/jhon sync")
		if f == nil {
			t.Errorf("%s: no note", line)
			return ""
		}
		return strings.TrimPrefix(strings.SplitN(f.Why, "; ", 2)[0], "it builds and installs Jhon from ")
	}
	write := func(file, body string) {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	devJhon := filepath.Join(h, "dev", "jhon") + " (no checkout is recorded here)"
	// The record's reading is session's, record by record.
	for _, rec := range []string{
		gorunR3Record(src),
		`{"source":"` + src + `"}`,
		`{"installed_at":"yesterday","commit":"0123abc","source":"` + src + `"}`,
		`{"installed_at":"2026-11-30T00:00:00.000Z","source":"` + src + `"}`,
		`{"installed_at":"2026-11-30T00:00:00.000Z","commit":"0123abc"}`,
		`{"installed_at":"2026-11-30T00:00:00.000Z","commit":"0123abc","source":"` + src + `","extra":1}`,
		`not json`,
	} {
		write(filepath.Join(st, "jhon", "install.json"), rec)
		t.Setenv("XDG_STATE_HOME", st)
		r, ok := session.ReadInstall(h)
		t.Setenv("XDG_STATE_HOME", "")
		want := devJhon
		if ok && r.Source != "" {
			want = src + ", the checkout it last installed from"
		}
		if got := note("XDG_STATE_HOME="+st+" HOME="+h+" go run ./engine/cmd/jhon sync", jh); got != want {
			t.Errorf("record %s: the note names %q, want %q (session reads it ok=%v)", rec, got, want, ok)
		}
	}
	// HOME the line sets, with no XDG_STATE_HOME anywhere.
	t.Setenv("XDG_STATE_HOME", "")
	write(filepath.Join(h, ".local", "state", "jhon", "install.json"), gorunR3Record(src))
	for line, want := range map[string]string{
		"HOME=" + h + " go run ./engine/cmd/jhon sync":                     src + ", the checkout it last installed from",
		"XDG_STATE_HOME=$S go run ./engine/cmd/jhon sync":                  "a tree the guard cannot read (XDG_STATE_HOME=$S)",
		"HOME=$H go run ./engine/cmd/jhon sync":                            "a tree the guard cannot read (HOME=$H)",
		"JHON_SOURCE=src go -C " + root + " run ./jh/engine/cmd/jhon sync": src,
		"JHON_SOURCE=src go run -C " + root + " ./jh/engine/cmd/jhon sync": src,
		"JHON_SOURCE=src go run ./engine/cmd/jhon sync":                    "src, which the guard cannot resolve",
	} {
		if got := note(line, jh); got != want {
			t.Errorf("%s: the note names %q, want %q", line, got, want)
		}
	}
}
