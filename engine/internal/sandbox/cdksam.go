package sandbox

// cdk's and sam's own options and configuration for a call that gets the
// owner's credentials (T286 S4, odd/tasks/phase2-guards.md L49, L50): the
// ones that pick the code that runs beside the credentials, or move where
// the credentials or the signed requests go, are refused; the ones that
// start containers outside every sandbox run the call without credentials;
// a configuration file that changed while the run ran is not the project's
// own and refuses the call. The readers fail closed as awsWords does for
// aws (L104): an option they cannot place before the subcommand refuses
// the call.
//
// cdk's options are the installed aws-cdk's own (cdkVersion: its
// lib/cli/cli-type-registry.json and lib/cli/parse-command-line-arguments.js,
// read as text, the CLI never run), parsed by yargs 15's yargs-parser as
// bundled there: no prefix abbreviation; `--opt value` and `--opt=value`;
// `--no-<opt>`; camelCase and kebab-case names alike (yargs camelCases a
// name with a dash, so `--role-arn`, `--roleArn` and `--Role-Arn` are one);
// one-letter aliases, grouped (`-vi`) and with their value attached (`-a=x`,
// `-a/x`); `--name.key` for an object; an unknown `--opt` takes the next
// word that is no option as its value; everything after `--` is a word.
// yargs reads an option before the subcommand as after it, a subcommand's
// own option included (`cdk --trust 1 bootstrap`).
//
// sam is not installed here: its options are SAM CLI's as Jhon knows them
// (UNVERIFIED against an installed copy), parsed by click: no abbreviation;
// `--opt value` and `--opt=value`; short flags grouped; a subcommand's
// options only after it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/toml"
)

// cdkVersion is the aws-cdk whose options cdkGlobalOptions holds, read
// 2026-11-29 from ~/.local/lib/node_modules/aws-cdk (the cdk on the
// owner's PATH).
const cdkVersion = "aws-cdk 2.1149.0"

// cdkOption is one of cdk's options: its name as cdk declares it, its
// kind (s a string, a an array of one value per word, b a boolean, c a
// count) and its aliases.
type cdkOption struct {
	name    string
	kind    byte
	aliases []string
}

// cdkGlobalOptions are cdk's global options (cdkVersion's
// cli-type-registry.json "globalOptions", with the help and version yargs
// adds).
var cdkGlobalOptions = []cdkOption{
	{"app", 's', []string{"a"}}, {"build", 's', nil}, {"context", 'a', []string{"c"}}, {"plugin", 'a', []string{"p"}},
	{"trace", 'b', nil}, {"strict", 'b', nil}, {"lookups", 'b', nil}, {"ignore-errors", 'b', nil}, {"verbose", 'c', []string{"v"}},
	{"debug", 'b', nil}, {"debug-app", 'b', nil}, {"debug-cli", 'b', nil}, {"profile", 's', nil}, {"region", 's', nil},
	{"proxy", 's', nil}, {"ca-bundle-path", 's', nil}, {"ec2creds", 'b', []string{"i"}}, {"version-reporting", 'b', []string{"telemetry"}},
	{"path-metadata", 'b', nil}, {"asset-metadata", 'b', nil}, {"role-arn", 's', []string{"r"}}, {"staging", 'b', nil},
	{"output", 's', []string{"o"}}, {"notices", 'b', nil}, {"no-color", 'b', nil}, {"color", 'b', nil}, {"ci", 'b', nil},
	{"unstable", 'a', nil}, {"telemetry-file", 's', nil}, {"yes", 'b', []string{"y"}}, {"help", 'b', []string{"h"}}, {"version", 'b', nil},
}

