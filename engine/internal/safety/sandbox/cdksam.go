package sandbox

// cdk's and sam's own options and configuration for a call that gets the
// owner's credentials (T286 S4, odd/tasks/phase2-guards.md L49, L50, L117):
// the ones that pick the code that runs beside the credentials, or move
// where the credentials or the signed requests go, are refused; the calls
// that need none, or start containers outside every sandbox, run without
// them; a configuration file that changed while the run ran, or that is no
// regular file the bridge reads, refuses the call. The readers fail closed
// as awsWords does for aws (L104).
//
// cdk's options and commands are the installed aws-cdk's own (cdkVersion:
// lib/cli/cli-type-registry.json and lib/cli/parse-command-line-arguments.js,
// read as text, the CLI never run), and its words are read by yargsParse, a
// transcription of the yargs-parser bundled there (lib/index.js
// 325899-326020; yargs ^15): what each kind of option takes as its value,
// and so which word is the subcommand.
//
// sam's are SAM CLI v1.174.1's, read as text (samcli/cli/main.py,
// cli/options.py, cli/command.py, commands/_utils/experimental.py,
// cli/cli_config_file.py, lib/config/samconfig.py and file_manager.py, the
// commands' command.py and cli.py), never run. click's own parser is not in
// that text: by its documented behaviour it takes no abbreviated option
// (sam sets no token_normalize_func), takes `--opt value` and
// `--opt=value`, and reads a subcommand's options only after it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/toml"
)

// cdkVersion is the aws-cdk whose options and commands the tables below
// hold, read 2026-11-29 from ~/.local/lib/node_modules/aws-cdk (the cdk on
// the owner's PATH).
const cdkVersion = "aws-cdk 2.1149.0"

// cdkOption is one of cdk's options: its name as cdk declares it, its
// kind (s a string or a number, a an array of one value per word, b a
// boolean, c a count) and its aliases.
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

