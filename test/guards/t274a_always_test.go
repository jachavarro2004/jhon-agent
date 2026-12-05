// T274a (L222, S6, S7, S10, S11, S12): "always" is one of the owner's
// answers to an ask. It authorizes the class in this project (its
// worktrees and the members of its workspace), until the owner revokes it;
// a write outside the project stays per folder. destroy, publish and deploy
// are never always, by any path. Only the owner's `jhon grant` creates one:
// an agent's is refused like every grant. Under Claude Code the dialog is
// Claude Code's own, so the ask's text names the command for "always".

package guards

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// withAlways is ask as Claude Code gets it in a project (T274a): followed by
// the line that names the owner's command for "always", for the classes of
// of (space-separated) in this project or, when of is an absolute path,
// for the writes in that folder.
func withAlways(ask, of string) string {
	part := "`jhon grant " + of + " --always` (" + strings.ReplaceAll(of, " ", ", ") + " in this project)"
	if filepath.IsAbs(of) {
		part = "`jhon grant outside-write --always --folder " + of + "` (writes in " + of + ")"
	}
	return ask + "\nalways, until the owner revokes it: " + part
}

// piPayload is a top-level call as pi's shell sends it: Claude Code's
// payload with the field that says the call is pi's (shell/lib/guards.ts).
func piPayload(payload map[string]any) map[string]any {
	return with(payload, "jhon_runtime", "pi")
}

// wsPush is a top-level `git push` in cwd and whether it was asked.
func (w wsSet) pushAsked(t *testing.T, cwd string) bool {
	t.Helper()
	r := w.call(t, true, cwd, "Bash", cmd("git push"))
	code(t, r, 0, "git push in "+cwd)
	d, _, _ := decision(t, r.Stdout)
	return d == "ask"
}

