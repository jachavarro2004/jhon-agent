// Package settings is the owner's settings: one versioned file by domain,
// ~/.config/jhon/settings.toml (schema 1, S38), read with each value's
// source.
//
// A value is, in order of precedence, its environment variable (today's
// names, JHON_SHELL_* and the rest, keep working), the file, or the
// schema's default; with no file every key takes its default. Each key has
// a type and its accepted values, and the file is judged whole: an unknown
// key, a value of the wrong type or out of range, both runtimes off, or
// engram/codegraph off (required for now) is an error naming the key and
// what it accepts. An unusable environment value is ignored, as the shell
// ignores one today. A key T15.3 removed is no error: Retired lists it with
// why, Load reads its renamed value, and Cleanup drops it (retired.go).
//
// Set edits the file line by line, so the owner's comments and every
// unrelated byte stay; Migrate is the one-time move from the shell's JSON
// files. Project reads a project's LDD rules (openspec/config.yaml),
// read-only. Nothing here imports an optional integration.
package settings

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// Schema is the version of the file this package reads and writes.
const Schema = 1

// Where a value comes from.
const (
	SourceDefault = "default"
	SourceFile    = "file"
	SourceEnv     = "env"
	SourceProject = "project"
)

// A Value is one key's effective value: a bool, an int, a string, or (for
// a project's block keys) a []string.
type Value struct {
	Key    string `json:"key"`
	Value  any    `json:"value"`
	Source string `json:"source"`
	Env    string `json:"env,omitempty"` // the variable, when Source is env
	// The schema's description of the key (T15.15, L179): the engine is the
	// one source of each key's kind, accepted values and default.
	Kind    string   `json:"kind,omitempty"`   // bool, int, enum, name, key, path, paths, names
	Values  []string `json:"values,omitempty"` // an enum's values, in order
	Default any      `json:"default,omitempty"`
	Min     *int     `json:"min,omitempty"` // an int's bounds; no max is unbounded
	Max     *int     `json:"max,omitempty"`
}

// InvalidError is a value the schema does not accept, or a key it does not
// know: what `set` refuses with exit 2.
type InvalidError struct{ Key, Msg string }

func (e *InvalidError) Error() string { return e.Key + ": " + e.Msg }

// FileError is a settings file that cannot be used: unreadable, malformed,
// or holding values the schema refuses.
type FileError struct {
	Path     string
	Problems []string
}

func (e *FileError) Error() string {
	return e.Path + ": " + strings.Join(e.Problems, "; ")
}

// requiredMsg is the refusal of a required integration off (engram, codegraph).
const requiredMsg = "required for now: Jhon's own memory/indexer will make it optional"

type kind int

const (
	kBool kind = iota
	kInt
	kEnum
	kName  // a profile name
	kKey   // a key binding, or off
	kPath  // an absolute path, or one under ~/
	kPaths // a list of folders, each absolute or under ~/
	kNames // a list of program names, each bare: no slash, no whitespace
	// kProfiles is a list of AWS profile names (sandbox.deploy_profiles).
	kProfiles
)

// kindNames are the kinds as `settings list --json` names them.
var kindNames = map[kind]string{kBool: "bool", kInt: "int", kEnum: "enum", kName: "name", kKey: "key", kPath: "path", kPaths: "paths", kNames: "names", kProfiles: "profiles"}

// spec is one key of the schema.
type spec struct {
	key      string
	kind     kind
	def      any
	enum     []string          // kEnum
	aliases  map[string]string // kEnum: an older name, read and set as its value
	min, max int               // kInt; max < 0 is unbounded
	required bool              // only true is accepted, for now
	env      string            // the variable that overrides it
	fromEnv  func(string) (any, bool)
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	keyRe  = regexp.MustCompile(`^[A-Za-z0-9+\-]+$`)
)

// runtimesRule is S38's: at least one runtime is on.
func runtimesRule(get func(string) any) error {
	if get("runtimes.claude_code") == false && get("runtimes.pi") == false {
		return &InvalidError{"runtimes", "at least one of claude_code and pi must be true"}
	}
	return nil
}

// leaf is one decoded value that is not a table, and its key path.
type leaf struct {
	path  []string
	value any
}

// leaves are the decoded document's values, keys sorted at each level. (The
// TOML library's MetaData.Keys at this version aliases the paths it returns,
// so the document is walked instead.)
func leaves(doc map[string]any, prefix []string) []leaf {
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []leaf
	for _, k := range keys {
		path := append(slices.Clone(prefix), k)
		if sub, ok := doc[k].(map[string]any); ok {
			out = append(out, leaves(sub, path)...)
			continue
		}
		out = append(out, leaf{path, doc[k]})
	}
	return out
}