// cdkCommandOptions are each of cdk's commands' own options (cdkVersion's
// parse-command-line-arguments.js, checked against cli-type-registry.json;
// every array takes one value per word), by the command's name; its keys
// are cdk's commands, all of them.
var cdkCommandOptions = map[string][]cdkOption{
	"list":  {{"long", 'b', []string{"l"}}, {"show-dependencies", 'b', []string{"d"}}, {"json", 'b', []string{"j"}}},
	"synth": {{"exclusively", 'b', []string{"e"}}, {"validation", 'b', nil}, {"quiet", 'b', []string{"q"}}, {"json", 'b', []string{"j"}}, {"watch", 'b', nil}},
	"bootstrap": {{"bootstrap-bucket-name", 's', []string{"b", "toolkit-bucket-name"}}, {"bootstrap-kms-key-id", 's', nil}, {"example-permissions-boundary", 'b', []string{"epb"}},
		{"custom-permissions-boundary", 's', []string{"cpb"}}, {"apply-permissions-boundary-to-all-roles", 'b', nil}, {"bootstrap-customer-key", 'b', nil}, {"qualifier", 's', nil},
		{"public-access-block-configuration", 'b', nil}, {"deny-external-id", 'b', nil}, {"tags", 'a', []string{"t"}}, {"execute", 'b', nil}, {"trust", 'a', nil},
		{"trust-for-lookup", 'a', nil}, {"untrust", 'a', nil}, {"cloudformation-execution-policies", 'a', nil}, {"force", 'b', []string{"f"}}, {"termination-protection", 'b', nil},
		{"show-template", 'b', nil}, {"json", 'b', []string{"j"}}, {"toolkit-stack-name", 's', nil}, {"template", 's', nil}, {"previous-parameters", 'b', nil},
		{"import-existing-resources", 'b', nil}, {"express", 'b', nil}},
	"gc": {{"action", 's', nil}, {"type", 's', nil}, {"rollback-buffer-days", 's', nil}, {"created-buffer-days", 's', nil}, {"confirm", 'b', nil}, {"toolkit-stack-name", 's', nil},
		{"bootstrap-stack-name", 's', nil}},
	"flags": {{"value", 's', nil}, {"set", 'b', nil}, {"all", 'b', nil}, {"unconfigured", 'b', nil}, {"recommended", 'b', nil}, {"default", 'b', nil},
		{"interactive", 'b', []string{"i"}}, {"safe", 'b', nil}, {"concurrency", 's', []string{"n"}}},
	"deploy": {{"all", 'b', nil}, {"build-exclude", 'a', []string{"E"}}, {"exclusively", 'b', []string{"e"}}, {"require-approval", 's', nil}, {"notification-arns", 'a', nil},
		{"rollback-trigger-alarm-arns", 'a', nil}, {"monitoring-time-minutes", 's', nil}, {"tags", 'a', []string{"t"}}, {"execute", 'b', nil}, {"change-set-name", 's', nil},
		{"method", 's', []string{"m"}}, {"import-existing-resources", 'b', nil}, {"force", 'b', []string{"f"}}, {"parameters", 'a', nil}, {"outputs-file", 's', []string{"O"}},
		{"previous-parameters", 'b', nil}, {"toolkit-stack-name", 's', nil}, {"progress", 's', nil}, {"rollback", 'b', nil}, {"R", 'b', nil}, {"hotswap", 'b', nil},
		{"hotswap-fallback", 'b', nil}, {"hotswap-ecs-minimum-healthy-percent", 's', nil}, {"hotswap-ecs-maximum-healthy-percent", 's', nil},
		{"hotswap-ecs-stabilization-timeout-seconds", 's', nil}, {"watch", 'b', nil}, {"logs", 'b', nil}, {"concurrency", 's', nil}, {"asset-parallelism", 'b', nil},
		{"asset-build-concurrency", 's', nil}, {"asset-prebuild", 'b', nil}, {"ignore-no-stacks", 'b', nil}, {"revert-drift", 'b', nil}, {"express", 'b', nil}},
	"validate":       {{"online", 'b', nil}, {"watch", 'b', nil}},
	"diagnose":       {{"toolkit-stack-name", 's', nil}, {"concurrency", 's', nil}},
	"rollback":       {{"all", 'b', nil}, {"toolkit-stack-name", 's', nil}, {"force", 'b', []string{"f"}}, {"validate-bootstrap-version", 'b', nil}, {"orphan", 'a', nil}},
	"publish-assets": {{"all", 'b', nil}, {"exclusively", 'b', []string{"e"}}, {"force", 'b', []string{"f"}}, {"concurrency", 's', nil}},
	"import": {{"execute", 'b', nil}, {"change-set-name", 's', nil}, {"notification-arns", 'a', nil}, {"toolkit-stack-name", 's', nil}, {"rollback", 'b', nil},
		{"force", 'b', []string{"f"}}, {"record-resource-mapping", 's', nil}, {"resource-mapping", 's', []string{"m"}}, {"resource-mapping-inline", 's', nil}},
	"watch": {{"outputs-file", 's', []string{"O"}}, {"build-exclude", 'a', []string{"E"}}, {"exclusively", 'b', []string{"e"}}, {"change-set-name", 's', nil},
		{"force", 'b', []string{"f"}}, {"toolkit-stack-name", 's', nil}, {"progress", 's', nil}, {"rollback", 'b', nil}, {"R", 'b', nil}, {"hotswap", 'b', nil},
		{"hotswap-fallback", 'b', nil}, {"hotswap-ecs-minimum-healthy-percent", 's', nil}, {"hotswap-ecs-maximum-healthy-percent", 's', nil},
		{"hotswap-ecs-stabilization-timeout-seconds", 's', nil}, {"logs", 'b', nil}, {"concurrency", 's', nil}},
	"destroy": {{"all", 'b', nil}, {"exclusively", 'b', []string{"e"}}, {"force", 'b', []string{"f"}}, {"concurrency", 's', nil}, {"express", 'b', nil}},
	"diff": {{"parameters", 'a', nil}, {"exclusively", 'b', []string{"e"}}, {"context-lines", 's', nil}, {"template", 's', nil}, {"strict", 'b', nil},
		{"security-only", 'b', nil}, {"fail", 'b', nil}, {"fail-on", 's', nil}, {"processed", 'b', nil}, {"quiet", 'b', []string{"q"}},
		{"change-set", 'b', []string{"changeset"}}, {"change-set-name", 's', nil}, {"method", 's', []string{"m"}}, {"import-existing-resources", 'b', nil},
		{"include-moves", 'b', nil}},
	"drift":       {{"fail", 'b', nil}},
	"metadata":    {{"json", 'b', []string{"j"}}},
	"acknowledge": {},
	"notices":     {{"unacknowledged", 'b', []string{"u"}}},
	"init": {{"language", 's', []string{"l"}}, {"list", 'b', nil}, {"generate-only", 'b', nil}, {"lib-version", 's', []string{"V"}}, {"from-path", 's', nil},
		{"template-path", 's', nil}, {"package-manager", 's', nil}, {"project-name", 's', []string{"n"}}},
	"migrate": {{"stack-name", 's', []string{"n"}}, {"language", 's', []string{"l"}}, {"account", 's', nil}, {"region", 's', nil}, {"from-path", 's', nil},
		{"from-stack", 'b', nil}, {"output-path", 's', nil}, {"from-scan", 's', nil}, {"filter", 'a', nil}, {"compress", 'b', nil}},
	"context": {{"reset", 's', []string{"e"}}, {"force", 'b', []string{"f"}}, {"clear", 'b', nil}, {"json", 'b', []string{"j"}}},
	"docs":    {{"browser", 's', []string{"b"}}},
	"doctor":  {},
	"explore": {{"port", 's', nil}},
	"lsp":     {{"features", 'b', nil}},
	"orphan":  {},
	"refactor": {{"additional-stack-name", 'a', nil}, {"dry-run", 'b', nil}, {"override-file", 's', nil}, {"revert", 'b', nil}, {"force", 'b', nil},
		{"toolkit-stack-name", 's', nil}},
	"cli-telemetry": {{"enable", 'b', nil}, {"disable", 'b', nil}, {"status", 'b', nil}},
}