// worktreeOf adds a linked worktree of repo beside the scratch folders.
func worktreeOf(t *testing.T, repo, at string) string {
	t.Helper()
	support.Git(t, repo, "worktree", "add", "-q", "-b", "wt-"+filepath.Base(at), at)
	real, err := filepath.EvalSymlinks(at)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// "always" covers the class in this project: the main checkout, a linked
// worktree and a joined member alike, until revoked; never another class,
// a sibling that is no member, or another repository.
func TestT274aAlwaysCoversTheClassInThisProjectUntilRevoked(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	wt := worktreeOf(t, w.app, filepath.Join(w.scratch, "app-wt"))
	for _, cwd := range []string{w.app, wt, w.lib, w.site, w.other} {
		if !w.pushAsked(t, cwd) {
			t.Fatalf("git push in %s is not asked before any grant", cwd)
		}
	}
	r := support.Jhon(t, w.lib, w.env, "grant", "push", "--always")
	code(t, r, 0, "jhon grant push --always in the member")
	equalStr(t, r.Stdout, "granted push always for "+w.app+" (until revoked)\n", "the grant names the project, the primary")
	for _, cwd := range []string{w.app, wt, w.lib} {
		if w.pushAsked(t, cwd) {
			t.Errorf("git push in %s is still asked under push always", cwd)
		}
		// A sub-agent's push passes as under any grant of the owner's.
		code(t, w.call(t, false, cwd, "Bash", cmd("git push")), 0, "a sub-agent's git push in "+cwd)
	}
	for _, cwd := range []string{w.site, w.other} {
		if !w.pushAsked(t, cwd) {
			t.Errorf("git push in %s, outside the project, is not asked", cwd)
		}
	}
	if r := w.call(t, true, w.app, "Bash", cmd("gh pr merge 1 --squash")); !strings.HasPrefix(askedWhy(t, r.Stdout, "gh pr merge"), "gh-write: ") {
		t.Errorf("push always covers gh-write: %s", r.Stdout)
	}
	r = support.Jhon(t, wt, w.env, "grant", "--revoke", "push", "--always")
	code(t, r, 0, "jhon grant --revoke push --always in the worktree")
	equalStr(t, r.Stdout, "revoked push always for "+w.app+"\n", "the revocation")
	for _, cwd := range []string{w.app, w.lib} {
		if !w.pushAsked(t, cwd) {
			t.Errorf("git push in %s is not asked after the revocation", cwd)
		}
	}
}

// destroy, publish and deploy are never always: the command refuses, says
// what is offered instead, and writes nothing, alone or beside a class
// that admits it.
func TestT274aNeverAlwaysForDestroyPublishDeploy(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	grants := filepath.Join(w.state, "jhon", "grants")
	for _, cls := range []string{"destroy", "publish", "deploy"} {
		for _, args := range [][]string{{cls, "--always"}, {"push", cls, "--always"}, {"--always", cls}} {
			r := support.Jhon(t, w.app, w.env, append([]string{"grant"}, args...)...)
			code(t, r, 2, strings.Join(args, " "))
			want := "jhon grant: " + cls + " is never granted always (the owner's rule: destroy, publish and deploy are asked each time): answer its ask once, or grant it for a while with `jhon grant " + cls + " --for 30m`\n"
			if !strings.HasPrefix(r.Stderr, want) {
				t.Errorf("%s: stderr\n %q\nwant the prefix\n %q", strings.Join(args, " "), r.Stderr, want)
			}
		}
	}
	if exists(grants) {
		t.Error("a refused always wrote the grants folder")
	}
	r := support.Jhon(t, w.app, w.env, "grant", "--list")
	equalStr(t, r.Stdout, "no grants\n", "--list after the refusals")
}

// A write outside the project stays per folder (S6): outside-write always
// needs --folder, covers writes under that folder from this project (a
// member included), and nothing else; --folder goes with outside-write
// --always alone.
func TestT274aOutsideWriteAlwaysIsPerFolder(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	folder := filepath.Join(w.other, "src")
	in, beside := filepath.Join(folder, "b.py"), filepath.Join(w.other, "c.txt")
	write := func(p string) map[string]any { return map[string]any{"file_path": p, "content": "y\n"} }
	for _, args := range [][]string{
		{"outside-write", "--always"},
		{"push", "--always", "--folder", folder},
		{"outside-write", "--folder", folder},
		{"outside-write", "--always", "--folder", "/"},
		{"outside-write", "--always", "--folder", filepath.Join(w.state, "jhon")},
		{"outside-write", "--always", "--folder", folder, "--for", "1h"},
		{"outside-write", "--always", "--folder", folder, "--session", "s1"},
	} {
		code(t, support.Jhon(t, w.app, w.env, append([]string{"grant"}, args...)...), 2, strings.Join(args, " "))
	}
	r := support.Jhon(t, w.app, w.env, "grant", "outside-write", "--always")
	matches(t, r.Stderr, regexp.QuoteMeta("outside-write always is per folder: name it with --folder <path>"), "no --folder")
	r = support.Jhon(t, w.app, w.env, "grant", "outside-write", "--always", "--folder", folder)
	code(t, r, 0, "outside-write --always --folder")
	equalStr(t, r.Stdout, "granted outside-write always for "+w.app+": writes in "+folder+" (until revoked)\n", "the grant")
	for _, cwd := range []string{w.app, w.lib} {
		r := w.call(t, true, cwd, "Write", write(in))
		code(t, r, 0, "Write in the folder from "+cwd)
		noDecision(t, r.Stdout, "Write in the folder from "+cwd)
		r = w.call(t, true, cwd, "Write", write(beside))
		if !strings.HasPrefix(askedWhy(t, r.Stdout, "Write beside the folder"), "outside-write: ") {
			t.Errorf("a write beside the folder from %s is not asked: %s", cwd, r.Stdout)
		}
	}
	// A sibling that is no member is another project.
	if r := w.call(t, true, w.site, "Write", write(in)); !strings.HasPrefix(askedWhy(t, r.Stdout, "Write from site"), "outside-write: ") {
		t.Errorf("a write in the folder from another project is not asked: %s", r.Stdout)
	}
	// A link in the folder that leads out of it lends nothing.
	symlink(t, w.web, filepath.Join(folder, "out"))
	if r := w.call(t, true, w.app, "Write", write(filepath.Join(folder, "out", "d.txt"))); !strings.HasPrefix(askedWhy(t, r.Stdout, "Write through a link"), "outside-write: ") {
		t.Errorf("a write through a link out of the folder is not asked: %s", r.Stdout)
	}
	code(t, support.Jhon(t, w.app, w.env, "grant", "--revoke", "outside-write", "--always", "--folder", folder), 0, "revoke")
	if r := w.call(t, true, w.app, "Write", write(in)); !strings.HasPrefix(askedWhy(t, r.Stdout, "Write after the revocation"), "outside-write: ") {
		t.Errorf("a write in the folder is not asked after the revocation: %s", r.Stdout)
	}
}

// `jhon grant --list` lists every always beside the grants for a while;
// --json carries them apart, under "always", so a grant's live/expiry
// reader never mistakes one for a grant for a while.
func TestT274aListShowsAlways(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	folder := filepath.Join(w.other, "src")
	code(t, support.Jhon(t, w.app, w.env, "grant", "push", "gh-write", "--always"), 0, "push gh-write --always")
	code(t, support.Jhon(t, w.app, w.env, "grant", "outside-write", "--always", "--folder", folder), 0, "outside-write --always")
	code(t, support.Jhon(t, w.app, w.env, "grant", "remote", "--for", "1h"), 0, "remote --for 1h")
	r := support.Jhon(t, w.app, w.env, "grant", "--list")
	code(t, r, 0, "--list")
	for _, re := range []string{
		`(?m)^remote\s+` + regexp.QuoteMeta(w.app) + `  live until `,
		`(?m)^push\s+` + regexp.QuoteMeta(w.app) + `  always \(until revoked\)$`,
		`(?m)^gh-write\s+` + regexp.QuoteMeta(w.app) + `  always \(until revoked\)$`,
		`(?m)^outside-write\s+` + regexp.QuoteMeta(w.app) + `  always, writes in ` + regexp.QuoteMeta(folder) + ` \(until revoked\)$`,
	} {
		matches(t, r.Stdout, re, "--list")
	}
	r = support.Jhon(t, w.app, w.env, "grant", "--list", "--json")
	code(t, r, 0, "--list --json")
	var j struct {
		Grants []struct{ Class string } `json:"grants"`
		Always []struct {
			Class, Root, Folder string
		} `json:"always"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &j); err != nil {
		t.Fatalf("--list --json: %v: %s", err, r.Stdout)
	}
	if len(j.Grants) != 1 || j.Grants[0].Class != "remote" {
		t.Errorf("grants = %+v; want only remote", j.Grants)
	}
	got := map[string]string{}
	for _, a := range j.Always {
		if a.Root != w.app {
			t.Errorf("always %+v names another root", a)
		}
		got[a.Class] = a.Folder
	}
	if len(got) != 3 || got["push"] != "" || got["gh-write"] != "" || got["outside-write"] != folder {
		t.Errorf("always = %+v", j.Always)
	}
}

// No agent grants itself "always" (S10): the new forms are refused as
// every grant is, in every option order, from the top level and from a
// sub-agent; so is a write into the store.
func TestT274aNoAgentGrantsAlways(t *testing.T) {
	t.Parallel()
	repo, state, env := ownerFixture(t, "normal")
	for _, c := range []string{
		"jhon grant push --always",
		"jhon grant --always push",
		"jhon grant --always --root . push",
		"jhon grant --revoke push --always",
		"jhon grant --always --revoke push",
		"jhon grant outside-write --always --folder /var/tmp",
		"jhon grant --folder /var/tmp --always outside-write",
		"jhon grant --session s1 outside-write",
		"sh -c 'jhon grant --always push'",
		// jhon by another name: a copy, go run, a shell, env, xargs (the verify round's B1).
		"/tmp/x grant --always push",
		"/tmp/x grant --root . --always push",
		"/tmp/x grant --folder /var/tmp --always outside-write",
		"go run ./engine/cmd/jhon grant --always push",
		"sh -c '/tmp/x grant --always --folder /var/tmp outside-write'",
		"env /tmp/x grant --always gh-write",
		"echo push | xargs /tmp/x grant --always",
		"jhon grant --always=true push",
		"jhon grant -- push",
		"echo '{}' > " + filepath.Join(state, "jhon", "grants", "always", "k.json"),
		"echo '{}' > $XDG_STATE_HOME/jhon/grants/always/k.json",
	} {
		for _, caller := range []string{"top-default", "top-bypass", "subagent"} {
			code(t, ownerCall(t, env, repo, caller, c), 2, caller+": "+c)
		}
	}
	if exists(filepath.Join(state, "jhon", "grants")) {
		t.Error("a refused call wrote the grants folder")
	}
}

// Under Claude Code the dialog is its own: the ask's text names, in one
// line after the ask, the command the owner runs for "always", only for
// the classes that admit it, and names the ones that never do.
func TestT274aAskNamesTheCommandForAlways(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	always := func(r support.Result, label string) string {
		t.Helper()
		lines := strings.Split(askedWhy(t, r.Stdout, label), "\n")
		if len(lines) != 2 {
			t.Errorf("%s: the ask is not one line and the always line: %q", label, lines)
			return ""
		}
		return lines[1]
	}
	equalStr(t, always(w.call(t, true, w.app, "Bash", cmd("git push")), "git push"),
		"always, until the owner revokes it: `jhon grant push --always` (push in this project)", "git push in the project")
	equalStr(t, always(w.call(t, true, w.lib, "Bash", cmd("git push")), "git push in the member"),
		"always, until the owner revokes it: `jhon grant push --always` (push in this project)", "git push in the member")
	equalStr(t, always(w.call(t, true, w.app, "Bash", cmd("git -C "+w.other+" push")), "git -C other push"),
		"always, until the owner revokes it: `jhon grant push --always --root "+w.other+"` (push in "+w.other+")", "a push of another repository")
	equalStr(t, always(w.call(t, true, w.app, "Write", map[string]any{"file_path": filepath.Join(w.other, "src", "n.py"), "content": "y\n"}), "Write outside"),
		"always, until the owner revokes it: `jhon grant outside-write --always --folder "+filepath.Join(w.other, "src")+"` (writes in "+filepath.Join(w.other, "src")+")", "a write outside the project")
	equalStr(t, always(w.call(t, true, w.app, "Bash", cmd("git push && npm publish")), "push and publish"),
		"always, until the owner revokes it: `jhon grant push --always` (push in this project). publish is never always: it is asked each time", "push and publish")
	// A class that never admits it alone: the ask is as it was.
	if why := askedWhy(t, w.call(t, true, w.app, "Bash", cmd("npm publish")).Stdout, "npm publish"); strings.Contains(why, "\n") || strings.Contains(why, "--always") {
		t.Errorf("an ask of publish alone offers always: %q", why)
	}
}

// The always line is Claude Code's alone: Pi receives the reason and
// optional structured scope separately, for every asking guard (safety-guard
// on a class and on a line the sandbox would open a folder for, vcs-guard
// on a write outside the project).
func TestT274aOnlyClaudeCodeGetsTheAlwaysLine(t *testing.T) {
	t.Parallel()
	w := newWSSet(t)
	call := func(pi bool, tool string, input map[string]any) support.Result {
		t.Helper()
		payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input, "cwd": w.app, "session_id": "s", "permission_mode": "default"}
		if pi {
			payload = piPayload(payload)
		}
		return hook(t, w.env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git", "secrets-guard"}, payload)
	}
	folder := filepath.Join(w.other, "src")
	for _, c := range []struct {
		label, tool, ask, of string
		input                map[string]any
	}{
		{"safety-guard: git push", "Bash", "push: git push", "push", cmd("git push")},
		{"vcs-guard: Write outside", "Write", "outside-write: Write of " + filepath.Join(folder, "n.py") + " lands outside the project (" + w.app + ") and the scratch roots", folder,
			map[string]any{"file_path": filepath.Join(folder, "n.py"), "content": "y\n"}},
	} {
		equalStr(t, askedWhy(t, call(false, c.tool, c.input).Stdout, c.label), withAlways(c.ask, c.of), c.label+" (Claude Code)")
		equalStr(t, askedWhy(t, call(true, c.tool, c.input).Stdout, c.label), c.ask, c.label+" (pi)")
	}
	// safety-guard's ask of a line the sandbox opens a folder for.
	o := newOpenTree(t)
	env := o.env(t, "on")
	line := o.expand("echo x > <MEDIA>/a.txt")
	ask := "outside-write: > " + o.media + "/a.txt writes outside the session's working set, into " + o.media
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(line), "cwd": o.proj, "session_id": "s", "permission_mode": "default"}
	equalStr(t, answer(t, hook(t, env, "pre-tool", piGuards, payload))["permissionDecisionReason"].(string), withAlways(ask, o.media), "a sandbox opening (Claude Code)")
	pi := answer(t, hook(t, env, "pre-tool", piGuards, piPayload(payload)))
	equalStr(t, pi["permissionDecisionReason"].(string), ask, "a sandbox opening (pi)")
	scope, _ := json.Marshal(pi["jhonAskScope"])
	equalStr(t, string(scope), `{"always":{"folder":"`+o.media+`","owner":"`+"`jhon grant outside-write --always --root "+o.proj+" --folder "+o.media+"`"+`","root":"`+o.proj+`"},"class":"outside-write","timedRoot":"`+o.proj+`"}`, "scope of a sandbox opening (pi)")
}

// "Always" for outside-write is never offered or accepted for a folder the
// hard line covers (S10): /, the home and above, another user's home, the
// system's folders, jhon's state, a credentials or configuration folder
// (the sandbox's own fence, which the guards' openings use); the refusal
// says why and what is offered instead (S11), and the ask names no
// --folder for such a folder.
func TestT274aOutsideWriteAlwaysNeverForTheHardLine(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	// The user's runtime directory (the session's sockets), and the folder that holds it (the verify round's B2).
	runtime := mkdir(t, filepath.Join(o.root, "rt", "run"))
	env := append(o.env(t, "off"), "XDG_RUNTIME_DIR="+runtime)
	mkdir(t, filepath.Join(o.home, ".ssh"))
	mkdir(t, filepath.Join(o.state, "jhon"))
	refused := []string{"/", o.home, o.root, "/etc", "/usr/lib", "/var", "/var/log", "/dev", "/run", "/run/user", runtime, filepath.Dir(runtime),
		filepath.Join(o.home, ".ssh"), filepath.Join(o.home, ".config"), filepath.Join(o.home, ".config", "fish"), filepath.Join(o.state, "jhon"),
		o.proj, filepath.Join(o.proj, "src")}
	if entries, err := os.ReadDir("/home"); err == nil {
		for _, e := range entries {
			if d := filepath.Join("/home", e.Name()); e.IsDir() && d != o.home {
				refused = append(refused, d)
				break
			}
		}
	}
	for _, f := range refused {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		r := support.Jhon(t, o.proj, env, "grant", "outside-write", "--always", "--folder", f)
		code(t, r, 2, "--folder "+f)
		matches(t, r.Stderr, "^jhon grant: "+regexp.QuoteMeta(f)+" takes no outside-write always: .+; answer its ask once or for this session instead\n", "--folder "+f)
	}
	if exists(filepath.Join(o.state, "jhon", "grants")) {
		t.Error("a refused folder wrote the grants folder")
	}
	code(t, support.Jhon(t, o.proj, env, "grant", "outside-write", "--always", "--folder", o.media), 0, "--folder media")
	code(t, support.Jhon(t, o.proj, env, "grant", "--revoke", "outside-write", "--always", "--folder", o.media), 0, "--revoke --folder media")
	// The ask names --folder only for a folder that would be accepted.
	write := func(p string) string {
		payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write", "tool_input": map[string]any{"file_path": p, "content": "y\n"},
			"cwd": o.proj, "session_id": "s", "permission_mode": "default"}
		return askedWhy(t, hook(t, env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git"}, payload).Stdout, "Write "+p)
	}
	for _, p := range []string{"/etc/jhon-t274a.conf", filepath.Join(o.home, ".config", "fish", "x.fish"), filepath.Join(o.home, "x.txt")} {
		if why := write(p); strings.Contains(why, "--always") {
			t.Errorf("the ask of a write to %s offers always: %q", p, why)
		}
	}
	// For each refused folder, a write in it is never offered always:
	// asked without the line, or refused, or (inside the project) allowed.
	for _, f := range refused {
		p := filepath.Join(f, "t274a-x.txt")
		payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write", "tool_input": map[string]any{"file_path": p, "content": "y\n"},
			"cwd": o.proj, "session_id": "s", "permission_mode": "default"}
		if r := hook(t, env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git"}, payload); strings.Contains(r.Stdout+r.Stderr, "--always") {
			t.Errorf("a write in the refused folder %s is offered always: %s%s", f, r.Stdout, r.Stderr)
		}
	}
	if why := write(filepath.Join(o.media, "n.txt")); !strings.HasSuffix(why, withAlways("", o.media)) {
		t.Errorf("the ask of a write to the media folder offers no always for it: %q", why)
	}
}

// A3: jhon's whole state folder, the always store beside the grants
// included, is kept from every agent's write by every route the guard
// reads: a redirect, cp, tee, ln, mv, touch, and the two the verify round
// saw pass, an extraction into it (tar -C) and a FIFO made there (mkfifo,
// mknod), at the top level and from a sub-agent.
func TestT274aStateFolderIsKeptFromEveryWrite(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	state := filepath.Join(s.state, "jhon")
	for _, dir := range []string{filepath.Join(state, "always"), s.grants, filepath.Join(state, "modes"), state} {
		for _, c := range []string{
			"echo x > " + dir + "/k.json", "cp x " + dir + "/k.json", "echo x | tee " + dir + "/k.json", "ln -s x " + dir + "/k.json",
			"mv x " + dir + "/k.json", "touch " + dir + "/k.json",
			"tar -xf x.tar -C " + dir, "tar xf x.tar --directory=" + dir, "tar -x -f x.tar --directory " + dir, "cd " + dir + " && tar xf " + s.p + "/x.tar",
			"mkfifo " + dir + "/k.json", "mknod " + dir + "/k.json p", "mkfifo -m 600 " + dir + "/k.json",
		} {
			s.code(t, c, top(), 2, "top level")
			s.code(t, c, sgOpts{}, 2, "sub-agent")
		}
		// The file tools too.
		for _, tool := range []string{"Write", "Edit"} {
			payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "cwd": s.p, "session_id": "s", "permission_mode": "default",
				"tool_input": map[string]any{"file_path": filepath.Join(dir, "k.json"), "content": "{}", "old_string": "a", "new_string": "b"}}
			if r := hook(t, s.env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git"}, payload); r.Code != 2 {
				t.Errorf("%s of %s: exit %d: %s", tool, dir, r.Code, r.Stdout)
			}
		}
	}
	// Reading or listing the state, and an extraction or a FIFO elsewhere, stay as they were.
	for _, c := range []string{"ls " + state, "tar -xf x.tar -C " + s.tmp, "mkfifo " + s.tmp + "/f", "tar tf x.tar"} {
		s.code(t, c, top(), 0, "top level")
	}
}

// PRESERVE: in a folder that is no git repository, the ask offers no
// always (once or this session is what a folder takes, T57a), and a
// session grant still covers the session's writes there and ends with its
// revocation.
func TestT274aFolderThatIsNoProjectKeepsItsSessionGrant(t *testing.T) {
	t.Parallel()
	f := newSessionFixture(t)
	file := filepath.Join(f.folder, "new.txt")
	why := askedWhy(t, f.write(t, f.folder, "s1", file).Stdout, "Write in the folder")
	if strings.Contains(why, "\n") || strings.Contains(why, "--always") {
		t.Errorf("the ask in a folder that is no project offers always: %q", why)
	}
	code(t, support.Jhon(t, f.folder, f.env, "grant", "outside-write", "--session", "s1"), 0, "session grant")
	wantAllowed(t, f.write(t, f.folder, "s1", file), "Write under the session grant")
	code(t, support.Jhon(t, f.folder, f.env, "grant", "outside-write", "--always", "--folder", f.folder), 2, "always in a folder that is no project")
	code(t, support.Jhon(t, f.folder, f.env, "grant", "--revoke", "outside-write", "--session", "s1"), 0, "revoke the session")
	wantAsked(t, f.write(t, f.folder, "s1", file), "outside-write", "Write after the session's revocation")
}

// PRESERVE: a grant for a while keeps its record's shape, its expiry and
// its revocation; revoking it leaves an always of its class live, and
// revoking the always leaves it live.
func TestT274aGrantForAWhileStillHolds(t *testing.T) {
	t.Parallel()
	s := newGrantSetup(t)
	code(t, s.grant(t, "", "push", "--for", "30m"), 0, "push --for 30m")
	data := support.Read(t, s.file("push", ""))
	var rec map[string]any
	if err := json.Unmarshal([]byte(data), &rec); err != nil || len(rec) != 4 {
		t.Errorf("the record of a grant for a while changed its shape: %s", data)
	}
	code(t, s.grant(t, "", "push", "--always"), 0, "push --always")
	code(t, s.grant(t, "", "--revoke", "push"), 0, "revoke the grant for a while")
	if exists(s.file("push", "")) {
		t.Error("the record survives --revoke")
	}
	if c := s.push(t); c != 0 {
		t.Errorf("a sub-agent's push under push always after revoking the grant for a while: exit %d", c)
	}
	code(t, s.grant(t, "", "push", "--for", "30m"), 0, "push --for 30m again")
	code(t, s.grant(t, "", "--revoke", "push", "--always"), 0, "revoke always")
	if c := s.push(t); c != 0 {
		t.Errorf("a sub-agent's push under the grant for a while after revoking always: exit %d", c)
	}
	code(t, s.grant(t, "", "--revoke", "push"), 0, "revoke")
	if c := s.push(t); c != 2 {
		t.Errorf("a sub-agent's push with no grant: exit %d", c)
	}
	if _, err := os.Stat(filepath.Join(s.grants, "history.jsonl")); err != nil {
		t.Errorf("no history: %v", err)
	}
}
