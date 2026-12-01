package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeJhon is a script answering what guarddiff asks a jhon binary: the
// matchers, `mode`, and a hook call. With refuse set, safety-guard refuses
// every Bash command holding "rm -rf"; every other call is allowed.
func fakeJhon(t *testing.T, dir, name string, refuse bool) string {
	t.Helper()
	judge := `cat >/dev/null; exit 0`
	if refuse {
		judge = `if [ "$5" = safety-guard ] && grep -q 'rm -rf'; then echo 'safety-guard: refused: it deletes' >&2; exit 2; fi; exit 0`
	}
	script := `#!/bin/sh
case "$1 $2 $3" in
"hook pre-tool --matchers") printf 'safety-guard\tBash\nvcs-guard\tWrite\nframework-guard\tWrite|Bash\nsecrets-guard\tRead\nscope-guard\tWrite|Bash\nroute-guard\tWrite|Bash\n'; exit 0 ;;
"mode "*) exit 0 ;;
esac
` + judge + "\n"
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func runDiff(t *testing.T, allow string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	lines := filepath.Join(dir, "lines")
	files := map[string]string{
		"lines/set.tsv":                        "# place\tfixture\tcaller\ttool\tinput\tsource\nfolder\tnone\ttop-default\tBash\t\"rm -rf build\"\tt\nfolder\tnone\ttop-default\tBash\t\"ls\"\tt\n",
		"lines/trees.txt":                      "-- all proj/README --\nhi\n",
		"allow.tsv":                            allow,
		"root/prose/contracts/vocabulary.yaml": "vcs_dirs: [.git, .hg]\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old, new := fakeJhon(t, dir, "old", false), fakeJhon(t, dir, "new", true)
	root := filepath.Join(dir, "root")
	var out, errs bytes.Buffer
	code := run([]string{"--old", old, "--new", new, "--old-root", root, "--new-root", root, "--lines", lines,
		"--allow", filepath.Join(dir, "allow.tsv"), "--scratch", dir}, &out, &errs)
	return code, out.String(), errs.String()
}

func TestChangedVerdictOffTheAllowListFails(t *testing.T) {
	code, out, errs := runDiff(t, "# id\tguard\told\tnew\twhy\n")
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s%s", code, out, errs)
	}
	want := "set.tsv:2@folder/top-default\tsafety-guard\tallow -> refuse\tNOT ALLOWED\tsafety-guard: refused: it deletes\n"
	if !strings.Contains(out, want) {
		t.Errorf("no changed verdict line %q in:\n%s", want, out)
	}
	if !strings.Contains(out, "guarddiff: 2 lines, 1 changed verdict (0 allowed, 1 not on the allow list)\n") {
		t.Errorf("no count in:\n%s", out)
	}
}

func TestChangedVerdictOnTheAllowListPasses(t *testing.T) {
	code, out, errs := runDiff(t, "set.tsv:2@folder/top-default\tsafety-guard\tallow\trefuse\tT0: rm is judged now\n")
	if code != 0 {
		t.Fatalf("exit %d, want 0: %s%s", code, out, errs)
	}
	if !strings.Contains(out, "set.tsv:2@folder/top-default\tsafety-guard\tallow -> refuse\tallowed\t") ||
		!strings.Contains(out, "guarddiff: 2 lines, 1 changed verdict (1 allowed, 0 not on the allow list)\n") {
		t.Errorf("output:\n%s", out)
	}
}

// An inspector line (T271) runs a Prism facet's guards, inspect-guard first
// with its tree's inspect_allow, and only when named: `*` keeps the three
// callers.
func TestInspectorRunsInspectGuardWithItsTreesForms(t *testing.T) {
	dir := t.TempDir()
	fake := func(name, judge string) string {
		p := filepath.Join(dir, name)
		script := "#!/bin/sh\ncase \"$1 $2 $3\" in\n\"hook pre-tool --matchers\") printf 'inspect-guard\\tBash\\nsafety-guard\\tBash\\n'; exit 0 ;;\nesac\n" + judge + "\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The new binary refuses when inspect-guard comes first with the tree's first form.
	new := fake("new", `cat >/dev/null; if [ "$5" = inspect-guard ] && [ "$6" = "codegraph callers" ]; then echo 'inspect-guard: refused' >&2; exit 2; fi; exit 0`)
	old := fake("old", `cat >/dev/null; exit 0`)
	files := map[string]string{
		"lines/set.tsv":                        "folder\tnone\tinspector\tBash\t\"ls\"\tt\nfolder\tnone\t*\tBash\t\"ls\"\tt\n",
		"lines/trees.txt":                      "-- all proj/README --\nhi\n",
		"root/prose/contracts/vocabulary.yaml": "vcs_dirs: [.git]\n",
		"root/prose/agents.yaml":               "inspect_allow: [codegraph callers, jhon review freeze]\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(dir, "root")
	var out, errs bytes.Buffer
	code := run([]string{"--old", old, "--new", new, "--old-root", root, "--new-root", root, "--lines", filepath.Join(dir, "lines"), "--scratch", dir}, &out, &errs)
	if code != 1 || !strings.Contains(out.String(), "set.tsv:1@folder/inspector\tinspect-guard\tallow -> refuse\tNOT ALLOWED") {
		t.Errorf("exit %d: %s%s", code, out.String(), errs.String())
	}
	if !strings.Contains(out.String(), "guarddiff: 4 lines, 1 changed verdict ") {
		t.Errorf("want the inspector line and the three callers of `*`, only inspect-guard's verdict changed: %s", out.String())
	}
}

// The checked-in set reads, and its fuzz file is the generator's output.
func TestCheckedInSet(t *testing.T) {
	dir := filepath.Join("..", "..", "test", "guards", "corpus")
	lines, err := loadLines(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) < 4000 {
		t.Errorf("%d lines, want the corpus, the matrix, the rows and the fuzz set", len(lines))
	}
	got, err := os.ReadFile(filepath.Join(dir, "fuzz.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != fuzzTSV() {
		t.Error("test/guards/corpus/fuzz.tsv is not the generator's output: run go run ./tools/guarddiff gen-fuzz")
	}
}

// T317: --texts also compares each answer's whole text (a refusal's stderr,
// an ask's reason) where the verdicts agree, and fails on one that differs:
// guarddiff's own count compares verdicts only.
func TestTextsComparesTheWholeAnswer(t *testing.T) {
	dir := t.TempDir()
	lines := filepath.Join(dir, "lines")
	for name, body := range map[string]string{
		"lines/set.tsv":                        "# place\tfixture\tcaller\ttool\tinput\tsource\nfolder\tnone\ttop-default\tBash\t\"rm -rf build\"\tt\nfolder\tnone\ttop-default\tBash\t\"rm -rf out\"\tt\n",
		"lines/trees.txt":                      "-- all proj/README --\nhi\n",
		"root/prose/contracts/vocabulary.yaml": "vcs_dirs: [.git, .hg]\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fake := func(name, second string) string {
		script := "#!/bin/sh\ncase \"$1 $2 $3\" in\n\"hook pre-tool --matchers\") printf 'safety-guard\\tBash\\n'; exit 0 ;;\n\"mode \"*) exit 0 ;;\nesac\n" +
			"if grep -q build; then printf 'safety-guard: it deletes build\\nsecond line\\n' >&2; else printf 'safety-guard: it deletes\\n" + second + "\\n' >&2; fi; exit 2\n"
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old, new := fake("old", "same"), fake("new", "other")
	root := filepath.Join(dir, "root")
	var out, errs bytes.Buffer
	code := run([]string{"--old", old, "--new", new, "--old-root", root, "--new-root", root, "--lines", lines, "--scratch", dir, "--texts"}, &out, &errs)
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s%s", code, out.String(), errs.String())
	}
	if want := "set.tsv:3@folder/top-default\tsafety-guard\trefuse\tTEXT CHANGED\t\"safety-guard: it deletes\\nsame\\n\" -> \"safety-guard: it deletes\\nother\\n\"\n"; !strings.Contains(out.String(), want) {
		t.Errorf("no changed text line %q in:\n%s", want, out.String())
	}
	if strings.Contains(out.String(), "set.tsv:2@") {
		t.Errorf("a text that did not change is listed:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "guarddiff: 1 changed text of 2 answers with the same verdict\n") {
		t.Errorf("no count in:\n%s", out.String())
	}
}
