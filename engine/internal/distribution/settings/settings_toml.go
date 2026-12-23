package settings

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// fileValues reads and judges a settings file: its values by key, the keys
// sorted, and the retired keys it holds. An absent file is no values.
func fileValues(path string) (map[string]any, []string, []Note, error) {
	doc, err := readSettingsDocument(path)
	if err != nil {
		return nil, nil, nil, err
	}
	return validateDocument(path, doc)
}

// parse judges a settings document: each key against the schema, a retired
// key as a note (its renamed value read, retired.go), then the rules across
// keys.
func parse(path, text string) (map[string]any, []string, []Note, error) {
	doc, err := decodeSettings(path, text)
	if err != nil {
		return nil, nil, nil, err
	}
	return validateDocument(path, doc)
}

func readSettingsDocument(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &FileError{path, []string{err.Error()}}
	}
	return decodeSettings(path, string(b))
}

func decodeSettings(path, text string) (map[string]any, error) {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return nil, &FileError{path, []string{err.Error()}}
	}
	return doc, nil
}

func schemaProblem(v any) string {
	if n, ok := v.(int64); !ok || n != Schema {
		return fmt.Sprintf("schema: %s is not accepted (accepted: %d)", show(v), Schema)
	}
	return ""
}

func validateDocument(path string, doc map[string]any) (map[string]any, []string, []Note, error) {
	vals := map[string]any{}
	var order, problems []string
	var notes []Note
	migrated := map[string]any{}
	for _, leaf := range leaves(doc, nil) {
		key, v := joinKey(leaf.path), leaf.value
		if key == "schema" {
			if problem := schemaProblem(v); problem != "" {
				problems = append(problems, problem)
			}
			continue
		}
		if note, ok := retire(key, v); ok {
			notes = append(notes, note)
			for k, mv := range note.values {
				migrated[k] = mv
			}
			continue
		}
		s, known := lookup(key)
		if !known {
			problems = append(problems, key+": unknown key")
			continue
		}
		if key == "sandbox.deploy_tools" {
			v = withoutRunners(v)
		}
		got, err := s.check(v)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		vals[key] = got
		order = append(order, key)
	}
	// A retired key whose new key the file sets itself is ignored: the
	// explicit key wins, and migrating only drops the retired one (T15.9).
	for i, n := range notes {
		for k := range n.values {
			if _, set := vals[k]; set {
				notes[i].Ignored, notes[i].Now, notes[i].values = k, "", nil
				delete(migrated, k)
			}
		}
	}
	// A renamed value reads under its key, unless the file sets that key itself.
	for k, mv := range migrated {
		if _, set := vals[k]; !set {
			vals[k] = mv
			order = append(order, k)
		}
	}
	if len(problems) == 0 {
		if err := runtimesRule(func(k string) any {
			if v, ok := vals[k]; ok {
				return v
			}
			s, _ := lookup(k)
			return s.def
		}); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return nil, nil, nil, &FileError{path, problems}
	}
	return vals, order, notes, nil
}

// splitKey reads a dotted key: bare segments, "basic" or 'literal' quoted
// ones, spaces around the dots.
func splitKey(s string) ([]string, error) {
	path, rest, err := readKey(s)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rest) != "" {
		return nil, fmt.Errorf("'%s' is not a key", s)
	}
	return path, nil
}

// readKey reads a key path from the start of s, returning the rest.
func readKey(s string) ([]string, string, error) {
	var path []string
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, "", fmt.Errorf("'%s' is not a key", s)
		}
		switch s[i] {
		case '"':
			j := i + 1
			var b strings.Builder
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				b.WriteByte(s[j])
				j++
			}
			if j >= len(s) {
				return nil, "", fmt.Errorf("'%s' is not a key", s)
			}
			path, i = append(path, b.String()), j+1
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, "", fmt.Errorf("'%s' is not a key", s)
			}
			path, i = append(path, s[i+1:i+1+j]), i+2+j
		default:
			j := i
			for j < len(s) && isBare(s[j]) {
				j++
			}
			if j == i {
				return nil, "", fmt.Errorf("'%s' is not a key", s)
			}
			path, i = append(path, s[i:j]), j
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		return path, s[i:], nil
	}
}

func isBare(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// quoteSegment is a key segment as TOML writes it: bare when it can be.
func quoteSegment(s string) string {
	for i := 0; i < len(s); i++ {
		if !isBare(s[i]) {
			return tomlString(s)
		}
	}
	if s == "" {
		return `""`
	}
	return s
}

func joinKey(path []string) string {
	out := make([]string, len(path))
	for i, p := range path {
		out[i] = quoteSegment(p)
	}
	return strings.Join(out, ".")
}

// tomlString is s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// tomlValue is v as TOML writes it.
func tomlValue(v any) string {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case string:
		return tomlString(x)
	case []string:
		items := make([]string, len(x))
		for i, p := range x {
			items[i] = tomlString(p)
		}
		return "[" + strings.Join(items, ", ") + "]"
	}
	return tomlString(fmt.Sprint(v))
}