// cdkCommandAliases are cdk's commands' other names.
var cdkCommandAliases = map[string]string{"ls": "list", "synthesize": "synth", "ack": "acknowledge", "doc": "docs"}

// cdkRefused are the options a brokered cdk call is judged for, by the
// command they belong to ("" for a global one): what runs beside the
// credentials (the app, a pre-synth build, a plugin, the browser cdk docs
// starts), where the requests go (a proxy, a CA bundle), what gives another
// account trust (bootstrap's --trust, --trust-for-lookup and a bootstrap
// template of the script's), and the role cdk refactor assumes itself.
var cdkRefused = map[string][]cdkOption{
	"":          {{"app", 's', []string{"a"}}, {"build", 's', nil}, {"plugin", 'a', []string{"p"}}, {"proxy", 's', nil}, {"ca-bundle-path", 's', nil}},
	"docs":      {{"browser", 's', []string{"b"}}},
	"bootstrap": {{"trust", 'a', nil}, {"trust-for-lookup", 'a', nil}, {"template", 's', nil}},
	"refactor":  {{"role-arn", 's', []string{"r"}}},
}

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

// cdkNames is whether key, an option's key as yargs sets it (before any
// .), names o: its name or an alias as written, or, for a key of two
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

// yargsCamel is name camelCased as yargs-parser aliases a name with a dash
// (camelcase: each letter after a dash upper-cased, and one after digits).
func yargsCamel(name string) string {
	var b strings.Builder
	up := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '-' {
			up = true
			continue
		}
		if up && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		up = c >= '0' && c <= '9'
		b.WriteByte(c)
	}
	return b.String()
}

// yargsKinds are the keys yargs-parser knows for opts, each with its
// option's kind: the name, its aliases, and the camelCase of each that has
// a dash (extendAliases).
func yargsKinds(opts ...[]cdkOption) map[string]byte {
	out := map[string]byte{}
	for _, list := range opts {
		for _, o := range list {
			for _, n := range append([]string{o.name}, o.aliases...) {
				out[n] = o.kind
				if strings.Contains(n, "-") {
					out[yargsCamel(n)] = o.kind
				}
			}
		}
	}
	return out
}

// The regular expressions of yargs-parser's loop, as written there.
var (
	yargsNegative    = regexp.MustCompile(`^-([0-9]+(\.[0-9]+)?|\.[0-9]+)$`)
	yargsLongEq      = regexp.MustCompile(`^--.+=`)
	yargsLongEqParts = regexp.MustCompile(`^--?([^=]+)=([\s\S]*)$`)
	yargsNegated     = regexp.MustCompile(`^--no-(.+)`)
	yargsLong        = regexp.MustCompile(`^--.+`)
	yargsDotEq       = regexp.MustCompile(`^-.\..+=`)
	yargsDotEqParts  = regexp.MustCompile(`^-([^=]+)=([\s\S]*)$`)
	yargsDot         = regexp.MustCompile(`^-.\..+`)
	yargsShort       = regexp.MustCompile(`^-[^-]+`)
	yargsDigitFlag   = regexp.MustCompile(`^-[0-9]$`)
	yargsShortNumber = regexp.MustCompile(`^-?\d+(\.\d*)?(e-?\d+)?$`)
	yargsLastNext    = regexp.MustCompile(`^(-|--)[^-]`)
	yargsTrueFalse   = regexp.MustCompile(`^(true|false)$`)
	yargsAlpha       = regexp.MustCompile(`[A-Za-z]`)
	yargsNonWord     = regexp.MustCompile(`\W`)
)

