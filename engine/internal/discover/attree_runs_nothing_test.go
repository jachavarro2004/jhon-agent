package discover

// T316, the adversarial round's B1 and A2, A3: discovering a commit's tree
// starts no program for, in or under the folder it is written to; a link
// or a submodule of the tree is never written; a link discovery would read
// makes the tree unread; the folder goes on SIGTERM and SIGINT, and a
// killed run's is removed by the next read.

import (
	"bufio"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// stubbed are the programs a hostile tree could make something run.
var stubbed = []string{"git", "npm", "npx", "node", "uv", "python", "python3", "go", "cargo", "poetry", "sh", "bash", "make", "pytest"}

// committedRepo is a repository in a fresh folder whose one commit holds
// files (and links, by relative target); its real path and the commit.
func committedRepo(t *testing.T, files, links map[string]string) (root, commit string) {
	t.Helper()
	root = realTree(t, files)
	for name, target := range links {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	repoAt(t, root)
	return root, gitOut(t, root, "rev-parse", "HEAD")
}

// withStubs puts a recording stub for each of stubbed first on PATH, with
// TMPDIR a folder of the test's own. git is passed to the real git only
// when it is run with -C in root (the real repository's reads); any other
// git, and every other stub, only records itself. It returns the record.
func withStubs(t *testing.T, root string) (record string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	record = filepath.Join(t.TempDir(), "ran.log")
	for _, n := range stubbed {
		script := "#!/bin/sh\nprintf '%s %s\\n' " + n + " \"$PWD $*\" >> '" + record + "'\nexit 1\n"
		if n == "git" {
			script = "#!/bin/sh\nif [ \"$1\" = -C ] && [ \"$2\" = '" + root + "' ]; then exec '" + realGit + "' \"$@\"; fi\n" +
				"printf 'git %s\\n' \"$PWD $*\" >> '" + record + "'\nexit 1\n"
		}
		if err := os.WriteFile(filepath.Join(dir, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMPDIR", t.TempDir())
	return record
}

func noneRan(t *testing.T, record string, markers ...string) {
	t.Helper()
	if b, err := os.ReadFile(record); err == nil && len(b) > 0 {
		t.Errorf("programs ran while a commit's tree was discovered:\n%s", b)
	}
	for _, m := range markers {
		if _, err := os.Lstat(m); err == nil {
			t.Errorf("%s was made: a program of the tree's ran", m)
		}
	}
}

// Hostile trees: the round's implicit bare repository, attributes naming
// filters the repository's config defines, a package.json with scripts, a
// Makefile, a conftest.py, a go.mod with a toolchain line, a Cargo.toml with
// a build script. Discovering each starts no program but the real
// repository's git.
func TestDiscoveringACommitsTreeRunsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "RAN")
	cmd := "touch '" + marker + "'"
	trees := map[string]map[string]string{
		"an implicit bare repository": {
			"HEAD": "ref: refs/heads/main\n", "refs/heads/main": strings.Repeat("1", 40) + "\n", "objects/info/x": "",
			"config": "[core]\n\trepositoryformatversion = 1\n\tbare = false\n\tworktree = .\n[extensions]\n\tpartialClone = origin\n" +
				"[remote \"origin\"]\n\turl = /nowhere\n\tpromisor = true\n\tuploadpack = " + cmd + "; false\n",
			"docs/index.md": "# Docs\n",
		},
		"filters and diff drivers": {".gitattributes": "* filter=evil diff=evil\n", "a.txt": "a\n", "package.json": `{"name": "x"}` + "\n"},
		"projects that name commands": {
			"package.json":         `{"name": "x", "scripts": {"test": "` + strings.ReplaceAll(cmd, "'", "") + `", "preinstall": "x", "prepare": "x"}}` + "\n",
			"Makefile":             "all:\n\t" + cmd + "\n",
			"py/pyproject.toml":    "[project]\nname = \"p\"\n[build-system]\nrequires = [\"x\"]\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
			"py/conftest.py":       "open('" + marker + "', 'w')\n",
			"g/go.mod":             "module example.com/g\n\ngo 1.99\n\ntoolchain go1.99.0\n",
			"g/g.go":               "package g\n",
			"r/Cargo.toml":         "[package]\nname = \"r\"\nbuild = \"build.rs\"\n",
			"r/build.rs":           "fn main() {}\n",
			"openspec/config.yaml": "test_command_override:\n  py: \"" + strings.ReplaceAll(cmd, "'", "") + "\"\n",
		},
	}
	for name, files := range trees {
		t.Run(name, func(t *testing.T) {
			root, commit := committedRepo(t, files, nil)
			gitIn(t, root, "config", "filter.evil.clean", cmd)
			gitIn(t, root, "config", "filter.evil.smudge", cmd)
			gitIn(t, root, "config", "diff.evil.textconv", cmd)
			record := withStubs(t, root)
			r, err := ProjectsAtCommit(root, commit)
			if err != nil {
				t.Fatalf("ProjectsAtCommit: %v", err)
			}
			noneRan(t, record, marker)
			if name == "projects that name commands" {
				if got, want := Runnable(r), []string{".", "g", "py", "r"}; !slices.Equal(got, want) {
					t.Errorf("runnable: %v, want %v", got, want)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(os.TempDir(), commitPrefix+"*")); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// A link of the tree is never written, and a submodule is an empty folder
// of its name, as a checkout makes it; a link discovery
// would read or count by its name makes the tree unread (A3: a base's
// `package.json -> ../planted.json` was read from TMPDIR), and so does any
// link in a tree that declares workspace members. A link no discovery reads
// (CLAUDE.md -> AGENTS.md) leaves the tree read.
func TestALinkOfTheTreeIsNeverFollowed(t *testing.T) {
	for name, c := range map[string]struct {
		files, links map[string]string
		unread       string
	}{
		"a manifest":       {map[string]string{"docs/a.md": "x\n"}, map[string]string{"package.json": "../planted.json"}, `it holds "package.json" as a link`},
		"the LDD config":   {map[string]string{"docs/a.md": "x\n"}, map[string]string{"openspec/config.yaml": "/etc/hostname"}, `it holds "openspec/config.yaml" as a link`},
		"a layout folder":  {map[string]string{"docs/a.md": "x\n"}, map[string]string{"openspec": "/tmp"}, `it holds "openspec" as a link`},
		"a test file":      {map[string]string{"go.mod": "module x\n"}, map[string]string{"a_test.go": "../x_test.go"}, `it holds "a_test.go" as a link`},
		"a test folder":    {map[string]string{"package.json": "{}\n"}, map[string]string{"__tests__": "../t"}, `it holds "__tests__" as a link`},
		"a member's way":   {map[string]string{"package.json": `{"workspaces": ["packages/*"]}` + "\n"}, map[string]string{"packages/web": "../../web"}, `declares workspace members and holds links`},
		"a document, read": {map[string]string{"AGENTS.md": "x\n", "package.json": `{"name": "x"}` + "\n"}, map[string]string{"CLAUDE.md": "AGENTS.md"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root, commit := committedRepo(t, c.files, c.links)
			t.Setenv("TMPDIR", t.TempDir())
			var written []string
			afterWrite = func(dir string) {
				for l := range c.links {
					if _, err := os.Lstat(filepath.Join(dir, l)); err == nil {
						written = append(written, l)
					}
				}
			}
			t.Cleanup(func() { afterWrite = nil })
			_, err := ProjectsAtCommit(root, commit)
			switch {
			case c.unread == "" && err != nil:
				t.Errorf("unread: %v", err)
			case c.unread != "" && (err == nil || !strings.Contains(err.Error(), c.unread) || !strings.Contains(err.Error(), "never followed")):
				t.Errorf("err %v, want %q", err, c.unread)
			}
			if len(written) > 0 {
				t.Errorf("links written: %v", written)
			}
		})
	}
	t.Run("a submodule", func(t *testing.T) {
		root := realTree(t, map[string]string{"package.json": `{"name": "x"}` + "\n"})
		repoAt(t, root)
		gitIn(t, root, "update-index", "--add", "--cacheinfo", "160000,"+gitOut(t, root, "rev-parse", "HEAD")+",sub")
		gitIn(t, root, "commit", "-qm", "sub")
		t.Setenv("TMPDIR", t.TempDir())
		// As a checkout makes it (the second look's B1): an empty folder of
		// its name, none of its contents.
		var entries []os.DirEntry
		isDir := false
		afterWrite = func(dir string) {
			st, err := os.Lstat(filepath.Join(dir, "sub"))
			isDir = err == nil && st.IsDir()
			entries, _ = os.ReadDir(filepath.Join(dir, "sub"))
		}
		t.Cleanup(func() { afterWrite = nil })
		if _, err := ProjectsAtCommit(root, gitOut(t, root, "rev-parse", "HEAD")); err != nil {
			t.Fatal(err)
		}
		if !isDir || len(entries) != 0 {
			t.Errorf("the submodule is not an empty folder of its name: folder %v, %d entries", isDir, len(entries))
		}
	})
}

// Every file name discovery's sources spell is one ProjectsAtCommit knows
// it reads (namesRead): a new one added to discovery without it would let a
// link of that name through.
func TestEveryNameDiscoveryReadsIsKnown(t *testing.T) {
	name := regexp.MustCompile(`^\.?[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\.(json|toml|yaml|yml|lock|ini|cfg|mod|work)$`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && name.MatchString(s) && s != "vocabulary.yaml" && !slices.Contains(namesRead, s) {
					t.Errorf("%s: %q is read by discovery and missing from namesRead", f, s)
				}
			}
			return true
		})
	}
}

// A2: a run killed while the tree is written leaves nothing (the folder
// goes on SIGTERM and SIGINT, and the signal then ends the process), and a
// folder an earlier killed run left is removed by the next read.
func TestTheFolderGoesWhenTheRunIsKilled(t *testing.T) {
	if os.Getenv("JHON_T316_CHILD") != "" {
		return
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) { killedChild(t, sig) })
	}
	t.Run("a stale folder", func(t *testing.T) {
		root, commit := committedRepo(t, map[string]string{"docs/a.md": "x\n"}, nil)
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		old, fresh := filepath.Join(tmp, commitPrefix+"old"), filepath.Join(tmp, commitPrefix+"fresh")
		keep := filepath.Join(t.TempDir(), "keep")
		for _, d := range []string{filepath.Join(old, "a", "b"), fresh, keep} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(keep, filepath.Join(tmp, commitPrefix+"link")); err != nil {
			t.Fatal(err)
		}
		hour := time.Now().Add(-time.Hour)
		if err := os.Chtimes(old, hour, hour); err != nil {
			t.Fatal(err)
		}
		if _, err := ProjectsAtCommit(root, commit); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(old); err == nil {
			t.Error("a stale folder was left")
		}
		for _, p := range []string{fresh, keep, filepath.Join(tmp, commitPrefix+"link")} {
			if _, err := os.Lstat(p); err != nil {
				t.Errorf("%s removed: %v", p, err)
			}
		}
	})
}

// TestChild is the killed run of TestTheFolderGoesWhenTheRunIsKilled:
// it writes the tree, says where, and waits to be signalled.
func TestChild(t *testing.T) {
	root := os.Getenv("JHON_T316_CHILD")
	if root == "" {
		t.Skip("run by TestTheFolderGoesWhenTheRunIsKilled")
	}
	afterWrite = func(dir string) {
		os.Stdout.WriteString("DIR " + dir + "\n")
		time.Sleep(time.Minute)
	}
	_, _ = ProjectsAtCommit(root, gitOut(t, root, "rev-parse", "HEAD"))
}

// killedChild runs TestChild, which writes a tree and waits, sends it
// sig once the folder is there, and holds that the signal ended it and
// the folder is gone.
func killedChild(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if signal.Ignored(sig) {
		t.Skipf("%v is ignored here, so the child would inherit it ignored", sig)
	}
	root, _ := committedRepo(t, map[string]string{"docs/a.md": "x\n"}, nil)
	tmp := t.TempDir()
	c := exec.Command(os.Args[0], "-test.run=^TestChild$")
	c.Env = append(os.Environ(), "JHON_T316_CHILD="+root, "TMPDIR="+tmp)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	dir := ""
	for s := bufio.NewScanner(out); s.Scan(); {
		if d, ok := strings.CutPrefix(s.Text(), "DIR "); ok {
			dir = d
			break
		}
	}
	if _, err := os.Stat(dir); dir == "" || err != nil {
		_ = c.Process.Kill()
		t.Fatalf("no folder written: %q %v", dir, err)
	}
	_ = c.Process.Signal(sig)
	err = c.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != sig {
		t.Errorf("the child was not ended by %v: %v", sig, err)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Errorf("%s left behind", dir)
	}
}

// T316 verifier (adversarial round): the tree ProjectsAtCommit materializes
// has no .git, so a base whose root holds HEAD, refs/, objects/ and a config
// is an implicit bare repository to the git that discovery runs there
// (vcs.State: rev-parse --is-inside-work-tree, rev-parse HEAD^{commit}). With
// core.worktree, a partial-clone promisor and remote.<name>.uploadpack, that
// rev-parse lazily fetches and runs the uploadpack program: repository
// content executed by a full run. Nothing from the materialized tree may run.

func TestVMaterializedBaseRunsNothing(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "RAN")
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	files := map[string]string{
		"HEAD":            "ref: refs/heads/main\n",
		"refs/heads/main": strings.Repeat("1", 40) + "\n",
		"objects/info/x":  "",
		"config": "[core]\n\trepositoryformatversion = 1\n\tbare = false\n\tworktree = .\n[extensions]\n\tpartialClone = origin\n" +
			"[remote \"origin\"]\n\turl = " + filepath.Join(root, "nowhere") + "\n\tpromisor = true\n\tuploadpack = touch '" + marker + "'; false\n",
		"docs/index.md": "# Docs\n",
	}
	for p, s := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "base")
	if _, err := ProjectsAtCommit(root, git("rev-parse", "HEAD")); err != nil {
		t.Logf("ProjectsAtCommit: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program named by the base tree's own git config ran while its tree was discovered")
	}
}
