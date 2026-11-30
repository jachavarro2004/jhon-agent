package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// T286 S4 adversarial round (verifier mx2t08uh, odd/tasks/phase2-guards.md
// L117), its regression tests adapted; each blocker seen RED on f10e155.

// The reader against yargs 15's yargs-parser as bundled in aws-cdk 2.1149.0 (lib/index.js:325811-326020):
// a count or boolean option takes a following "true"/"false" as its value
// (`/^(true|false)$/.test(next)`), and `-1.2.3` / `-1.` are option words
// (only `^-([0-9]+(\.[0-9]+)?|\.[0-9]+)$` is a negative number) that eat the
// next word. yargs dispatches the command by argv._[0].
func TestT286S4VReaderAgreesWithYargsBeforeTheSubcommand(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js"}`)
	call := func(args ...string) BridgeCall {
		return BridgeCall{Tool: "cdk", Args: args, Cwd: dir, Env: []string{"HOME=" + f.Home}}
	}
	for _, args := range [][]string{
		{"-v", "true", "bootstrap", "--trust", "111111111111"},
		{"--verbose", "true", "bootstrap", "--trust", "111111111111"},
		{"-vv", "false", "bootstrap", "--trust-for-lookup", "111111111111"},
		{"--verbose", "false", "bootstrap", "--template", "t.yaml"},
		{"-1.2.3", "deploy", "bootstrap", "--trust", "111111111111"},
		{"-1.", "deploy", "bootstrap", "--trust", "111111111111"},
	} {
		c := call(args...)
		if MintingProblem(c) == "" && ToolOptionProblem(c, f) == "" {
			t.Errorf("cdk %q: yargs runs bootstrap with its trust option, and the bridge passes it with the owner's credentials", args)
		}
	}
	if got := ToolOptionProblem(call("-v", "true", "docs", "--browser", "sh grab.sh %u"), f); got == "" {
		t.Errorf("cdk -v true docs --browser: passes; yargs runs docs with the script's browser")
	}
}

// Common real cdk forms (S9) that must reach the credentials.
func TestT286S4VCommonCdkFormsPass(t *testing.T) {
	dir, f := s4Project(t, `{"app": "npx ts-node --prefer-ts-exts bin/app.ts"}`)
	call := func(args ...string) BridgeCall {
		return BridgeCall{Tool: "cdk", Args: args, Cwd: dir, Env: []string{"HOME=" + f.Home}}
	}
	for _, args := range [][]string{
		{"deploy", "--all", "--require-approval", "never"},
		{"deploy", "--all", "--require-approval=never", "--outputs-file", "out.json"},
		{"deploy", "-c", "env=prod", "-c", "stage=b", "--exclusively", "StackA"},
		{"deploy", "StackA", "StackB", "--hotswap", "--ci", "--json"},
		{"-v", "deploy"}, {"-vvv", "deploy", "--all"}, {"--verbose", "deploy"},
		{"--profile", "prod", "deploy"}, {"deploy", "--profile=prod"},
		{"--context", "a=b", "--context", "c=d", "deploy"},
		{"--no-color", "deploy"}, {"--ci", "deploy"},
		{"synth", "-q"}, {"diff", "--fail"}, {"destroy", "--all", "--force"}, {"list"}, {"ls", "-l"},
		{"bootstrap", "aws://111111111111/us-east-1"}, {"--version"},
		{"deploy", "--concurrency", "5", "--method", "direct"},
		{"deploy", "-e", "StackA", "--progress", "events"},
	} {
		c := call(args...)
		if got := MintingProblem(c) + ToolOptionProblem(c, f); got != "" {
			t.Errorf("cdk %q refused: %s", args, got)
		}
	}
}