// yargsSet is a key yargs-parser sets: its value ("" for an option's
// default), the word that set it and that word's index; negated for
// --no-<key>.
type yargsSet struct {
	key, value, word string
	at               int
	negated          bool
}

// yargsParse reads args as yargs-parser's loop does (cdkVersion's bundled
// parser, configured as cdk leaves it: boolean-negation, camel-case
// expansion, dot-notation, short-option groups; every array of cdk's takes
// one value), knowing the keys of kinds: the index of each word it leaves
// as a positional (argv._, the subcommand first), each key it sets, and the
// index of a `--` that ended the options (-1 for none). A key it does not
// know takes a value as a string does.
func yargsParse(args []string, kinds map[string]byte) (positional []int, sets []yargsSet, dashdash int) {
	is := func(key string, k byte) bool { return kinds[key] == k }
	optionLike := func(w string) bool { return strings.HasPrefix(w, "-") && !yargsNegative.MatchString(w) }
	for i := 0; i < len(args); i++ {
		a, at := args[i], i
		hasNext := i+1 < len(args)
		next := ""
		if hasNext {
			next = args[i+1]
		}
		set := func(key, value string) { sets = append(sets, yargsSet{key: key, value: value, word: a, at: at}) }
		// eatArray, for an array of one value: the value after =, else the
		// next word when it is no option.
		eatArray := func(key string, eq *string) {
			switch {
			case eq != nil:
				set(key, *eq)
			case !hasNext || optionLike(next):
				set(key, "")
			default:
				set(key, next)
				i++
			}
		}
		// takes ends a word that may take the next one: an array its one
		// value; another kind but a boolean or a count the next word when it
		// is no option (notOption); any kind a following true or false.
		takes := func(key string, notOption bool) {
			switch {
			case is(key, 'a'):
				eatArray(key, nil)
			case hasNext && notOption && !is(key, 'b') && !is(key, 'c'):
				set(key, next)
				i++
			case hasNext && yargsTrueFalse.MatchString(next):
				set(key, next)
				i++
			default:
				set(key, "")
			}
		}
		switch {
		case yargsLongEq.MatchString(a):
			m := yargsLongEqParts.FindStringSubmatch(a)
			v := m[2]
			if is(m[1], 'a') {
				eatArray(m[1], &v)
			} else {
				set(m[1], v)
			}
		case yargsNegated.MatchString(a):
			sets = append(sets, yargsSet{key: yargsNegated.FindStringSubmatch(a)[1], value: "false", word: a, at: at, negated: true})
		case yargsLong.MatchString(a):
			takes(a[2:], !strings.HasPrefix(next, "-") || yargsNegative.MatchString(next))
		case yargsDotEq.MatchString(a):
			m := yargsDotEqParts.FindStringSubmatch(a)
			set(m[1], m[2])
		case yargsDot.MatchString(a) && !yargsNegative.MatchString(a):
			key := a[1:]
			if hasNext && !strings.HasPrefix(next, "-") && !is(key, 'b') && !is(key, 'c') {
				set(key, next)
				i++
			} else {
				set(key, "")
			}
		case yargsShort.MatchString(a) && !yargsNegative.MatchString(a):
			letters := a[1 : len(a)-1]
			broken := false
			for j := 0; j < len(letters); j++ {
				l, rest := letters[j:j+1], a[j+2:]
				if j+1 < len(letters) && letters[j+1] == '=' {
					v := a[j+3:]
					if is(l, 'a') {
						eatArray(l, &v)
					} else {
						set(l, v)
					}
					broken = true
					break
				}
				if rest == "-" {
					set(l, rest)
					continue
				}
				if yargsAlpha.MatchString(l) && yargsShortNumber.MatchString(rest) {
					set(l, rest)
					broken = true
					break
				}
				if j+1 < len(letters) && yargsNonWord.MatchString(letters[j+1:j+2]) {
					set(l, rest)
					broken = true
					break
				}
				set(l, "")
			}
			if last := a[len(a)-1:]; !broken && last != "-" {
				takes(last, !yargsLastNext.MatchString(next) || yargsNegative.MatchString(next))
			}
		case yargsDigitFlag.MatchString(a) && yargsNegative.MatchString(a) && is(a[1:], 'b'):
			set(a[1:], "")
		case a == "--":
			for k := i + 1; k < len(args); k++ {
				positional = append(positional, k)
			}
			return positional, sets, i
		default:
			positional = append(positional, i)
		}
	}
	return positional, sets, -1
}

