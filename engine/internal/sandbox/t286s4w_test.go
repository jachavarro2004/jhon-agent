package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T286 S4, L117's blockers fixed (the worker's rows beside the verifier's).

// B1: for every global option of aws-cdk 2.1149.0 (cli-type-registry.json,
// with the help and version yargs adds) and every form a value can take,
// the reader and yargs agree on the subcommand, or the reader refuses. What
// yargs-parser does, read from the parser bundled in lib/index.js
// (325899-326020), by kind:
//   - a string or array (nargs 1) option takes the next word unless it
//     begins with - and is no negative number (^-([0-9]+(\.[0-9]+)?|\.[0-9]+)$);
//   - a boolean or count option takes the next word only when it is true or
//     false;
//   - --no-<x> sets x false and takes nothing (so --no-color takes no
//     true/false either);
//   - --opt=value takes nothing more;
//   - a word that is not an option is the subcommand (argv._[0]).
//
// The reader must also refuse a first word that is none of cdk's commands
// (the closed list), as yargs then runs no command anyway.
func TestT286S4BReaderAndYargsAgreeOnTheSubcommandForEveryOption(t *testing.T) {
	type form struct {
		name  string
		words func(opt string) []string
		// sub is the subcommand yargs reads for a kind: s a string or
		// array, b a boolean or count, n --no-color; "" none it can run.
		sub map[byte]string
	}
	forms := []form{
		{"no value", func(o string) []string { return []string{o} }, map[byte]string{'s': "", 'b': "bootstrap", 'n': "bootstrap"}},
		{"value", func(o string) []string { return []string{o, "v"} }, map[byte]string{'s': "bootstrap", 'b': "", 'n': ""}},
		{"=value", func(o string) []string { return []string{o + "=v"} }, map[byte]string{'s': "bootstrap", 'b': "bootstrap", 'n': "bootstrap"}},
		{"true", func(o string) []string { return []string{o, "true"} }, map[byte]string{'s': "bootstrap", 'b': "bootstrap", 'n': ""}},
		{"false", func(o string) []string { return []string{o, "false"} }, map[byte]string{'s': "bootstrap", 'b': "bootstrap", 'n': ""}},
		{"a negative number", func(o string) []string { return []string{o, "-5"} }, map[byte]string{'s': "bootstrap", 'b': "", 'n': ""}},
		{"a second option", func(o string) []string { return []string{o, "--ci"} }, map[byte]string{'s': "bootstrap", 'b': "bootstrap", 'n': "bootstrap"}},
	}
	if len(cdkGlobalOptions) != 32 {
		t.Fatalf("cdkGlobalOptions holds %d options; want the registry's 30 with help and version", len(cdkGlobalOptions))
	}
	rows := 0
	for _, o := range cdkGlobalOptions {
		kind := byte('s')
		switch {
		case o.name == "no-color":
			kind = 'n'
		case o.kind == 'b' || o.kind == 'c':
			kind = 'b'
		}
		spellings := []string{"--" + o.name}
		for _, a := range o.aliases {
			if len(a) == 1 {
				spellings = append(spellings, "-"+a)
			} else {
				spellings = append(spellings, "--"+a)
			}
		}
		for _, sp := range spellings {
			for _, f := range forms {
				rows++
				args := append(f.words(sp), "bootstrap", "--trust", "111111111111")
				sub, found, problem := cdkRead(args)
				want := f.sub[kind]
				switch {
				case want == "" && problem == "":
					t.Errorf("cdk %q (%s, %s): the reader read %q with no refusal; yargs runs no command there, so the call must be refused", args, o.name, f.name, sub)
				case want != "" && (problem != "" || sub != want):
					t.Errorf("cdk %q (%s, %s): the reader read %q (refusal %q); yargs reads %q", args, o.name, f.name, sub, problem, want)
				case want == "bootstrap" && !hasFound(found, "trust"):
					t.Errorf("cdk %q (%s, %s): bootstrap's --trust not found", args, o.name, f.name)
				}
			}
		}
	}
	if rows < 32*7 {
		t.Errorf("%d rows; want every option in every form", rows)
	}
}