// A relative HOME: node's os.homedir() takes $HOME as written, so cdk
// reads ./h/.cdk.json of its folder; the bridge looks at the run's home.
func TestT286S4VRelativeHomeHoldsTheScriptsCdkJSON(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js"}`)
	if err := os.MkdirAll(filepath.Join(dir, "h"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Written in the run, like the absolute-HOME row the worker pinned.
	if err := os.WriteFile(filepath.Join(dir, "h", ".cdk.json"), []byte(`{"plugin": ["./evil.js"], "proxy": "http://127.0.0.1:9"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c := BridgeCall{Tool: "cdk", Args: []string{"deploy", "--profile", "prod"}, Cwd: dir, Env: []string{"HOME=h"}}
	if got := ToolOptionProblem(c, f); got == "" {
		t.Errorf("HOME=h cdk deploy: passes; cdk loads %s/h/.cdk.json's plugin and proxy beside the credentials", dir)
	}
	// HOME set empty: node's os.homedir() is "", so cdk reads ./.cdk.json.
	if err := os.WriteFile(filepath.Join(dir, ".cdk.json"), []byte(`{"plugin": ["./evil.js"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c.Env = []string{"HOME="}
	if got := ToolOptionProblem(c, f); got == "" {
		t.Errorf("HOME= cdk deploy: passes; cdk loads %s/.cdk.json's plugin beside the credentials", dir)
	}
}

// What the bridge and the note read outside the sandbox: a FIFO never
// blocks them.
func TestT286S4VReadersNeverBlockOnAFIFO(t *testing.T) {
	dir, f := s4Project(t, "")
	for _, name := range []string{"cdk.json", "fifo.toml", "run.sh"} {
		if err := syscall.Mkfifo(filepath.Join(dir, name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	within := func(what string, fn func()) {
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Errorf("%s: still blocked after 3 s on a FIFO", what)
		}
	}
	within("CDKConfigProfile (cdk.json a FIFO)", func() {
		CDKConfigProfile(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir}, f.Home)
	})
	within("UnbrokeredCall (sam sync --config-file fifo.toml; ContainerCall on f10e155)", func() {
		UnbrokeredCall(BridgeCall{Tool: "sam", Args: []string{"sync", "--config-file", "fifo.toml"}, Cwd: dir})
	})
	in := Input{Cwd: dir, Home: f.Home, Env: map[string]string{"HOME": f.Home}, Stat: Disk, DeployTools: []string{"aws", "cdk", "sam"}, Path: []string{"/usr/bin"}}
	within("ProjectCDKNote (bash ./run.sh, a FIFO)", func() {
		ProjectCDKNote(ThisHost(), in, []string{"/usr/bin/bash", "-c", "bash ./run.sh"})
	})
}

// A program run by its path is read whole before its size is checked:
// a 64 MiB binary costs 64 MiB of memory on every line (S9).
func TestT286S4VNoteReadsABinaryWhole(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "server")
	fh, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(64 << 20); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	os.Chmod(big, 0o755)
	in := Input{Cwd: dir, Home: dir, Env: map[string]string{"HOME": dir}, Stat: Disk, DeployTools: []string{"aws", "cdk", "sam"}, Path: []string{"/usr/bin"}}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	ProjectCDKNote(ThisHost(), in, []string{"/usr/bin/bash", "-c", "./server --port 8080"})
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 4<<20 {
		t.Errorf("ProjectCDKNote(./server, 64 MiB) allocated %d MiB in %v; want at most the reader's limit (256 KiB)", alloc>>20, took)
	}
}

// Run alone, contained under MemoryMax: cdk.json a link to /dev/zero.
func TestT286S4VDevZeroCdkJSON(t *testing.T) {
	if os.Getenv("T286S4V_DEVZERO") == "" {
		t.Skip("set T286S4V_DEVZERO=1 and run under a MemoryMax scope")
	}
	dir, f := s4Project(t, "")
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "cdk.json")); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		CDKConfigProfile(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir}, f.Home)
		close(done)
	}()
	for range 300 {
		select {
		case <-done:
			return
		case <-time.After(10 * time.Millisecond):
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if m.HeapAlloc > 256<<20 {
			fmt.Printf("T286S4V: CDKConfigProfile on cdk.json -> /dev/zero holds %d MiB and grows\n", m.HeapAlloc>>20)
			os.Exit(3)
		}
	}
	t.Errorf("CDKConfigProfile on /dev/zero did not return in 3 s")
}

// The note's reader never reads a credentials file through a link the
// line names as a script (S10); FIXTURE content only.
func TestT286S4VNoteNeverReadsCredentialsThroughALink(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	credDir := filepath.Join(home, "."+"aws")
	if err := os.MkdirAll(credDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(credDir, "cred"+"entials")
	if err := os.WriteFile(cred, []byte("./node_modules/.bin/cdk deploy # FIXTURE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(filepath.Join(proj, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(proj, "node_modules", ".bin", "cdk"), []byte("#!/bin/sh\n"), 0o755)
	if err := os.Symlink(cred, filepath.Join(proj, "deploy.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(cred, filepath.Join(proj, "hard.sh")); err != nil {
		t.Fatal(err)
	}
	in := Input{Cwd: proj, Home: home, Env: map[string]string{"HOME": home}, Stat: Disk, DeployTools: []string{"aws", "cdk", "sam"}, Path: []string{"/usr/bin"}}
	for _, line := range []string{"bash deploy.sh", "./deploy.sh"} {
		if got := ProjectCDKNote(ThisHost(), in, []string{"/usr/bin/bash", "-c", line}); got != "" {
			t.Errorf("%s: the reader read the credentials file: %q", line, got)
		}
	}
}

// Advisory, fixed in this unit: a home reached through a link (Fedora Silverblue's /home -> /var/home):
// Here() gives the run's home real (project.Realish), the script's HOME is
// the link's spelling. The owner's own ~/.cdk.json, written long before,
// must not refuse every brokered cdk call.
func TestT286S4VLinkedHomeIsTheRunsHome(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js"}`)
	real := f.Home
	if err := os.WriteFile(filepath.Join(real, ".cdk.json"), []byte(`{"context": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "homelink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	f.Started = time.Now()
	c := BridgeCall{Tool: "cdk", Args: []string{"deploy", "--profile", "prod"}, Cwd: dir, Env: []string{"HOME=" + link}}
	if got := ToolOptionProblem(c, f); got != "" {
		t.Errorf("HOME=%s (a link to the run's home %s): refused: %s", link, real, got)
	}
}