// Load is every key's effective value, in the schema's order; env looks a
// variable up (os.LookupEnv).
func Load(path string, env func(string) (string, bool)) ([]Value, error) {
	vals, _, _, err := fileValues(path)
	if err != nil {
		return nil, err
	}
	var out []Value
	for _, s := range schema() {
		v := Value{Key: s.key, Value: s.def, Source: SourceDefault, Kind: kindNames[s.kind], Values: s.enum}
		if rt, ok := runtimeOfKey[s.key]; ok {
			v.Value = Detected(rt)
		}
		v.Default = v.Value
		if s.kind == kInt {
			lo, hi := s.min, s.max
			v.Min = &lo
			if hi >= 0 {
				v.Max = &hi
			}
		}
		if fv, ok := vals[s.key]; ok {
			v.Value, v.Source = fv, SourceFile
		}
		if s.env != "" {
			if raw, set := env(s.env); set {
				if ev, ok := s.fromEnv(raw); ok {
					v.Value, v.Source, v.Env = ev, SourceEnv, s.env
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// On is whether the bool key is true now: the file at Path() and this
// process's environment. Settings that cannot be read leave it false, so an
// opt-in integration stays off.
func On(key string) bool {
	vals, err := Load(Path(), os.LookupEnv)
	if err != nil {
		return false
	}
	v, _ := Find(vals, key)
	return v.Value == true
}

// runtimeKeys are each runtime's key under [runtimes], by the manifest's
// runtime name.
var runtimeKeys = map[string]string{"claude-code": "runtimes.claude_code", "pi": "runtimes.pi"}

// runtimeOfKey is runtimeKeys the other way.
var runtimeOfKey = map[string]string{"runtimes.claude_code": "claude-code", "runtimes.pi": "pi"}

// runtimeHome and runtimeCommand are where a runtime is detected: its
// directory under the home (the one its renderer writes into) or its
// command on PATH.
var (
	runtimeHome    = map[string]string{"claude-code": ".claude", "pi": ".pi"}
	runtimeCommand = map[string]string{"claude-code": "claude", "pi": "pi"}
)

// Detected is a runtime key's default (T10g, S4): on only where the runtime
// is present, its directory under the home or its command on PATH, so a
// fresh home gets only the core. A value in the file or the environment
// always wins.
func Detected(runtime string) bool {
	if project.Exists(filepath.Join(project.Home(), runtimeHome[runtime])) {
		return true
	}
	_, err := exec.LookPath(runtimeCommand[runtime])
	return err == nil
}

// RuntimeOn is whether runtime (a manifest runtime name: claude-code or pi)
// is on now, and the key that says so. Settings that cannot be read leave
// each runtime at its default, detection (T10j): a broken file never drops
// a runtime the owner works in, nor adds one that is not there. A runtime
// with no key is on.
func RuntimeOn(runtime string) (on bool, key string) {
	on, key, _ = RuntimeSetting(runtime)
	return on, key
}

// RuntimeSetting is RuntimeOn and where its value comes from: SourceDefault
// is the detection (Detected).
func RuntimeSetting(runtime string) (on bool, key, source string) {
	key, ok := runtimeKeys[runtime]
	if !ok {
		return true, "", SourceDefault
	}
	vals, err := Load(Path(), os.LookupEnv)
	if err != nil {
		// A file that cannot be read sets nothing: the default, detection
		// (T10j), never a runtime that is not there.
		return Detected(runtime), key, SourceDefault
	}
	v, _ := Find(vals, key)
	return v.Value != false, key, v.Source
}

// Str is the string key's value now; its default when the settings cannot
// be read.
func Str(key string) string {
	if vals, err := Load(Path(), os.LookupEnv); err == nil {
		if v, ok := Find(vals, key); ok {
			s, _ := v.Value.(string)
			return s
		}
	}
	s, _ := lookup(key)
	str, _ := s.def.(string)
	return str
}

// Find is the value of key among vals.
func Find(vals []Value, key string) (Value, bool) {
	if path, err := splitKey(key); err == nil {
		key = joinKey(path)
	}
	for _, v := range vals {
		if v.Key == key {
			return v, true
		}
	}
	return Value{}, false
}

// Known is whether key is in the schema.
func Known(key string) bool {
	_, ok := lookup(key)
	return ok
}