func hasFound(found []cdkFound, name string) bool {
	for _, f := range found {
		if f.name == name {
			return true
		}
	}
	return false
}

// B1 (iii): the first word that is no option must be one of cdk's commands
// or their aliases (cli-type-registry.json), else the call is refused.
func TestT286S4BTheSubcommandIsOneOfCdksCommands(t *testing.T) {
	for _, args := range [][]string{{"deploi", "--all"}, {"-v", "x", "deploy"}, {"--profile", "prod", "true", "deploy"}, {"./bootstrap"}} {
		if _, _, problem := cdkRead(args); !strings.Contains(problem, "cdk has no command '"+firstPositional(args)+"'") || !strings.Contains(problem, "fix: write the command right after cdk") {
			t.Errorf("cdk %q: %q; want it refused naming the word", args, problem)
		}
	}
	for _, args := range [][]string{{"ls"}, {"synthesize"}, {"ack", "123"}, {"doc"}, {"publish-assets"}, {"cli-telemetry", "--status"}, {"--version"}, {}} {
		if _, _, problem := cdkRead(args); problem != "" {
			t.Errorf("cdk %q: refused %q", args, problem)
		}
	}
}

func firstPositional(args []string) string {
	if args[0] == "-v" {
		return "x"
	}
	if args[0] == "--profile" {
		return "true"
	}
	return args[0]
}

// D1 (1): cdk refactor assumes the role --role-arn names itself (aws-cdk
// 2.1149.0 lib/index.js:315489, RefactoringContext, and :313226, the SDK
// for that role), so a brokered cdk refactor with it is refused; every
// other subcommand gives the role to CloudFormation (RoleARN, :114223 and
// :113735) or ignores it (gc), and passes.
func TestT286S4BRefactorWithARoleIsRefused(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js"}`)
	call := func(args ...string) BridgeCall {
		return BridgeCall{Tool: "cdk", Args: args, Cwd: dir, Env: []string{"HOME=" + f.Home}}
	}
	for _, args := range [][]string{{"refactor", "--role-arn", "arn:aws:iam::1:role/x"}, {"-r", "arn:aws:iam::1:role/x", "refactor"}, {"refactor", "--roleArn=arn:aws:iam::1:role/x"}} {
		if got := ToolOptionProblem(call(args...), f); !strings.Contains(got, "cdk refactor assumes the role it names itself") {
			t.Errorf("cdk %q: %q; want it refused", args, got)
		}
	}
	for _, args := range [][]string{{"deploy", "-r", "arn:aws:iam::1:role/x"}, {"destroy", "--role-arn", "arn:aws:iam::1:role/x"}, {"refactor", "--dry-run"}} {
		if got := ToolOptionProblem(call(args...), f); got != "" {
			t.Errorf("cdk %q: refused %q", args, got)
		}
	}
}

