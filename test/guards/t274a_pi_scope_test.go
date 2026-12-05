package guards

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT274aPiAskScope(t *testing.T) {
	w := newWSSet(t)
	folder := filepath.Join(w.other, "src")
	loose := mkdir(t, filepath.Join(w.scratch, "loose"))
	outside := map[string]any{"file_path": filepath.Join(folder, "new.txt")}
	insideLoose := map[string]any{"file_path": filepath.Join(loose, "new.txt")}
	always := func(root, folder, owner string) map[string]any {
		a := map[string]any{"root": root, "owner": owner}
		if folder != "" {
			a["folder"] = folder
		}
		return a
	}
	projectScope := func(cls, timed, root string) map[string]any {
		s := map[string]any{"class": cls, "always": always(root, "", "`jhon grant "+cls+" --always --root "+root+"`")}
		if timed != "" {
			s["timedRoot"] = timed
		}
		return s
	}
	writeScope := map[string]any{"class": "outside-write", "timedRoot": w.lib,
		"always": always(w.app, folder, "`jhon grant outside-write --always --root "+w.app+" --folder "+folder+"`")}
	for _, c := range []struct {
		name, cwd, tool, reason string
		input                   map[string]any
		want                    map[string]any
	}{
		{"workspace member", w.lib, "Bash", "push: git push", cmd("git push"), projectScope("push", w.lib, w.app)},
		{"explicit other repo", w.app, "Bash", "push: git push", cmd("git -C " + w.other + " push"), projectScope("push", "", w.other)},
		{"never always destroy", w.app, "Bash", "destroy: git reset --hard (it discards uncommitted work)", cmd("git reset --hard"), map[string]any{"class": "destroy", "timedRoot": w.app}},
		{"never always publish", w.app, "Bash", "", cmd("npm publish"), map[string]any{"class": "publish", "timedRoot": w.app}},
		{"never always deploy", w.app, "Bash", "", cmd("kubectl apply -f x.yml"), map[string]any{"class": "deploy", "timedRoot": w.app}},
		{"mixed roots", w.app, "Bash", "", cmd("git push; git -C " + w.other + " push"), nil},
		{"mixed classes", w.app, "Bash", "", cmd("git push; git reset --hard"), nil},
		{"unresolved root", w.app, "Bash", "", cmd(`git -C "$REPO" push`), nil},
		{"write", w.lib, "Write", "", outside, writeScope},
		{"edit", w.lib, "Edit", "", outside, writeScope},
		{"session folder", loose, "Write", "", insideLoose, map[string]any{"class": "outside-write", "sessionFolder": loose}},
		{"outside session folder", loose, "Write", "", outside, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := piPayload(map[string]any{"tool_name": c.tool, "tool_input": c.input, "permission_mode": "default", "cwd": c.cwd, "session_id": "s"})
			r := hook(t, w.env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git"}, p)
			code(t, r, 0, c.name)
			equalStr(t, r.Stderr, "", "stderr")
			reason := askedWhy(t, r.Stdout, c.name)
			if c.reason != "" {
				equalStr(t, reason, c.reason, "owner's question")
			}
			var got struct {
				Output struct {
					Scope map[string]any `json:"jhonAskScope"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal([]byte(r.Stdout), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Output.Scope, c.want) {
				t.Errorf("scope = %#v; want %#v", got.Output.Scope, c.want)
			}
		})
	}
	r := support.Jhon(t, w.app, w.env, "grant", "--list")
	code(t, r, 0, "list after asking")
	equalStr(t, r.Stdout, "no grants\n", "asking does not grant")
	equalStr(t, r.Stderr, "", "list stderr")
}
