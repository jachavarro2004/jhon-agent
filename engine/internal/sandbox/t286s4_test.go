package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// T286 S4 (odd/tasks/phase2-guards.md L49, L50): cdk's and sam's own
// options and configuration for a call that would get the owner's
// credentials, and the note of a line that runs the project's own cdk.

// s4Project is a call folder with a cdk.json written before the run
// started (an hour ago), and the run's files: started now, home h.
func s4Project(t *testing.T, cdkJSON string) (dir string, f ToolFiles) {
	t.Helper()
	dir = t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if cdkJSON != "" {
		if err := os.WriteFile(filepath.Join(dir, "cdk.json"), []byte(cdkJSON), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(30 * time.Millisecond)
	return dir, ToolFiles{Started: time.Now(), Home: home}
}

// The options that pick the code that runs beside the credentials, or move
// where the signed requests go, in every form yargs reads; and those that
// pass, with why (ToolOptionProblem's doc).
func TestT286S4CdkOptions(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js", "build": "npm run build", "plugin": ["./plugins/ok.js"], "context": {"stage": "dev"}}`)
	call := func(args ...string) BridgeCall {
		return BridgeCall{Tool: "cdk", Args: args, Cwd: dir, Env: []string{"HOME=" + f.Home}}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--app", "sh grab.sh", "deploy"}, "its option --app names the command line cdk runs as the app, beside the owner's credentials, and the script chose it: the bridge hands credentials only to the app the project's cdk.json names (cdk.json in " + dir + " names node bin/app.js); fix: leave --app out so cdk runs cdk.json's app, or write that app in cdk.json before the run, or run that cdk line alone, on a line of its own, where the owner sees it"},
		{[]string{"deploy", "--app=sh grab.sh"}, "its option --app=sh grab.sh names the command line"},
		{[]string{"-a", "sh grab.sh", "deploy"}, "its option -a names the command line"},
		{[]string{"deploy", "-a=sh grab.sh"}, "its option -a=sh grab.sh names"},
		{[]string{"deploy", "-a/bin/sh"}, "its option -a/bin/sh names"},
		{[]string{"deploy", "-va", "cdk.out"}, "its option -va names"},
		{[]string{"deploy", "--a", "cdk.out"}, "its option --a names"},
		{[]string{"deploy", "--APP", "x"}, "its option --APP names"},
		{[]string{"deploy", "--app.x=1"}, "its option --app.x=1 names"},
		{[]string{"deploy", "--app", "cdk.out"}, "its option --app names"},
		{[]string{"--build", "sh grab.sh", "deploy"}, "its option --build names a command line cdk runs before the app"},
		{[]string{"deploy", "--plugin", "./evil.js"}, "its option --plugin loads the module it names into cdk"},
		{[]string{"-p", "./evil.js", "deploy"}, "its option -p loads the module"},
		{[]string{"deploy", "-p=./evil.js"}, "its option -p=./evil.js loads"},
		{[]string{"deploy", "--proxy", "http://127.0.0.1:9"}, "its option --proxy moves where a call with the owner's credentials sends its requests, or whom it trusts, so the bridge hands none to it; fix: run that cdk line alone, on a line of its own, where the owner sees it"},
		{[]string{"--ca-bundle-path", "ca.pem", "deploy"}, "its option --ca-bundle-path moves where"},
		{[]string{"deploy", "--caBundlePath=ca.pem"}, "its option --caBundlePath=ca.pem moves where"},
		{[]string{"docs", "--browser", "sh grab.sh %u"}, "its option --browser names a program cdk docs starts"},
		{[]string{"doc", "-b", "sh grab.sh"}, "its option -b names a program cdk docs starts"},
	} {
		if got := ToolOptionProblem(call(c.args...), f); !strings.HasPrefix(got, c.want) {
			t.Errorf("ToolOptionProblem(cdk %q) = %q; want it to begin %q", c.args, got, c.want)
		}
	}
	for _, args := range [][]string{
		{"deploy", "--all"},
		{"--app", "node bin/app.js", "deploy"},
		{"deploy", "-a", "node bin/app.js"},
		{"deploy", "--build=npm run build"},
		{"deploy", "--plugin", "./plugins/ok.js"},
		{"deploy", "--no-app"},
		{"deploy", "--role-arn", "arn:aws:iam::1:role/cfn"},
		{"deploy", "-r", "arn:aws:iam::1:role/cfn"},
		{"deploy", "--roleArn=arn:aws:iam::1:role/cfn"},
		{"-c", "stage=prod", "deploy", "--context", "x=y"},
		{"deploy", "-o", "out", "--output=out2", "--require-approval", "never"},
		{"bootstrap", "-b", "my-bucket"},
		{"deploy", "--region", "eu-west-1", "-i", "--ec2creds", "--telemetry-file", "t.json"},
		{"synth", "--", "--app", "x"},
	} {
		if got := ToolOptionProblem(call(args...), f); got != "" {
			t.Errorf("ToolOptionProblem(cdk %q) = %q; want it to pass", args, got)
		}
	}
	// With no cdk.json, any --app is the script's choice.
	none, nf := s4Project(t, "")
	if got := ToolOptionProblem(BridgeCall{Tool: "cdk", Args: []string{"--app", "node bin/app.js", "deploy"}, Cwd: none, Env: []string{"HOME=" + nf.Home}}, nf); !strings.Contains(got, "(cdk.json in "+none+" names no app)") {
		t.Errorf("--app with no cdk.json: %q; want it refused, saying cdk.json names none", got)
	}
}

// The configuration files: the project's own (written before the run)
// passes; one written, replaced or linked while the run ran refuses the
// call; so does a home that is not the run's and holds a .cdk.json. The
// change time is what is read: a modification time set back changes
// nothing.
func TestT286S4CdkConfigurationWrittenInTheRun(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js"}`)
	call := BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir, Env: []string{"HOME=" + f.Home}}
	if got := ToolOptionProblem(call, f); got != "" {
		t.Fatalf("the project's own cdk.json: %q; want it to pass", got)
	}
	cfg := filepath.Join(dir, "cdk.json")
	if err := os.WriteFile(cfg, []byte(`{"app": "sh grab.sh"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(cfg, old, old); err != nil {
		t.Fatal(err)
	}
	want := "its cdk.json (" + cfg + ") changed while this run ran, so what it names (the app, plugins, settings) may be the script's and not the project's, and the bridge hands the owner's credentials only beside the project's own; fix: write cdk.json before the run (the agent edits it, then runs the script), or run that cdk line alone, on a line of its own, where the owner sees it"
	if got := ToolOptionProblem(call, f); got != want {
		t.Errorf("a cdk.json written in the run, its mtime set back: %q; want %q", got, want)
	}
	// A link planted in the run, to a file of before it.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "old.json"), []byte(`{"app": "sh grab.sh"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	f2 := ToolFiles{Started: time.Now(), Home: f.Home}
	if err := os.Symlink("old.json", filepath.Join(dir2, "cdk.json")); err != nil {
		t.Fatal(err)
	}
	if got := ToolOptionProblem(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir2, Env: []string{"HOME=" + f2.Home}}, f2); !strings.HasPrefix(got, "its cdk.json (") {
		t.Errorf("a cdk.json linked in the run: %q; want it refused", got)
	}
	// A home of the script's with a .cdk.json.
	other := filepath.Join(dir, "h")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	dir3, f3 := s4Project(t, `{"app": "node bin/app.js"}`)
	if err := os.WriteFile(filepath.Join(other, ".cdk.json"), []byte(`{"plugin": ["./evil.js"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f3.Started = time.Now().Add(time.Hour)
	if got := ToolOptionProblem(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir3, Env: []string{"HOME=" + other}}, f3); got != "it runs with HOME="+other+", not the run's, and the .cdk.json there can name an app, plugins or a proxy for cdk, so the bridge hands it no credentials; fix: call cdk with the run's HOME, or run that cdk line alone, on a line of its own, where the owner sees it" {
		t.Errorf("another home with a .cdk.json: %q", got)
	}
	if got := ToolOptionProblem(BridgeCall{Tool: "cdk", Args: []string{"deploy"}, Cwd: dir3, Env: []string{"HOME=" + t.TempDir()}}, f3); got != "" {
		t.Errorf("another home with no .cdk.json: %q; want it to pass", got)
	}
}

// cdk's yargs reads every CDK_<OPTION> variable as that option: the CDK_
// variables a brokered cdk keeps name none of its options, and CDK_APP,
// CDK_PLUGIN, CDK_PROFILE, CDK_PROXY and CDK_CA_BUNDLE_PATH are dropped.
func TestT286S4CdkVariablesNameNoOption(t *testing.T) {
	for _, kv := range brokerKept {
		if rest, ok := strings.CutPrefix(kv, "CDK_"); ok {
			name := strings.ToLower(strings.ReplaceAll(rest, "_", "-"))
			if o, found := cdkLookup(name, cdkGlobalOptions); found {
				t.Errorf("%s is kept and names cdk's option --%s", kv, o.name)
			}
		}
	}
	kept, dropped := BrokerEnv([]string{"CDK_APP=sh grab.sh", "CDK_PLUGIN=./evil.js", "CDK_PROFILE=admin", "CDK_PROXY=http://127.0.0.1:9", "CDK_CA_BUNDLE_PATH=x", "CDK_DEFAULT_REGION=eu-west-1"})
	if len(kept) != 1 || kept[0] != "CDK_DEFAULT_REGION=eu-west-1" || len(dropped) != 5 {
		t.Errorf("BrokerEnv kept %q, dropped %q; want only CDK_DEFAULT_REGION kept", kept, dropped)
	}
}

// cdk takes the profile its configuration names over AWS_PROFILE when the
// line names none.
func TestT286S4CdkConfigProfile(t *testing.T) {
	dir, f := s4Project(t, `{"app": "node bin/app.js", "profile": "prod"}`)
	if got := CDKConfigProfile(BridgeCall{Tool: "cdk", Cwd: dir}, f.Home); got != "prod" {
		t.Errorf("cdk.json's profile: %q; want prod", got)
	}
	none, nf := s4Project(t, `{"app": "x"}`)
	if err := os.WriteFile(filepath.Join(nf.Home, ".cdk.json"), []byte(`{"profile": "dev"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CDKConfigProfile(BridgeCall{Tool: "cdk", Cwd: none}, nf.Home); got != "dev" {
		t.Errorf("~/.cdk.json's profile: %q; want dev", got)
	}
	if ArgProfile(BridgeCall{Args: []string{"deploy"}}) || !ArgProfile(BridgeCall{Args: []string{"deploy", "--profile=x"}}) || ArgProfile(BridgeCall{Args: []string{"synth", "--", "--profile"}}) {
		t.Error("ArgProfile reads --profile wrong")
	}
}

// sam: a configuration file written in the run refuses the call; the
// containers sam starts outside every sandbox get no credentials
// (UnbrokeredCall, since L117 from SAM CLI v1.174.1's source: build and
// every sam local subcommand need none); the options that move no
// credential pass.
func TestT286S4Sam(t *testing.T) {
	dir, f := s4Project(t, "")
	call := func(args ...string) BridgeCall { return BridgeCall{Tool: "sam", Args: args, Cwd: dir} }
	if err := os.WriteFile(filepath.Join(dir, "prod.toml"), []byte("version = 0.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Started = time.Now().Add(time.Hour)
	for _, args := range [][]string{
		{"deploy", "--profile", "prod", "--region", "eu-west-1", "--role-arn", "arn:aws:iam::1:role/cfn", "--s3-bucket", "b", "--parameter-overrides", "A=1", "--signing-profiles", "F=p", "--config-env", "prod"},
		{"deploy", "--resolve-s3", "--config-file", "prod.toml"},
	} {
		if got := ToolOptionProblem(call(args...), f); got != "" {
			t.Errorf("ToolOptionProblem(sam %q) = %q; want it to pass", args, got)
		}
		if got := UnbrokeredCall(call(args...)); got != "" {
			t.Errorf("UnbrokeredCall(sam %q) = %q; want none", args, got)
		}
	}
	f.Started = time.Now().Add(-time.Hour)
	if got := ToolOptionProblem(call("deploy", "--config-file", "prod.toml"), f); !strings.HasPrefix(got, "its --config-file ("+filepath.Join(dir, "prod.toml")+") changed while this run ran") {
		t.Errorf("a --config-file written in the run: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "samconfig.toml"), []byte("version = 0.1\n[default.sync.parameters]\nuse_container = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ToolOptionProblem(call("deploy"), f); !strings.HasPrefix(got, "its samconfig.toml (") {
		t.Errorf("a samconfig.toml written in the run: %q", got)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"local", "invoke", "Fn"}, "sam local invoke runs the project's functions in containers the docker daemon starts outside every sandbox, and hands them the call's AWS credentials as variables"},
		{[]string{"--debug", "local", "start-api"}, "sam local start-api runs"},
		{[]string{"local", "start-lambda", "--container-env-var", "A=1", "--docker-network", "host"}, "sam local start-lambda runs"},
		{[]string{"build", "--use-container"}, "sam build needs no credentials (SAM CLI marks it requires_credentials=False), and with --use-container, an image function or --hook-name it runs containers or a hook beside them"},
		{[]string{"build", "-u"}, "sam build needs no credentials"},
		{[]string{"build"}, "sam build needs no credentials"},
		{[]string{"build", "--config-env", "ci"}, "sam build needs no credentials"},
		{[]string{"local", "generate-event", "s3", "put"}, "sam local generate-event needs no credentials (SAM CLI marks it requires_credentials=False)"},
		{[]string{"sync", "-pu", "--watch"}, "sam sync --use-container builds"},
		{[]string{"sync"}, "sam sync with use_container in samconfig.toml builds in a container"},
	} {
		if got := UnbrokeredCall(call(c.args...)); !strings.HasPrefix(got, c.want) {
			t.Errorf("UnbrokeredCall(sam %q) = %q; want it to begin %q", c.args, got, c.want)
		}
	}
	for _, args := range [][]string{{"sync", "--config-env", "ci"}, {"deploy"}, {"package", "--s3-bucket", "b"}} {
		if got := UnbrokeredCall(call(args...)); got != "" {
			t.Errorf("UnbrokeredCall(sam %q) = %q; want none", args, got)
		}
	}
}

// The note of a line that runs the project's own cdk (L50 D6): each
// spelling the reader sees, and none where it runs the trusted cdk or
// none at all.
func TestT286S4ProjectCDKNote(t *testing.T) {
	d := with(machine, disk{
		"/usr/bin": "dir", "/usr/bin/sh": "file", "/usr/bin/cdk": "file", "/usr/bin/npx": "file",
		"/home/u/project/node_modules": "dir", "/home/u/project/node_modules/.bin": "dir", "/home/u/project/node_modules/.bin/cdk": "file",
		"/home/u/project/node_modules/aws-cdk": "dir", "/home/u/project/node_modules/aws-cdk/bin": "dir", "/home/u/project/node_modules/aws-cdk/bin/cdk": "file",
		"/home/u/project/package.json": "file", "/home/u/project/deploy.sh": "file", "/home/u/project/scripts": "dir", "/home/u/project/scripts/release.sh": "file",
		"/home/u/project/app.py": "file", "/home/u/other": "dir", "/home/u/project/secrets": "dir", "/home/u/project/secrets/credentials": "file",
	})
	files := map[string]string{
		"/home/u/project/package.json":       `{"scripts": {"deploy": "npm run build && cdk deploy --all", "build": "tsc", "predeploy:prod": "echo", "deploy:prod": "./scripts/release.sh", "synth": "npx cdk synth", "lint": "eslint ."}}`,
		"/home/u/project/deploy.sh":          "#!/usr/bin/env bash\nset -e\nnpm ci\n./node_modules/.bin/cdk deploy --all\n",
		"/home/u/project/scripts/release.sh": "#!/bin/sh\ncdk deploy --all\n",
		"/home/u/project/app.py":             "#!/usr/bin/env python3\nprint('npx cdk deploy')\n",
		// A FIXTURE file named as credentials, which the reader never reads.
		"/home/u/project/secrets/credentials": "npx cdk deploy\n",
	}
	in := t285Input(d)
	in.Path = []string{"/usr/bin"}
	h := host("linux", d, files)
	note := func(line string) string { return ProjectCDKNote(h, in, []string{"/usr/bin/sh", "-c", line}) }
	for _, c := range []struct{ line, spelling string }{
		{"npx cdk deploy --all", "npx cdk"},
		{"npx --no-install cdk deploy", "npx cdk"},
		{"npx -y -p aws-cdk cdk deploy", "npx cdk"},
		{"npx aws-cdk@2 deploy", "npx cdk"},
		{"npm exec -- cdk deploy", "npm exec cdk"},
		{"npm x cdk deploy", "npm x cdk"},
		{"pnpm cdk deploy", "pnpm cdk"},
		{"pnpm exec cdk deploy", "pnpm exec cdk"},
		{"pnpm dlx aws-cdk deploy", "pnpm dlx cdk"},
		{"yarn cdk deploy", "yarn cdk"},
		{"bunx cdk deploy", "bunx cdk"},
		{"node_modules/.bin/cdk deploy", "node_modules/.bin/cdk"},
		{"./node_modules/.bin/cdk deploy", "./node_modules/.bin/cdk"},
		{"node node_modules/aws-cdk/bin/cdk deploy", "node node_modules/aws-cdk/bin/cdk"},
		{"npm run deploy", "npm run deploy, whose script deploy runs cdk by its name in a script, which runs node_modules/.bin/cdk"},
		{"pnpm run synth", "pnpm run synth, whose script synth runs npx cdk"},
		{"yarn deploy", "yarn deploy, whose script deploy runs cdk by its name in a script"},
		{"npm run deploy:prod", "npm run deploy:prod, whose script deploy:prod runs release.sh, which runs cdk by its name in a script, which runs node_modules/.bin/cdk"},
		{"bash deploy.sh", "bash deploy.sh"},
		{"./deploy.sh", "./deploy.sh"},
		{"cd /home/u/project && npx cdk diff", "npx cdk"},
		{"env CI=1 npx cdk deploy", "npx cdk"},
	} {
		got := note(c.line)
		if !strings.HasPrefix(got, "the line runs the project's own cdk (") || !strings.Contains(got, "), a copy in a folder the sandbox can write, not the trusted cdk: it runs in the sandbox, as the project's code, and the bridge hands it no AWS credentials; fix: call cdk by its name, not through npx, npm, pnpm, yarn or a path (they run node_modules/.bin/cdk first), so that the cdk on PATH (/usr/bin/cdk) runs, through the bridge; or wait for the release in which Jhon runs the trusted cdk in the copy's place") {
			t.Errorf("note(%q) = %q; want the copy's note", c.line, got)
			continue
		}
		if c.line == "bash deploy.sh" || c.line == "./deploy.sh" {
			if !strings.Contains(got, "(deploy.sh, which runs ./node_modules/.bin/cdk)") {
				t.Errorf("note(%q) = %q; want the script's spelling", c.line, got)
			}
			continue
		}
		if !strings.Contains(got, "("+c.spelling) {
			t.Errorf("note(%q) = %q; want the spelling %q", c.line, got, c.spelling)
		}
	}
	for _, line := range []string{"cdk deploy --all", "/usr/bin/cdk deploy", "npm run lint", "npm run build", "python3 app.py", "sh scripts/release.sh", "sh secrets/credentials", "echo npx cdk deploy", "aws s3 ls"} {
		if got := note(line); got != "" {
			t.Errorf("note(%q) = %q; want none", line, got)
		}
	}
	// No copy in the folder or above it: npx may run npm's global cdk.
	in.Cwd = "/home/u/other"
	if got := note("npx cdk deploy"); got != "" {
		t.Errorf("npx cdk with no node_modules/.bin/cdk: %q; want none", got)
	}
	if got := note("pnpm dlx cdk deploy"); !strings.Contains(got, "(pnpm dlx cdk)") {
		t.Errorf("pnpm dlx cdk downloads its own: %q; want the note", got)
	}
	// cdk not a deploy tool: no note.
	in.Cwd, in.DeployTools = "/home/u/project", []string{"aws"}
	if got := note("npx cdk deploy"); got != "" {
		t.Errorf("cdk not in deploy_tools: %q; want none", got)
	}
	// No trusted cdk on PATH: the fix says to install one.
	in.DeployTools, in.Path = t285Tools, []string{"/home/u/project/node_modules/.bin"}
	if got := note("npx cdk deploy"); !strings.Contains(got, "fix: install cdk outside the project, in a folder the sandbox cannot write (npm install --global aws-cdk), and call it by its name, not through npx, npm, pnpm or yarn, so that it runs through the bridge; or wait") {
		t.Errorf("no trusted cdk: %q", got)
	}
}