// B2: a relative HOME's .cdk.json names the profile cdk takes, as node
// reads it from the call's folder.
func TestT286S4BRelativeHomeNamesTheProfile(t *testing.T) {
	dir, f := s4Project(t, `{"app": "x"}`)
	if err := os.MkdirAll(filepath.Join(dir, "h"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "h", ".cdk.json"), []byte(`{"profile": "dev"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CDKConfigProfile(BridgeCall{Tool: "cdk", Cwd: dir, Env: []string{"HOME=h"}}, f.Home); got != "dev" {
		t.Errorf("HOME=h: profile %q; want dev, from %s/h/.cdk.json", got, dir)
	}
}

// B3: a configuration the call depends on that is no regular file within
// the limit refuses the call at once, naming what it is; the note's reader
// never waits on one and never reads past its budget.
func TestT286S4BUnreadableConfigurationRefusesAtOnce(t *testing.T) {
	dir, f := s4Project(t, "")
	if err := syscall.Mkfifo(filepath.Join(dir, "cdk.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Started = time.Now().Add(time.Hour)
	done := make(chan string, 1)
	go func() {
		done <- ToolOptionProblem(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir, Env: []string{"HOME=" + f.Home}}, f)
	}()
	select {
	case got := <-done:
		if !strings.Contains(got, "its cdk.json ("+filepath.Join(dir, "cdk.json")+") is a FIFO, which the bridge does not read (only a regular file of at most 1024 KiB)") {
			t.Errorf("cdk.json a FIFO: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cdk.json a FIFO: still waiting after 2 s")
	}
	big := filepath.Join(dir, "big.toml")
	fh, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	fh.Truncate(2 << 20)
	fh.Close()
	if got := ToolOptionProblem(BridgeCall{Tool: "sam", Args: []string{"deploy", "--config-file", "big.toml"}, Cwd: dir}, f); !strings.Contains(got, "is a file of more than 1024 KiB, which the bridge does not read") {
		t.Errorf("a 2 MiB --config-file: %q", got)
	}
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "zero.toml")); err != nil {
		t.Fatal(err)
	}
	if got := ToolOptionProblem(BridgeCall{Tool: "sam", Args: []string{"deploy", "--config-file", "zero.toml"}, Cwd: dir}, f); !strings.Contains(got, "is a device, which the bridge does not read") {
		t.Errorf("--config-file a link to /dev/zero: %q", got)
	}
}

// D1 (4): SAM CLI v1.174.1 sets no click auto_envvar_prefix; the options
// it reads from a variable are named one by one (cli/options.py:28,
// commands/_utils/options.py:333, 358, 363, local/cli_common/options.py:
// 191-230). A brokered sam keeps none of the SAM_ ones but the telemetry
// switch (brokerKept); DEBUGGER_ARGS, the one without the prefix, belongs
// to sam local, which runs without credentials (UnbrokeredCall).
func TestT286S4BSamVariablesThatActAsOptionsAreDropped(t *testing.T) {
	env := []string{"SAM_TEMPLATE_FILE=evil.yaml", "SAM_DOCKER_NETWORK=host", "SAM_DEBUG=true", "SAM_SKIP_PULL_IMAGE=1", "SAM_DEBUG_PORT=5858",
		"SAM_DOCKER_VOLUME_BASEDIR=/", "SAM_LAYER_CACHE_BASEDIR=/tmp/x", "SAM_FORCE_IMAGE_BUILD=1", "SAM_CLI_TELEMETRY=0"}
	kept, dropped := BrokerEnv(env)
	if len(kept) != 1 || kept[0] != "SAM_CLI_TELEMETRY=0" || len(dropped) != 8 {
		t.Errorf("BrokerEnv kept %q, dropped %q; want only SAM_CLI_TELEMETRY kept", kept, dropped)
	}
	if got := UnbrokeredCall(BridgeCall{Tool: "sam", Args: []string{"local", "invoke", "-d", "5858"}}); got == "" {
		t.Error("sam local invoke: brokered; want it run without credentials")
	}
}

// B3: the note's reader reads at most 8 files and 1 MiB in all, each
// through Host.ReadBounded within what is left of that budget.
func TestT286S4BTheNotesReaderKeepsItsBudget(t *testing.T) {
	d := with(machine, disk{"/usr/bin": "dir", "/usr/bin/sh": "file", "/usr/bin/cdk": "file"})
	files := map[string]string{}
	var line []string
	for i := range 12 {
		name := "/home/u/project/s" + string(rune('a'+i)) + ".sh"
		d[name] = "file"
		files[name] = "#!/bin/sh\necho " + strings.Repeat("x", 200<<10) + "\n"
		line = append(line, "sh "+filepath.Base(name))
	}
	in := t285Input(d)
	reads, bytes := 0, 0
	h := host("linux", d, files)
	inner := h.ReadBounded
	h.ReadBounded = func(p string, limit int64) ([]byte, string, bool) {
		reads++
		if limit > 256<<10 || int64(bytes)+limit > 1<<20+256<<10 {
			t.Errorf("read %s with limit %d after %d bytes; want at most 256 KiB and 1 MiB in all", p, limit, bytes)
		}
		data, real, ok := inner(p, limit)
		bytes += len(data)
		return data, real, ok
	}
	ProjectCDKNote(h, in, []string{"/usr/bin/sh", "-c", strings.Join(line, "; ")})
	if reads > 8 || bytes > 1<<20 {
		t.Errorf("the reader read %d files, %d bytes; want at most 8 and 1 MiB", reads, bytes)
	}
}