// cdkRead reads a cdk call's args as yargs does (yargsParse, cdkVersion):
// its subcommand, by its canonical name ("" for none), and every refused
// option (cdkRefused) it sets, anywhere. It fails closed (L104, L117): a
// key before the subcommand that is none of cdk's global options (a
// subcommand's own option there included), a `--` before it, a first word
// that is none of cdk's commands, and a subcommand the two readings (with
// the global options, then with the command's own as well) do not agree
// on, each leave the call unread, and problem says why, with the fix.
func cdkRead(args []string) (sub string, found []cdkFound, problem string) {
	unread := ", so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: "
	globals := yargsKinds(cdkGlobalOptions)
	pos, sets, dashdash := yargsParse(args, globals)
	subAt := -1
	if len(pos) > 0 {
		subAt = pos[0]
	}
	if dashdash >= 0 && subAt > dashdash {
		return "", nil, "it has a -- before the subcommand" + unread + "write the subcommand first, as in cdk <subcommand> [options]"
	}
	for _, s := range sets {
		key, _, _ := strings.Cut(s.key, ".")
		if _, known := globals[key]; !known && (subAt < 0 || s.at < subAt) {
			return "", nil, "its option " + s.word + " comes before the subcommand and is none of cdk's global options (" + cdkVersion + ")" + unread + "write the subcommand first, as in cdk <subcommand> " + s.word + " …"
		}
	}
	if subAt < 0 {
		return "", cdkFoundIn(sets, ""), ""
	}
	word := args[subAt]
	sub = word
	if c, ok := cdkCommandAliases[word]; ok {
		sub = c
	}
	own, isCommand := cdkCommandOptions[sub]
	if !isCommand {
		return "", nil, "cdk has no command '" + word + "' (" + cdkVersion + ")" + unread + "write the command right after cdk, as in cdk deploy …"
	}
	pos2, sets2, _ := yargsParse(args, yargsKinds(cdkGlobalOptions, own))
	if len(pos2) == 0 || pos2[0] != subAt {
		return "", nil, "cdk reads its subcommand otherwise once the options of " + sub + " are known" + unread + "write the subcommand first, as in cdk <subcommand> [options]"
	}
	return sub, cdkFoundIn(sets2, sub), ""
}

// cdkFoundIn are the refused options of sub (cdkRefused) that sets holds;
// a --no-<option> names nothing to run and is none of them.
func cdkFoundIn(sets []yargsSet, sub string) []cdkFound {
	refused := append(slices.Clone(cdkRefused[""]), cdkRefused[sub]...)
	var found []cdkFound
	for _, s := range sets {
		key, _, dotted := strings.Cut(s.key, ".")
		o, ok := cdkLookup(key, refused)
		if !ok || s.negated {
			continue
		}
		exact := !dotted && (key == o.name || slices.Contains(o.aliases, key))
		plain := exact && (s.word == "--"+key || s.word == "-"+key || s.word == "--"+key+"="+s.value || s.word == "-"+key+"="+s.value)
		found = append(found, cdkFound{name: o.name, word: s.word, value: s.value, plain: plain})
	}
	return found
}

// samGroupOptions are the options sam itself takes before a subcommand,
// each a flag: --debug (cli/options.py:24), --beta-features and
// --no-beta-features (commands/_utils/experimental.py:192), --version
// (cli/main.py:119), --info (main.py:121) and -h, --help (cli/command.py:88);
// samGroups its subcommands that hold subcommands of their own, which take
// only -h and --help (commands/local/local.py, pipeline/pipeline.py and
// the lazy groups' help_option_names, cli/lazy_group.py:29).
var (
	samGroupOptions = []string{"--debug", "--beta-features", "--no-beta-features", "--version", "--info", "--help", "-h"}
	samGroups       = []string{"local", "pipeline", "list", "remote"}
)

