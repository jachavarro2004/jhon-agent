package guard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T302 (phase2-guards L161, L162): Jhon's own command package run through
// `go run`, read as go reads its words, gets --approve-hooks's ask as the
// command by its name does, and `sync` a note naming the tree it builds and
// installs from, with its verdict unchanged. A package go builds from
// another module stays as on main.

// t302Trees are a checkout of Jhon's module (with .git) and another
// project's module with a cmd/jhon of its own, by their real paths.
func t302Trees(t *testing.T) (jh, oth, bare string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"jh/go.mod":                    "// Jhon\nmodule github.com/jachavarro2004/jhon-agent\n\ngo 1.27.0\n",
		"jh/engine/cmd/jhon/main.go":   "package main\n",
		"jh/engine/cmd/tool/main.go":   "package main\n",
		"jh/.git/HEAD":                 "ref: refs/heads/main\n",
		"oth/go.mod":                   "module example.com/oth\n",
		"oth/cmd/jhon/main.go":         "package main\n",
		"oth/engine/cmd/jhon/main.go":  "package main\n",
		"bare/engine/cmd/jhon/main.go": "package main\n",
		"src/.git/HEAD":                "ref: refs/heads/main\n",
		"home/.keep":                   "",
	}
	for f, c := range files {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "jh"), filepath.Join(root, "oth"), filepath.Join(root, "bare")
}

func t302Find(fs []Finding, level, what string) *Finding {
	for i, f := range fs {
		if f.Level == level && strings.HasPrefix(f.What, what) {
			return &fs[i]
		}
	}
	return nil
}

func TestT302GoRunOfJhonsCommandAsksApproveHooksAsByName(t *testing.T) {
	jh, oth, bare := t302Trees(t)
	r := strings.NewReplacer("<JH>", jh, "<OTH>", oth)
	byName := Classify("jhon start --approve-hooks", ContextOf(jh))
	want := t302Find(byName, "ask", "jhon start --approve-hooks")
	if want == nil || want.Cls != "settings" {
		t.Fatalf("jhon start --approve-hooks by name: %+v, want the settings ask", byName)
	}
	for _, c := range []struct{ line, cwd string }{
		{"go run ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run ./engine/cmd/jhon/ start --approve-hooks", jh},
		{"go run -race -tags 'a b' -ldflags=-s ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run --mod=mod ./engine/cmd/jhon start --approve-hooks=true", jh},
		{"go run -C engine/cmd/jhon . start --approve-hooks", jh},
		{"go run -C <JH> ./engine/cmd/jhon start --approve-hooks", oth},
		{"cd engine/cmd/jhon && go run . start --approve-hooks", jh},
		{"cd engine/cmd/jhon && go run main.go start --approve-hooks", jh},
		{"env -C <JH>/engine/cmd/jhon go run . start --approve-hooks", oth},
		{"timeout 600 go run ./engine/cmd/jhon start --approve-hooks", jh},
		{"nice -n 19 go run ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run github.com/jachavarro2004/jhon-agent/engine/cmd/jhon@latest start --approve-hooks", oth},
		{"go run github.com/jachavarro2004/jhon-agent/engine/cmd/jhon start --approve-hooks", jh},
		{"go run <JH>/engine/cmd/jhon start --approve-hooks", oth},
		{"go run ../jh/engine/cmd/jhon start --approve-hooks", oth},
		{"go run ./engine/cmd/jhon start --approve-hooks --help", jh},
		// No go.mod can be read: a folder ending in cmd/jhon is read as Jhon's.
		{"cd $X && go run ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run ./engine/cmd/jhon start --approve-hooks", bare},
	} {
		fs := Classify(r.Replace(c.line), ContextOf(c.cwd))
		got := t302Find(fs, "ask", "jhon start --approve-hooks")
		if got == nil || got.Cls != want.Cls || got.What != want.What || got.Why != want.Why || got.Alt != want.Alt {
			t.Errorf("%s (in %s): %+v, want the by-name ask %+v", c.line, filepath.Base(c.cwd), fs, *want)
		}
	}
	// Another module's package, a package that is not Jhon's command, files of
	// another folder, or no --approve-hooks: as on main, no ask.
	for _, c := range []struct{ line, cwd string }{
		{"go run ./cmd/jhon start --approve-hooks", oth},
		{"go run ./engine/cmd/jhon start --approve-hooks", oth},
		{"go run example.com/oth/cmd/jhon start --approve-hooks", oth},
		{"go run github.com/jachavarro2004/jhon-agent/engine/cmd/tool start --approve-hooks", jh},
		{"go run ./engine/cmd/tool ./engine/cmd/jhon start --approve-hooks", jh},
		{"go run ./engine/cmd/jhon start", jh},
		{"go run ./engine/cmd/jhon status --approve-hooks", jh},
		{"go build ./engine/cmd/jhon start --approve-hooks", jh},
	} {
		if fs := Classify(r.Replace(c.line), ContextOf(c.cwd)); t302Find(fs, "ask", "jhon start --approve-hooks") != nil {
			t.Errorf("%s (in %s): %+v, want no --approve-hooks ask", c.line, filepath.Base(c.cwd), fs)
		}
	}
}