// cdkRefused are the options a brokered cdk call is judged for, by the
// subcommand they belong to ("" for a global one): what runs beside the
// credentials (the app, a pre-synth build, a plugin, the browser cdk docs
// starts), where the requests go (a proxy, a CA bundle), and what gives
// another account trust (bootstrap's --trust, --trust-for-lookup and a
// bootstrap template of the script's).
var cdkRefused = map[string][]cdkOption{
	"":          {{"app", 's', []string{"a"}}, {"build", 's', nil}, {"plugin", 'a', []string{"p"}}, {"proxy", 's', nil}, {"ca-bundle-path", 's', nil}},
	"docs":      {{"browser", 's', []string{"b"}}},
	"bootstrap": {{"trust", 'a', nil}, {"trust-for-lookup", 'a', nil}, {"template", 's', nil}},
}

// cdkCommandAliases are cdk's subcommands' other names.
var cdkCommandAliases = map[string]string{"ls": "list", "synthesize": "synth", "ack": "acknowledge", "doc": "docs"}

// cdkFound is a refused option a cdk call names (cdkRefused): its name,
// the word that named it, its value and whether the word names it so that
// its value is plain (`--app v`, `--app=v`, `-a v`, `-a=v`).
type cdkFound struct {
	name, word, value string
	plain             bool
}