// samRead is a sam call's subcommand words (sam local invoke, sam deploy),
// read as click does: before them only sam's own options
// (samGroupOptions) may stand, and none between a group and its
// subcommand; another option or a `--` there fails closed (L104), and
// problem says why, with the fix.
func samRead(args []string) (path []string, problem string) {
	for _, a := range args {
		group := len(path) == 1 && slices.Contains(samGroups, path[0])
		if len(path) > 0 && !group {
			break
		}
		if a == "--" || strings.HasPrefix(a, "-") && a != "-" {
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

// samOption is the value of the option named by one of names (`--name v`,
// `--name=v`, `-t v`) in a sam call's args, before any `--`, and whether it
// is there.
func samOption(args []string, names ...string) (string, bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		for _, name := range names {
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
// a clock tick behind. A filesystem that keeps times to the second only
// (FAT, exFAT, HFS+, some network ones) can show a file changed in the
// run's first second as older: the docs say so.
const changedSlack = 10 * time.Millisecond

// configChangedProblem is why a call is refused for its configuration
// file p, named as file, that changed while the run ran, with the fix.
func configChangedProblem(tool, file, p string) string {
	return "its " + file + " (" + p + ") changed while this run ran, so what it names (the app, plugins, settings) may be the script's and not the project's, and the bridge hands the owner's credentials only beside the project's own; fix: write " + file + " before the run (the agent edits it, then runs the script), or run that " + tool + " line alone, on a line of its own, where the owner sees it"
}

// cdkJSON is what a cdk.json names that the bridge judges a call by: its
// app, its pre-synth build, its plugins and its profile; empty for none,
// or for a file that is not JSON.
type cdkJSON struct {
	App, Build, Profile string
	Plugins             []string
}

// readCDKJSON is p read as cdk reads its configuration (fs.readJson),
// through readBounded: present is false when there is no file, problem
// what it is when it is no regular file within configLimit.
func readCDKJSON(p string) (cfg cdkJSON, present bool, problem string) {
	data, _, present, problem := readBounded(p, configLimit)
	if data == nil {
		return cdkJSON{}, present, problem
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return cdkJSON{}, true, ""
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	cfg = cdkJSON{App: str("app"), Build: str("build"), Profile: str("profile")}
	switch v := raw["plugin"].(type) {
	case string:
		cfg.Plugins = []string{v}
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				cfg.Plugins = append(cfg.Plugins, s)
			}
		}
	}
	return cfg, true, ""
}

// envLookup is name's value in env and whether env sets it (the last
// setting wins).
func envLookup(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v, true
		}
	}
	return "", false
}

// callHome is the home a call's cdk reads its .cdk.json in, as node's
// os.homedir() gives it (L117 blocker 2): HOME as written when absolute; a
// HOME that is not, empty included, taken from the call's folder, where
// cdk resolves it (HOME=h reads ./h/.cdk.json, HOME= ./.cdk.json); with no
// HOME, home, the run's (the user's own, as node falls back to it).
func callHome(call BridgeCall, home string) string {
	h, set := envLookup(call.Env, "HOME")
	switch {
	case !set:
		return home
	case filepath.IsAbs(h):
		return filepath.Clean(h)
	default:
		return filepath.Join(call.Cwd, h)
	}
}

// CDKConfigProfile is the profile a cdk call's configuration names when
// its line names none (cdk.json's "profile" in its folder, else
// ~/.cdk.json's in its home, callHome), "" for none: cdk takes it over
// AWS_PROFILE. A file it cannot read names none (ToolOptionProblem
// refuses the call for it).
func CDKConfigProfile(call BridgeCall, home string) string {
	if cfg, _, _ := readCDKJSON(filepath.Join(call.Cwd, "cdk.json")); cfg.Profile != "" {
		return cfg.Profile
	}
	cfg, _, _ := readCDKJSON(filepath.Join(callHome(call, home), ".cdk.json"))
	return cfg.Profile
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
// changed while this run ran, a file that is no regular file the bridge
// reads, and a home that is not the run's are the script's choice, and
// refuse it.
//
// cdk: --app and --build run the command line they name, and --plugin
// loads the module it names, into cdk, beside the credentials: refused
// unless they name what the call folder's cdk.json names (its app, its
// build, one of its plugins), written plainly; --proxy and --ca-bundle-path
// move where the signed requests go and whom cdk trusts: refused; cdk docs
// --browser runs the program it names: refused; cdk refactor --role-arn
// names a role the CLI assumes itself (aws-cdk 2.1149.0 lib/index.js:315489,
// RefactoringContext; :313226): refused. cdk.json in the call's folder, and
// .cdk.json in its home (callHome; the user's defaults: an app, plugins, a
// proxy), that changed while the run ran, or that are no regular file of at
// most configLimit, are refused, and so is a home that is not the run's
// (as written or where its links lead) when it holds a .cdk.json.
// --role-arn elsewhere, --context, --output and --require-approval pass:
// they move no credential and run nothing (a role CloudFormation takes on
// inside AWS, RoleARN at :114223 and :113735; data the project's app reads;
// the folder of the cloud assembly; whether to ask before a deploy).
//
// sam: the samconfig files sam may read (samConfigFiles) that changed
// while the run ran, or that are no regular file of at most configLimit,
// are refused. Its other options that matter are judged by UnbrokeredCall
// and MintingProblem.
func ToolOptionProblem(call BridgeCall, f ToolFiles) string {
	switch call.Tool {
	case "cdk":
		return cdkOptionProblem(call, f)
	case "sam":
		for _, c := range samConfigFiles(call) {
			if changedSince(c.path, f.Started) {
				return configChangedProblem("sam", c.name, c.path)
			}
			if _, present, problem := openBoundedClose(c.path); present && problem != "" {
				return unreadableConfigProblem("sam", c.name, c.path, problem)
			}
		}
	}
	return ""
}

// openBoundedClose is openBounded for a file only judged, not read.
func openBoundedClose(p string) (bool, bool, string) {
	f, present, problem := openBounded(p, configLimit)
	if f != nil {
		f.Close()
	}
	return f != nil, present, problem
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
	cfg, _, why := readCDKJSON(cfgPath)
	if why != "" {
		return unreadableConfigProblem("cdk", "cdk.json", cfgPath, why)
	}
	home := callHome(call, f.Home)
	user := filepath.Join(home, ".cdk.json")
	if changedSince(user, f.Started) {
		return configChangedProblem("cdk", "~/.cdk.json", user)
	}
	if _, present, why := readCDKJSON(user); why != "" {
		return unreadableConfigProblem("cdk", "~/.cdk.json", user, why)
	} else if present && f.Home != "" && project.Realish(home) != project.Realish(f.Home) {
		return "it runs with HOME=" + home + ", not the run's, and the .cdk.json there can name an app, plugins or a proxy for cdk, so the bridge hands it no credentials; fix: call cdk with the run's HOME, or run that cdk line alone, on a line of its own, where the owner sees it"
	}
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
		case "role-arn":
			return "its option " + o.word + " names a role, and cdk refactor assumes the role it names itself, with the owner's credentials (every other subcommand of " + cdkVersion + " gives that role to CloudFormation), so the bridge hands none to it; fix: leave --role-arn out, so cdk refactor takes the bootstrap's own role, " + alone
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
// pipeline init --bootstrap, which runs it (commands/pipeline/init/
// interactive_init_flow.py:169-187), make an IAM user with an access key;
// the subcommand found past sam's own options (samRead).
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

// samConfigFile is a samconfig a sam call may read: its path, and how a
// refusal names it.
type samConfigFile struct{ name, path string }

// samConfigExts are the forms sam reads its configuration in, by priority
// (lib/config/file_manager.py:336; JSON is disabled there).
var samConfigExts = []string{".toml", ".yaml", ".yml"}

// samConfigDirs are the folders sam may look for its samconfig in: the
// call's folder, and the folder of the template -t, --template or
// --template-file names (commands/_utils/options.py:95, read by
// cli/cli_config_file.py:222 when that option is on the line).
func samConfigDirs(call BridgeCall) []string {
	dirs := []string{call.Cwd}
	if t, ok := samOption(call.Args, "-t", "--template", "--template-file"); ok && t != "" {
		if d := filepath.Dir(project.Resolve(call.Cwd, t)); d != call.Cwd {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// samConfigFiles are the samconfig files a sam call may read
// (cli/cli_config_file.py:222-238, lib/config/samconfig.py:248-279): in
// each of its folders (samConfigDirs) samconfig.toml, .yaml and .yml, and
// the file --config-file names, absolute or from each folder.
func samConfigFiles(call BridgeCall) []samConfigFile {
	var out []samConfigFile
	cfg, named := samOption(call.Args, "--config-file")
	for _, d := range samConfigDirs(call) {
		for _, ext := range samConfigExts {
			out = append(out, samConfigFile{"samconfig" + ext, filepath.Join(d, "samconfig"+ext)})
		}
		if named && cfg != "" {
			p := cfg
			if !filepath.IsAbs(p) {
				p = filepath.Join(d, p)
			}
			out = append(out, samConfigFile{"--config-file", p})
		}
	}
	return out
}

// samConfigValue is key in the samconfig sam reads for call's command
// cmdKey (its words joined by _, as samconfig.py:287 does), under
// [<env>.<cmdKey>.parameters] over [<env>.global.parameters]
// (samconfig.py:61-95), env the --config-env or "default": the file
// --config-file names, else the first of samconfig.toml, .yaml, .yml in
// the template's folder or the call's; in TOML or YAML. nil when no file
// holds it, or the file cannot be read (ToolOptionProblem refuses such a
// call first).
func samConfigValue(call BridgeCall, cmdKey, key string) (any, string) {
	env, _ := samOption(call.Args, "--config-env")
	if env == "" {
		env = "default"
	}
	dirs := samConfigDirs(call)
	dir := dirs[len(dirs)-1]
	file := ""
	if cfg, ok := samOption(call.Args, "--config-file"); ok && cfg != "" {
		file = cfg
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
	} else {
		for _, ext := range samConfigExts {
			p := filepath.Join(dir, "samconfig"+ext)
			if _, err := os.Lstat(p); err == nil {
				file = p
				break
			}
		}
	}
	if file == "" {
		return nil, ""
	}
	data, _, _, _ := readBounded(file, configLimit)
	if data == nil {
		return nil, ""
	}
	var doc map[string]any
	switch filepath.Ext(file) {
	case ".toml":
		t, err := toml.Parse(string(data))
		if err != nil {
			return nil, ""
		}
		doc = tomlMap(t)
	case ".yaml", ".yml":
		if yaml.Unmarshal(data, &doc) != nil {
			return nil, ""
		}
	default:
		return nil, ""
	}
	at := func(m map[string]any, path ...string) map[string]any {
		for _, k := range path {
			next, _ := m[k].(map[string]any)
			m = next
		}
		return m
	}
	for _, cmd := range []string{cmdKey, "global"} {
		if v, ok := at(doc, env, cmd, "parameters")[key]; ok {
			return v, filepath.Base(file)
		}
	}
	return nil, ""
}

// tomlMap is t as plain maps, for reading it as YAML is read.
func tomlMap(t *toml.Table) map[string]any {
	out := map[string]any{}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		if sub, ok := toml.AsTable(v); ok {
			out[k] = tomlMap(sub)
		} else {
			out[k] = v
		}
	}
	return out
}

// truthy is whether v, a samconfig value, is true.
func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	}
	return false
}

// UnbrokeredCall is why a sam call that would get the owner's credentials
// runs without them, "" when it gets them (the run's note says why, with
// ContainerFix). From SAM CLI v1.174.1's source:
//
//   - every sam local subcommand is marked requires_credentials=False
//     (commands/local/*/cli.py), and invoke, start-api and start-lambda run
//     the project's functions in containers the docker daemon starts outside
//     every sandbox, with the credentials of the call's session
//     (commands/local/lib/local_lambda.py:405-416, 438-479);
//   - sam build is marked requires_credentials=False
//     (commands/build/command.py:78), and with --use-container, an image
//     function or --hook-name it runs containers or a hook beside them;
//   - sam pipeline init is marked requires_credentials=False
//     (commands/pipeline/init/cli.py:29), and with --bootstrap, on its line
//     or in its samconfig, and a yes on its input, runs pipeline bootstrap
//     (init/interactive_init_flow.py:169-187), which makes an IAM user;
//   - sam init needs none (its source was not in the text read): its
//     --location brings a template of anyone's;
//   - sam sync with --use-container (-u, commands/_utils/options.py:872-880)
//     or use_container in the samconfig it reads builds in such a container.
func UnbrokeredCall(call BridgeCall) string {
	if call.Tool != "sam" {
		return ""
	}
	path, _ := samRead(call.Args)
	if len(path) == 0 {
		return ""
	}
	none := " needs no credentials (SAM CLI marks it requires_credentials=False)"
	switch path[0] {
	case "local":
		if len(path) < 2 {
			return ""
		}
		switch path[1] {
		case "invoke", "start-api", "start-lambda":
			return "sam local " + path[1] + " runs the project's functions in containers the docker daemon starts outside every sandbox, and hands them the call's AWS credentials as variables"
		}
		return "sam local " + path[1] + none
	case "build":
		return "sam build" + none + ", and with --use-container, an image function or --hook-name it runs containers or a hook beside them"
	case "init":
		return "sam init needs no credentials, and its --location can bring a template of anyone's"
	case "pipeline":
		if len(path) >= 2 && path[1] == "init" {
			return "sam pipeline init" + none + ", and with --bootstrap, in its samconfig too, and a yes on its input it runs sam pipeline bootstrap, which makes an IAM user with an access key"
		}
	case "sync":
		for _, a := range call.Args {
			if a == "--" {
				break
			}
			// -u, alone or among other one-letter flags (-pu).
			if a == "--use-container" || len(a) >= 2 && len(a) <= 4 && a[0] == '-' && strings.Trim(a[1:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" && strings.Contains(a[1:], "u") {
				return "sam sync --use-container builds in a container the docker daemon starts outside every sandbox"
			}
		}
		if v, file := samConfigValue(call, "sync", "use_container"); truthy(v) {
			return "sam sync with use_container in " + file + " builds in a container the docker daemon starts outside every sandbox"
		}
	}
	return ""
}

// ContainerFix is the fix for a call UnbrokeredCall names, which ran
// without the owner's credentials.
const ContainerFix = "fix: run that sam line alone, on a line of its own, where the owner sees it, or give the script credentials of its own for a local endpoint"
