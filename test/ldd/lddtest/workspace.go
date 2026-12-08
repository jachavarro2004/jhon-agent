package lddtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// WsFixture is a primary app (project p, change c, two slices, the second
// in lib) and a member lib that joined it (project a, whose test passes
// while a/a.go says good), each committed.
type WsFixture struct {
	App, Lib string
	Env      []string
}

const WsTasks = "## Slice 1: core\n\nDelivers: the core\n\n- [ ] core task\n\n## Slice 2: lib side\n\nRepo: lib\n\n- [ ] lib task\n"

func WorkspaceFixture(t *testing.T) WsFixture {
	t.Helper()
	dir := Temp(t)
	f := WsFixture{App: filepath.Join(dir, "app"), Lib: filepath.Join(dir, "lib"),
		Env: support.Env("XDG_STATE_HOME=" + filepath.Join(dir, "state"))}
	for _, p := range []string{f.App, f.Lib} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		support.GitRepo(t, p)
	}
	support.Write(t, f.App, map[string]string{
		"p/go.mod": "module example.com/p\n", "p/p.go": "package p\n",
		"ldd/config.yaml":        "test_command_override:\n  p: \"true\"\nworkspace:\n  lib: ../lib\n",
		"ldd/changes/c/tasks.md": WsTasks,
	})
	support.Write(t, f.Lib, map[string]string{
		"a/go.mod": "module example.com/a\n", "a/a.go": "package a // good\n",
		"ldd/config.yaml": "test_command_override:\n  a: \"grep -q good a.go\"\n",
	})
	Commit(t, f.App, "app")
	Commit(t, f.Lib, "lib")
	r := support.Jhon(t, f.Lib, f.Env, "workspace", "join", f.App)
	Equal(t, r.Code, 0, r.Out())
	return f
}

func (f WsFixture) Run(t *testing.T, dir string, args ...string) support.Result {
	t.Helper()
	return support.Jhon(t, dir, f.Env, args...)
}

// Record is the primary's execution record of change c.
func (f WsFixture) Record(t *testing.T) map[string]any {
	t.Helper()
	return Object(t, support.Read(t, filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json")))
}