// looseName is s lower-cased with every -, _ and . gone: a name yargs may
// read as another option's (camelCase, kebab-case, any case after a dash)
// has the same loose name. Matching by it is wider than yargs is, never
// narrower.
func looseName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '.' {
			return -1
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// cdkNames is whether key, an option word's name (no dashes, before any =
// or .), names o: its name or an alias as written, or, for a name of two
// letters or more, its loose name.
func cdkNames(key string, o cdkOption) bool {
	if key == o.name || slices.Contains(o.aliases, key) {
		return true
	}
	if len(key) < 2 {
		return false
	}
	if looseName(key) == looseName(o.name) {
		return true
	}
	return slices.ContainsFunc(o.aliases, func(a string) bool { return len(a) > 1 && looseName(a) == looseName(key) })
}

// cdkLookup is the option of opts key names, false for none.
func cdkLookup(key string, opts []cdkOption) (cdkOption, bool) {
	for _, o := range opts {
		if cdkNames(key, o) {
			return o, true
		}
	}
	return cdkOption{}, false
}

// takesValue is whether an option of kind k reads a value.
func takesValue(k byte) bool { return k == 's' || k == 'a' }

// negativeNumber is whether w is a negative number, which yargs reads as a
// value, not an option.
func negativeNumber(w string) bool {
	if len(w) < 2 || w[0] != '-' {
		return false
	}
	return strings.Trim(w[1:], "0123456789.") == "" && strings.ContainsAny(w[1:], "0123456789")
}

// optionWord is whether w is an option word, as yargs reads one.
func optionWord(w string) bool { return len(w) > 1 && w[0] == '-' && !negativeNumber(w) }

// cdkRead reads a cdk call's args as yargs does (cdkVersion): its
// subcommand (its first word that is no option and no option's value, by
// its canonical name), and every refused option (cdkRefused) it names,
// anywhere before a `--` that follows the subcommand. Before the
// subcommand it fails closed (L104): an option there that is none of
// cdk's global options, or a `--`, leaves the subcommand unread, and
// problem says why, with the fix.
func cdkRead(args []string) (sub string, found []cdkFound, problem string) {
	unplaced := func(word string) string {
		return "its option " + word + " comes before the subcommand and is none of cdk's global options (" + cdkVersion + "), so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write the subcommand first, as in cdk <subcommand> " + word + " …"
	}
	refused := func() []cdkOption { return append(slices.Clone(cdkRefused[""]), cdkRefused[sub]...) }
	note := func(key, word, value string, plain bool) {
		if o, ok := cdkLookup(key, refused()); ok {
			found = append(found, cdkFound{name: o.name, word: word, value: value, plain: plain})
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if sub == "" {
				return "", found, "it has a -- before the subcommand, so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write the subcommand first, as in cdk <subcommand> [options]"
			}
			break
		}
		if !optionWord(a) {
			if sub == "" {
				sub = a
				if c, ok := cdkCommandAliases[a]; ok {
					sub = c
				}
			}
			continue
		}
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		valueNext := next != "" && (!strings.HasPrefix(next, "-") || negativeNumber(next))
		if long, ok := strings.CutPrefix(a, "--"); ok {
			name, value, eq := strings.Cut(long, "=")
			key, _, _ := strings.Cut(name, ".")
			// --no-<opt> sets it false: it names nothing to run.
			if rest, neg := strings.CutPrefix(key, "no-"); neg && !eq {
				if _, known := cdkLookup(rest, cdkGlobalOptions); !known && sub == "" {
					return "", found, unplaced(a)
				}
				continue
			}
			o, known := cdkLookup(key, cdkGlobalOptions)
			if !known {
				o, known = cdkLookup(key, refused())
			}
			if !known && sub == "" {
				// A subcommand's own refused option before it (cdk --trust 1
				// bootstrap) is refused as unplaced too: the bridge cannot
				// tell which subcommand it is for.
				return "", found, unplaced(a)
			}
			plain := key == name
			if !eq && known && takesValue(o.kind) && valueNext {
				value = next
				i++
			} else if !eq && known && o.kind == 'b' && (next == "true" || next == "false") {
				i++
			} else if !eq && !known && valueNext {
				// An unknown option after the subcommand takes the next word.
				value = next
				i++
			}
			note(key, a, value, plain)
			continue
		}
		// One-letter options, grouped: each letter is its alias; a letter
		// followed by = or a sign takes the rest as its value, and the last
		// one may take the next word.
		letters := a[1:]
		for j := 0; j < len(letters); j++ {
			l := letters[j : j+1]
			o, known := cdkLookup(l, cdkGlobalOptions)
			if !known {
				o, known = cdkLookup(l, refused())
			}
			if !known && sub == "" {
				word := "-" + l
				if len(letters) > 1 {
					word += " (in " + a + ")"
				}
				return "", found, unplaced(word)
			}
			rest := letters[j+1:]
			if rest != "" && (rest[0] == '=' || !isWordByte(rest[0]) || strings.Trim(rest, "0123456789.") == "") {
				note(l, a, strings.TrimPrefix(rest, "="), j == 0 && rest[0] == '=')
				break
			}
			if rest == "" {
				value := ""
				if known && takesValue(o.kind) && valueNext || !known && valueNext {
					value = next
					i++
				} else if known && o.kind == 'b' && (next == "true" || next == "false") {
					i++
				}
				note(l, a, value, len(letters) == 1)
				break
			}
			note(l, a, "", false)
		}
	}
	return sub, found, ""
}

// isWordByte is whether c is a letter, a digit or _ (a regular
// expression's \w, which yargs's short-option reading uses).
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// samGroupOptions are the options sam itself takes before a subcommand
// (UNVERIFIED: SAM CLI's main command, as Jhon knows it); samGroups its
// subcommands that hold subcommands of their own.
var (
	samGroupOptions = []string{"--debug", "--version", "--info", "--help", "-h"}
	samGroups       = []string{"local", "pipeline", "list", "remote"}
)

// samRead is a sam call's subcommand words (sam local invoke, sam deploy),
// read as click does: before them, and between a group and its
// subcommand, only sam's own options (samGroupOptions) may stand; another
// option or a `--` there fails closed (L104), and problem says why, with
// the fix.
func samRead(args []string) (path []string, problem string) {
	for _, a := range args {
		group := len(path) == 1 && slices.Contains(samGroups, path[0])
		if len(path) > 0 && !group {
			break
		}
		if a == "--" || optionWord(a) {
			name, _, _ := strings.Cut(a, "=")
			if a != "--" && len(path) == 0 && slices.Contains(samGroupOptions, name) {
				continue
			}
			where := "before the subcommand"
			if group {
				where = "between sam " + path[0] + " and its subcommand"
			}
			return path, "its option " + a + " comes " + where + " and is none of sam's own options, so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write it after the subcommand, as in sam <subcommand> " + a + " …"
		}
		path = append(path, a)
	}
	return path, ""
}

// samOption is the value of the option named name (`--name v`,
// `--name=v`) in a sam call's args, before any `--`, and whether it is
// there.
func samOption(args []string, name string) (string, bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v, true
		}
		if a == name {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
	}
	return "", false
}

