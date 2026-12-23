package settings

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
)

// Environment readers, each as the shell reads its variable today.
func envBoolIs1(v string) (any, bool) { return v == "1", v != "" }
func envOnOff(v string) (any, bool)   { return v == "on", v == "on" || v == "off" }
func envKey(v string) (any, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "off") {
		return "off", true
	}
	return v, keyRe.MatchString(v)
}

// envStall is JHON_SHELL_STALL_SECONDS and JHON_SHELL_THINKING_STALL_SECONDS:
// a whole number of seconds, 0 or more.
func envStall(v string) (any, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return n, err == nil && n >= 0 && !strings.HasPrefix(strings.TrimSpace(v), "+")
}

// envCompactAt is JHON_SHELL_COMPACT_AT: off or 0 leaves compaction to pi,
// which 100 says; a whole number from 1 to 99 is the share.
func envCompactAt(v string) (any, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "off" || v == "0" {
		return 100, true
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n > 0 && n < 100
}

// schema is every key, in the order list shows them, read each time from
// the integrations' manifests (a test's set too: integrations.Use).
func schema() []spec {
	s := []spec{
		{key: "runtimes.claude_code", kind: kBool, def: true},
		{key: "runtimes.pi", kind: kBool, def: true},
		{key: Dashboard, kind: kBool, def: true},
	}
	// The integrations' own keys, integrations.<name>, by their manifests'
	// order (integrations/<name>/manifest.yaml, T58a): a required one takes
	// only true; an optional one false turns it off as its manifest's
	// when_off says (T58b, L1167). A manifest setting in a runtime's
	// namespace comes later (manifestKeys).
	s = append(s, manifestKeys(func(m integrations.Manifest) bool { return m.Setting == "integrations."+m.Name })...)
	s = append(s, []spec{
		{key: "integrations.telemetry", kind: kBool, def: false, env: "JHON_TELEMETRY", fromEnv: envOnOff},
		// T15.7 (L97): one palette, Jhon's own Rose Ink or the desktop palette
		// file (T50f: "ryoku" is its older name).
		{key: "integrations.theme.palette", kind: kEnum, def: "rose-ink", enum: []string{"rose-ink", "desktop"}, aliases: map[string]string{"ryoku": "desktop"}},
	}...)
	// The integrations' settings in a runtime's namespace, by their
	// manifests' order: m365's claude_code.connectors (T42a, L403), the
	// claude.ai account connectors in a Claude Code Jhon session, off by
	// default (jhon start keeps them out). It stays a key, first and off by
	// default, in a set where no manifest names it (T58c, L1193).
	runtimeKeys := manifestKeys(func(m integrations.Manifest) bool { return m.Setting != "integrations."+m.Name })
	if !slices.ContainsFunc(runtimeKeys, func(k spec) bool { return k.key == Connectors }) {
		runtimeKeys = append([]spec{{key: Connectors, kind: kBool, def: false}}, runtimeKeys...)
	}
	s = append(s, runtimeKeys...)
	s = append(s, []spec{
		// T135 (L1055): in both runtimes, a main session's turn that ends with a
		// reply announcing an action of its own, undone, is sent back once to
		// do it or say why not (hook/announcestop.go); false lets it end.
		{key: "agents.act_on_announce", kind: kBool, def: true},
		// T347 (L397): a main session's start removes what an archived
		// change left behind that is all on the default branch
		// (ldd.CleanArchived); false leaves it to the owner, `jhon status`
		// still naming it.
		{key: "ldd.clean_archived", kind: kBool, def: true},
		// T128a (L872, odd/proposals/t128-sandbox.md): whether the runtimes run
		// each model-chosen command in the OS sandbox, on by default where
		// the sandbox can run since T128f (sandbox.Mode reads the default as
		// off where the probe starts no sandbox, and off Linux, D3), and the
		// folders a sandboxed command may write besides the project's.
		{key: "sandbox.mode", kind: kEnum, def: "on", enum: []string{"on", "off"}},
		{key: "sandbox.allow_write", kind: kPaths, def: []string{}},
		// odd/tasks/sandbox-deploy-tools.md S2: the owner's deploy tools (aws,
		// cdk, sam, terraform), which a line runs outside the sandbox as it
		// runs docker (sandbox.ProfileAt); empty by default.
		{key: "sandbox.deploy_tools", kind: kNames, def: []string{}},
		// T286 S3b (L92, the owner's choice): the AWS profiles the bridge may
		// hand a script's deploy tool credentials for; empty by default, and
		// read outside the sandbox, where the settings are the owner's.
		{key: "sandbox.deploy_profiles", kind: kProfiles, def: []string{}},
		// T249 L37: whether a sandboxed command may reach the container
		// sockets (rootless docker's and podman's under the runtime dir), off
		// by default: through one a container can write anywhere the owner
		// can, so status and doctor name it as an escape the owner accepted.
		{key: "sandbox.docker", kind: kBool, def: false},
		{key: "pi.profile", kind: kName, def: "default"},
		{key: "shell.appearance.animations", kind: kEnum, def: "full", enum: []string{"full", "off"}},
		{key: "shell.appearance.ascii", kind: kBool, def: false, env: "JHON_SHELL_ASCII", fromEnv: envBoolIs1},
		{key: "shell.appearance.icons", kind: kEnum, def: "geometric", enum: []string{"geometric", "emoji"}},
		{key: "shell.appearance.status", kind: kEnum, def: "auto", enum: []string{"auto", "hidden"}},
		// T15.12d (L153 answers 1-2): the Gentle Shell's card style and chrome surface, its defaults first.
		{key: "shell.appearance.cards", kind: kEnum, def: "float", enum: []string{"float", "neon"}},
		{key: "shell.appearance.surface", kind: kEnum, def: "transparent", enum: []string{"transparent", "tinted"}},
		// L195: the pane's density; compact by default, the owner's choice (L1498).
		{key: "shell.appearance.density", kind: kEnum, def: "compact", enum: []string{"comfortable", "compact", "minimal"}},
		// T155 (L1377, L1394): the context ladder is these two keys. The main
		// session compacts at compact_at of its window or past compact_tokens,
		// whichever is first (T115a, T121); the fresh-session notice comes ten
		// points of the window before compact_at (at least 1%) or at three
		// quarters of compact_tokens; the delegation notice (T115e) at half of
		// compact_tokens or 15% of the window. compact_tokens 0 turns every
		// token rung off. fresh_session_at, fresh_session_tokens and
		// backstop_tokens are retired (retired.go).
		{key: "shell.behaviour.compact_at", kind: kInt, def: 60, min: 1, max: 100, env: "JHON_SHELL_COMPACT_AT", fromEnv: envCompactAt},
		{key: "shell.behaviour.compact_tokens", kind: kInt, def: 200000, min: 0, max: -1},
		// T122 (L762 F2): past this many tokens or 40% of the window, whichever
		// is first, a sub-agent child hears once to wrap up and return
		// path:line evidence; 0 turns it off. T155 dropped the cap that refused
		// its tool calls (child_cap_tokens, retired): a context is the owner's.
		{key: "shell.behaviour.child_backstop_tokens", kind: kInt, def: 80000, min: 0, max: -1},
		// The seconds of API silence before the shell aborts a turn and sends one
		// continue, on a direct API provider with thinking off or minimal; 0 turns
		// all stall recovery off. On claude-bridge or while the model thinks the
		// threshold is thinking_stall_seconds instead, 0 there never recovering (T38, L382).
		{key: "shell.behaviour.stall_seconds", kind: kInt, def: 75, min: 0, max: -1, env: "JHON_SHELL_STALL_SECONDS", fromEnv: envStall},
		{key: "shell.behaviour.thinking_stall_seconds", kind: kInt, def: 300, min: 0, max: -1, env: "JHON_SHELL_THINKING_STALL_SECONDS", fromEnv: envStall},
		{key: "shell.behaviour.double_esc_cancel", kind: kBool, def: false, env: "JHON_SHELL_DOUBLE_ESC_CANCEL", fromEnv: envOnOff},
		{key: "shell.keys.panel", kind: kKey, def: "alt+j", env: "JHON_SHELL_JHON_KEY", fromEnv: envKey},
		// T167 (L1438): the key that opens /jhon:agents, shell.keys.tasks until
		// v0.4 (retired.go moves an old value); its variable keeps its name.
		{key: "shell.keys.agents", kind: kKey, def: "alt+s", env: "JHON_SHELL_TASKS_KEY", fromEnv: envKey},
		// T174-S5b (L1495): the key that opens /jhon:jobs; alt+o, which pi
		// binds nowhere and the shell's other keys do not take.
		{key: "shell.keys.jobs", kind: kKey, def: "alt+o", env: "JHON_SHELL_JOBS_KEY", fromEnv: envKey},
		// T174-S5b (L1493-L1495): the usage view (/jhon:usage) and the todo
		// list's fold, back after T174 S1 had retired them.
		{key: "shell.keys.usage", kind: kKey, def: "alt+u", env: "JHON_SHELL_USAGE_KEY", fromEnv: envKey},
		{key: "shell.keys.todos", kind: kKey, def: "alt+t", env: "JHON_SHELL_TODO_KEY", fromEnv: envKey},
		// T169 (L1438): shell.keys.rail and shell.keys.commands went with the
		// panel sheet and the command palette; T174 (L1462): shell.keys.changes
		// with the changes view (retired.go).
	}...)
	return s
}

// Connectors is the switch of the claude.ai account connectors in a Claude
// Code Jhon session (T42a, L403): m365's manifest setting, and a key
// whether or not a manifest names it, since jhon start keeps the
// connectors out unless it is on (T58c, L1193).
const Connectors = "claude_code.connectors"

// Dashboard gates starting or replacing the local dashboard server.
const Dashboard = "components.dashboard"

// manifestKeys are the boolean keys of the manifests which, by Order, a
// required one taking only true.
func manifestKeys(which func(integrations.Manifest) bool) []spec {
	var s []spec
	for _, m := range integrations.All() {
		if m.Setting != "" && which(m) {
			s = append(s, spec{key: m.Setting, kind: kBool, def: m.Default, required: m.Required})
		}
	}
	return s
}

// extraPrefix is the passthrough section T15.3 removed (retired.go reads what it held).
const extraPrefix = "shell.extra."

// Keys are the schema's keys, in order.
func Keys() []string {
	keys := schema()
	out := make([]string, len(keys))
	for i, s := range keys {
		out[i] = s.key
	}
	return out
}

func lookup(key string) (spec, bool) {
	if path, err := splitKey(key); err == nil {
		key = joinKey(path)
	}
	for _, s := range schema() {
		if s.key == key {
			return s, true
		}
	}
	return spec{}, false
}

// Accepted is what a key accepts, in words.
func (s spec) accepted() string {
	if s.required {
		return "true (required for now)"
	}
	switch s.kind {
	case kBool:
		return "true, false"
	case kInt:
		if s.max < 0 {
			return fmt.Sprintf("a whole number, %d or more", s.min)
		}
		return fmt.Sprintf("a whole number from %d to %d", s.min, s.max)
	case kEnum:
		var out []string
		for _, e := range s.enum {
			if e == "" {
				e = `"" (none)`
			}
			for old, now := range s.aliases {
				if now == e {
					e += " (" + old + ", its older name)"
				}
			}
			out = append(out, e)
		}
		return strings.Join(out, ", ")
	case kName:
		return "a profile name (letters, digits, '.', '_', '-')"
	case kKey:
		return "a key such as alt+j, or off"
	case kPath:
		return "an absolute path, or one under ~/"
	case kPaths:
		return "a list of folders, each an absolute path or one under ~/, never /, the home folder or one above it; jhon settings set takes them separated by commas, and refuses a new one the sandbox does not open (a file, a hidden part in its path such as ~/.config or ~/.local, an XDG configuration, data or state home, or a path the sandbox hides or keeps read-only: jhon sandbox --help)"
	case kProfiles:
		return `a list of AWS profile names, each of letters, digits, '.', '_', '@' or '-', such as default,prod; jhon settings set takes them separated by commas, and "" for none`
	case kNames:
		return `a list of program names, each a bare name with no / and no whitespace, such as aws,cdk,sam, and none of the shells, wrappers, terminals, editors, interpreters, remote shells or script runners Jhon knows (bash, env, sudo, xargs, python, node, ssh, make, npx and the like, in any case and with any version suffix), nor jhon, an agent runtime (claude, pi, codex) or another program Jhon's guard reads as running one (rtk, herdr, git, pipenv and the like); jhon settings set takes them separated by commas, and "" for none`
	}
	return ""
}

// list is v as a kPaths or kNames key holds it: every entry as written,
// each one the key accepts (openable, deployTool). v is a TOML array, or the
// list a command line gave.
func (s spec) list(v any, accepts func(string) bool) (any, error) {
	var items []any
	switch x := v.(type) {
	case []any:
		items = x
	case []string:
		for _, p := range x {
			items = append(items, p)
		}
	default:
		return nil, &InvalidError{s.key, fmt.Sprintf("%s is not accepted (accepted: %s)", show(v), s.accepted())}
	}
	out := []string{}
	for _, item := range items {
		p, ok := item.(string)
		if ok && s.kind == kNames {
			if why := runnerWhy(p); why != "" {
				return nil, &InvalidError{s.key, fmt.Sprintf("%s is not accepted: %s; listed, a line of it would run outside the sandbox with everything it runs (accepted: %s)", show(item), why, s.accepted())}
			}
		}
		if !ok || !accepts(p) {
			return nil, &InvalidError{s.key, fmt.Sprintf("%s is not accepted (accepted: %s)", show(item), s.accepted())}
		}
		out = append(out, p)
	}
	return out, nil
}
