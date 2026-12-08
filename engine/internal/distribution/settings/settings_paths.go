package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// openable is whether p names a folder a kPaths key may hold: absolute or
// under ~/, and not /, the home folder, or a folder above it.
func openable(p string) bool {
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") {
		return false
	}
	abs, home := Expand(p), filepath.Clean(project.Home())
	return abs != string(filepath.Separator) && !project.Within(home, abs)
}

// Expand is a settings path made absolute: one under ~/ is under the home
// folder; cleaned.
func Expand(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(project.Home(), rest)
	}
	return filepath.Clean(p)
}

// Paths is the kPaths key's folders now, each absolute (Expand); none when
// the settings cannot be read.
func Paths(key string) []string {
	vals, err := Load(Path(), os.LookupEnv)
	if err != nil {
		return nil
	}
	v, _ := Find(vals, key)
	list, _ := v.Value.([]string)
	var out []string
	for _, p := range list {
		out = append(out, Expand(p))
	}
	return out
}

// Names is the kNames key's names now, as written; none when the settings
// cannot be read.
func Names(key string) []string {
	vals, err := Load(Path(), os.LookupEnv)
	if err != nil {
		return nil
	}
	v, _ := Find(vals, key)
	list, _ := v.Value.([]string)
	return list
}

// same is whether two values of one key are equal; a list is compared entry
// by entry.
func same(a, b any) bool { return reflect.DeepEqual(a, b) }

// Accepted is what key accepts, in words; "" for an unknown key.
func Accepted(key string) string {
	s, ok := lookup(key)
	if !ok {
		return ""
	}
	return s.accepted()
}

// check is v as the key holds it, or the error naming what it accepts.
// v is what TOML decoding gives: bool, int64, string.
func (s spec) check(v any) (any, error) {
	bad := func() error {
		return &InvalidError{s.key, fmt.Sprintf("%s is not accepted (accepted: %s)", show(v), s.accepted())}
	}
	switch s.kind {
	case kBool:
		b, ok := v.(bool)
		if !ok {
			return nil, bad()
		}
		if s.required && !b {
			return nil, &InvalidError{s.key, requiredMsg}
		}
		return b, nil
	case kInt:
		n, ok := v.(int64)
		if !ok || n < int64(s.min) || s.max >= 0 && n > int64(s.max) {
			return nil, bad()
		}
		return int(n), nil
	case kPaths:
		return s.list(v, openable)
	case kNames:
		return s.list(v, deployTool)
	case kProfiles:
		return s.list(v, awsProfile)
	}
	str, ok := v.(string)
	if !ok {
		return nil, bad()
	}
	switch s.kind {
	case kEnum:
		if now, alias := s.aliases[str]; alias {
			str = now
		}
		ok = slices.Contains(s.enum, str)
	case kName:
		ok = nameRe.MatchString(str)
	case kKey:
		ok = str == "off" || keyRe.MatchString(str)
	case kPath:
		ok = filepath.IsAbs(str) || strings.HasPrefix(str, "~/") && len(str) > len("~/")
	}
	if !ok {
		return nil, bad()
	}
	return str, nil
}

// show is a value as the owner wrote it: a string quoted.
func show(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return fmt.Sprint(v)
}

// Path is the settings file: JHON_SETTINGS, else
// $XDG_CONFIG_HOME/jhon/settings.toml, else ~/.config/jhon/settings.toml.
func Path() string {
	if p := os.Getenv("JHON_SETTINGS"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "jhon", "settings.toml")
	}
	return filepath.Join(project.Home(), ".config", "jhon", "settings.toml")
}