// ToolFiles is what the bridge knows of the run its calls are made in,
// for judging their configuration files: when the run started and the
// run's own home.
type ToolFiles struct {
	Started time.Time
	Home    string
}

// changedSlack is how far before the run's start a file's change time may
// lie and still count as made in the run: the kernel's file times may run
// a clock tick behind.
const changedSlack = 10 * time.Millisecond

// configChangedProblem is why a call is refused for its configuration file p,
// named as file, that changed while the run ran, with the fix.
func configChangedProblem(tool, file, p string) string {
	return "its " + file + " (" + p + ") changed while this run ran, so what it names (the app, plugins, settings) may be the script's and not the project's, and the bridge hands the owner's credentials only beside the project's own; fix: write " + file + " before the run (the agent edits it, then runs the script), or run that " + tool + " line alone, on a line of its own, where the owner sees it"
}

// cdkJSON is what a cdk.json names that the bridge judges a call by: its
// app, its pre-synth build, its plugins and its profile; empty for none,
// or for a file that is not there or not JSON.
type cdkJSON struct {
	App, Build, Profile string
	Plugins             []string
}

// readCDKJSON is p read as cdk reads its configuration (fs.readJson).
func readCDKJSON(p string) cdkJSON {
	data, err := os.ReadFile(p)
	if err != nil || len(data) > 1<<20 {
		return cdkJSON{}
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return cdkJSON{}
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	out := cdkJSON{App: str("app"), Build: str("build"), Profile: str("profile")}
	switch p := raw["plugin"].(type) {
	case string:
		out.Plugins = []string{p}
	case []any:
		for _, v := range p {
			if s, ok := v.(string); ok {
				out.Plugins = append(out.Plugins, s)
			}
		}
	}
	return out
}

// callHome is the home a call's tool reads: its HOME, else home.
func callHome(call BridgeCall, home string) string {
	if h := envValue(call.Env, "HOME"); filepath.IsAbs(h) {
		return filepath.Clean(h)
	}
	return home
}

// CDKConfigProfile is the profile a cdk call's configuration names when
// its line names none (cdk.json's "profile" in its folder, else
// ~/.cdk.json's in its home), "" for none: cdk takes it over AWS_PROFILE.
func CDKConfigProfile(call BridgeCall, home string) string {
	if p := readCDKJSON(filepath.Join(call.Cwd, "cdk.json")).Profile; p != "" {
		return p
	}
	return readCDKJSON(filepath.Join(callHome(call, home), ".cdk.json")).Profile
}

// ArgProfile is whether a call's line names a profile (--profile).
func ArgProfile(call BridgeCall) bool {
	for _, a := range call.Args {
		if a == "--" {
			break
		}
		if a == "--profile" || strings.HasPrefix(a, "--profile=") {
			return true
		}
	}
	return false
}

// ToolOptionProblem is why a cdk or sam call that would get the owner's
// credentials may not run with its options or its configuration (T286
// S4), "" when it may; with the fix (S11). The accepted worst case (L49) is
// the project's own configuration: what its files name runs beside the
// credentials by design. What the call's own line names, a file that
// changed while this run ran, and a home that is not the run's are the
// script's choice, and refuse it.
//
// cdk: --app and --build run the command line they name, and --plugin
// loads the module it names, into cdk, beside the credentials: refused
// unless they name what the call folder's cdk.json names (its app, its
// build, one of its plugins), written plainly; --proxy and --ca-bundle-path
// move where the signed requests go and whom cdk trusts: refused; cdk docs
// --browser runs the program it names: refused. cdk.json in the call's
// folder, and .cdk.json in its home (the user's defaults: an app, plugins,
// a proxy), that changed while the run ran are refused, and so is a home
// that is not the run's when it holds a .cdk.json. --role-arn, --context,
// --output and --require-approval pass: they move no credential and run
// nothing (a role CloudFormation takes on inside AWS, data the project's
// app reads, the folder of the cloud assembly, whether to ask before a
// deploy).
//
// sam: a samconfig.toml, .yaml or .yml in the call's folder, and the file
// --config-file names, that changed while the run ran are refused. Its
// other options that matter are judged by ContainerCall and MintingProblem.
func ToolOptionProblem(call BridgeCall, f ToolFiles) string {
	switch call.Tool {
	case "cdk":
		return cdkOptionProblem(call, f)
	case "sam":
		for _, name := range []string{"samconfig.toml", "samconfig.yaml", "samconfig.yml"} {
			if p := filepath.Join(call.Cwd, name); changedSince(p, f.Started) {
				return configChangedProblem("sam", name, p)
			}
		}
		if v, ok := samOption(call.Args, "--config-file"); ok && v != "" {
			p := v
			if !filepath.IsAbs(p) {
				p = filepath.Join(call.Cwd, p)
			}
			if changedSince(p, f.Started) {
				return configChangedProblem("sam", "--config-file", p)
			}
		}
	}
	return ""
}

func cdkOptionProblem(call BridgeCall, f ToolFiles) string {
	_, found, problem := cdkRead(call.Args)
	if problem != "" {
		return problem
	}
	cfgPath := filepath.Join(call.Cwd, "cdk.json")
	if changedSince(cfgPath, f.Started) {
		return configChangedProblem("cdk", "cdk.json", cfgPath)
	}
	home := callHome(call, f.Home)
	user := filepath.Join(home, ".cdk.json")
	if changedSince(user, f.Started) {
		return configChangedProblem("cdk", "~/.cdk.json", user)
	}
	if f.Home != "" && home != filepath.Clean(f.Home) {
		if _, err := os.Lstat(user); err == nil {
			return "it runs with HOME=" + home + ", not the run's, and the .cdk.json there can name an app, plugins or a proxy for cdk, so the bridge hands it no credentials; fix: call cdk with the run's HOME, or run that cdk line alone, on a line of its own, where the owner sees it"
		}
	}
	cfg := readCDKJSON(cfgPath)
	names := func(what, has string) string {
		if has == "" {
			return "cdk.json in " + call.Cwd + " names no " + what
		}
		return "cdk.json in " + call.Cwd + " names " + has
	}
	alone := "or run that cdk line alone, on a line of its own, where the owner sees it"
	for _, o := range found {
		switch o.name {
		case "app":
			if o.plain && o.value != "" && o.value == cfg.App {
				continue
			}
			return "its option " + o.word + " names the command line cdk runs as the app, beside the owner's credentials, and the script chose it: the bridge hands credentials only to the app the project's cdk.json names (" + names("app", cfg.App) + "); fix: leave --app out so cdk runs cdk.json's app, or write that app in cdk.json before the run, " + alone
		case "build":
			if o.plain && o.value != "" && o.value == cfg.Build {
				continue
			}
			return "its option " + o.word + " names a command line cdk runs before the app, beside the owner's credentials, and the script chose it: the bridge hands credentials only with the build the project's cdk.json names (" + names("build", cfg.Build) + "); fix: leave --build out, or write it in cdk.json before the run, " + alone
		case "plugin":
			if o.plain && o.value != "" && slices.Contains(cfg.Plugins, o.value) {
				continue
			}
			return "its option " + o.word + " loads the module it names into cdk, beside the owner's credentials, and the script chose it: the bridge hands credentials only with the plugins the project's cdk.json names; fix: leave --plugin out, or list it in cdk.json's plugin before the run, " + alone
		case "proxy", "ca-bundle-path":
			return "its option " + o.word + " moves where a call with the owner's credentials sends its requests, or whom it trusts, so the bridge hands none to it; fix: run that cdk line alone, on a line of its own, where the owner sees it"
		case "browser":
			return "its option " + o.word + " names a program cdk docs starts, beside the owner's credentials, and the script chose it; fix: leave --browser out, " + alone
		}
	}
	return ""
}

// cdkMintingProblem is MintingProblem for cdk: bootstrap's --trust and
// --trust-for-lookup give another account's credentials the trust to deploy
// into this one, and so can a bootstrap --template of the script's; in any
// form yargs reads (cdkRead), the subcommand found past any global option.
func cdkMintingProblem(call BridgeCall, fix string) string {
	sub, found, problem := cdkRead(call.Args)
	if problem != "" {
		return problem
	}
	if sub != "bootstrap" {
		return ""
	}
	for _, o := range found {
		switch o.name {
		case "trust", "trust-for-lookup":
			return "cdk bootstrap --trust gives another account's credentials the trust to deploy into this one, which the bridge never hands to a script (S10)" + fix
		case "template":
			return "cdk bootstrap --template deploys the bootstrap template it names, which can give another account's credentials the trust to deploy into this one, which the bridge never hands to a script (S10)" + fix
		}
	}
	return ""
}

// samMintingProblem is MintingProblem for sam: pipeline bootstrap, and
// pipeline init --bootstrap, which runs it, make an IAM user with an
// access key; the subcommand found past sam's own options (samRead).
func samMintingProblem(call BridgeCall, fix string) string {
	path, problem := samRead(call.Args)
	if problem != "" {
		return problem
	}
	if len(path) < 2 || path[0] != "pipeline" {
		return ""
	}
	_, bootstrap := samOption(call.Args, "--bootstrap")
	if path[1] == "bootstrap" || path[1] == "init" && bootstrap {
		return "sam pipeline bootstrap makes an IAM user with an access key, which the bridge never hands to a script (S10)" + fix
	}
	return ""
}

// ContainerCall is why a sam call that would get the owner's credentials
// starts containers that the docker daemon runs outside every sandbox, ""
// when it starts none: sam local's invoke, start-api, start-lambda and the
// rest (all but generate-event) run the project's functions in containers
// and hand them the call's credentials as variables; --use-container (-u),
// or use_container in samconfig.toml for build or sync, builds in one.
// Such a call runs without the owner's credentials (the bridge's note says
// why): what reaches those containers stays the script's own.
func ContainerCall(call BridgeCall) string {
	if call.Tool != "sam" {
		return ""
	}
	path, _ := samRead(call.Args)
	if len(path) >= 2 && path[0] == "local" && path[1] != "generate-event" {
		return "sam local " + path[1] + " runs the project's functions in containers the docker daemon starts outside every sandbox, and hands them the call's AWS credentials as variables"
	}
	if len(path) == 0 || path[0] != "build" && path[0] != "sync" {
		return ""
	}
	why := "sam " + path[0] + " --use-container builds in a container the docker daemon starts outside every sandbox"
	for _, a := range call.Args {
		if a == "--" {
			break
		}
		// -u, alone or among other one-letter flags (-pu).
		if a == "--use-container" || len(a) >= 2 && len(a) <= 4 && a[0] == '-' && strings.Trim(a[1:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" && strings.Contains(a[1:], "u") {
			return why
		}
	}
	env, _ := samOption(call.Args, "--config-env")
	if env == "" {
		env = "default"
	}
	cfg := "samconfig.toml"
	if v, ok := samOption(call.Args, "--config-file"); ok && v != "" {
		cfg = v
	}
	if !filepath.IsAbs(cfg) {
		cfg = filepath.Join(call.Cwd, cfg)
	}
	data, err := os.ReadFile(cfg)
	if err != nil || len(data) > 1<<20 {
		return ""
	}
	doc, err := toml.Parse(string(data))
	if err != nil {
		return ""
	}
	for _, section := range []string{path[0], "global"} {
		if t := toml.TableAt(doc, env, section, "parameters"); t != nil {
			if v, _ := t.Get("use_container"); v == true || v == "true" {
				return "sam " + path[0] + " with use_container in " + filepath.Base(cfg) + " builds in a container the docker daemon starts outside every sandbox"
			}
		}
	}
	return ""
}

// ContainerFix is the fix for a call ContainerCall names, which ran
// without the owner's credentials.
const ContainerFix = "fix: run that sam line alone, on a line of its own, where the owner sees it, or give the script credentials of its own for a local endpoint"