func TestT302GoRunSyncIsNotedWithTheTreeItInstallsFrom(t *testing.T) {
	t.Setenv("JHON_ROOT", "")
	t.Setenv("JHON_SOURCE", "")
	jh, oth, _ := t302Trees(t)
	root := filepath.Dir(jh)
	src, home := filepath.Join(root, "src"), filepath.Join(root, "home")
	r := strings.NewReplacer("<JH>", jh, "<SRC>", src, "<HOME>", home)
	const tail = "; a program go run builds does not run from the checkout, so sync takes JHON_ROOT, then JHON_SOURCE, then the checkout it last installed from; `jhon sync` by name is the owner's: asked at the top level, refused to a sub-agent"
	for line, tree := range map[string]string{
		"JHON_ROOT=<JH> go run ./engine/cmd/jhon sync":                      jh,
		"JHON_ROOT=<HOME> JHON_SOURCE=<SRC> go run ./engine/cmd/jhon sync":  src,
		"JHON_ROOT= JHON_SOURCE=<SRC> go run ./engine/cmd/jhon sync":        src,
		"JHON_SOURCE=$S go run ./engine/cmd/jhon sync":                      "a tree the guard cannot read (JHON_SOURCE=$S)",
		"JHON_ROOT= JHON_SOURCE= HOME=<HOME> go run ./engine/cmd/jhon sync": filepath.Join(home, "dev", "jhon") + " (no checkout is recorded here)",
		// The release flow: one note, on the sync.
		"export JHON_SOURCE=<SRC>; go run ./engine/cmd/jhon test ./... && go run ./engine/cmd/jhon sync && go run ./engine/cmd/jhon publish": src,
		"cd <JH> && JHON_SOURCE=<SRC> timeout 900 go run ./engine/cmd/jhon sync":                                                             src,
	} {
		fs := Classify(r.Replace(line), ContextOf(jh))
		var notes []Finding
		for _, f := range fs {
			if f.Level == "note" {
				notes = append(notes, f)
			}
			if f.Level == "deny" || f.Level == "ask" {
				t.Errorf("%s: %+v, want no refusal or ask", line, f)
			}
		}
		want := "it builds and installs Jhon from " + r.Replace(tree) + tail
		if len(notes) != 1 || notes[0].What != "go run …/cmd/jhon sync" || notes[0].Why != want {
			t.Errorf("%s: notes %+v, want one: go run …/cmd/jhon sync: %s", line, notes, want)
		}
	}
	// Another module's sync, the help, and the other subcommands: no note.
	for _, c := range []struct{ line, cwd string }{
		{"go run ./cmd/jhon sync", oth},
		{"go run ./engine/cmd/jhon sync --help", jh},
		{"go run ./engine/cmd/jhon test ./...", jh},
		{"go run ./engine/cmd/jhon publish", jh},
		{"jhon sync", jh},
	} {
		for _, f := range Classify(c.line, ContextOf(c.cwd)) {
			if f.Level == "note" {
				t.Errorf("%s (in %s): %+v, want no note", c.line, filepath.Base(c.cwd), f)
			}
		}
	}
}
