package settings

import (
	"bytes"

	"github.com/BurntSushi/toml"
)

// DashboardEnabled reads the dashboard's own setting. It still requires
// readable TOML and a valid schema version, but an unrelated value rejected
// by the full settings schema cannot affect a dashboard launch.
func DashboardEnabled(path string) (bool, error) {
	doc, err := readSettingsDocument(path)
	if err != nil {
		return false, err
	}
	if raw, present := doc["schema"]; present {
		if problem := schemaProblem(raw); problem != "" {
			return false, &FileError{path, []string{problem}}
		}
	}
	s, _ := lookup(Dashboard)
	if raw, present := doc["components"]; present {
		components, ok := raw.(map[string]any)
		if !ok {
			return false, &FileError{path, []string{"components: expected a table"}}
		}
		if raw, present := components["dashboard"]; present {
			if _, table := raw.(map[string]any); table {
				return false, &FileError{path, []string{Dashboard + ": expected a boolean"}}
			}
			value, err := s.check(raw)
			if err != nil {
				return false, &FileError{path, []string{err.Error()}}
			}
			return value == true, nil
		}
	}
	return s.def == true, nil
}

// LegacyDashboardView is a complete settings document with only the dashboard
// key omitted, for renderers which reject that key. Never make an invalid
// owner document valid for a child: it must retain the original fallbacks.
// A nil view means there is nothing to substitute.
func LegacyDashboardView(path string) ([]byte, error) {
	doc, err := readSettingsDocument(path)
	if err != nil {
		return nil, nil
	}
	components, ok := doc["components"].(map[string]any)
	if !ok {
		return nil, nil
	}
	if _, ok := components["dashboard"].(bool); !ok {
		return nil, nil
	}
	if _, _, _, err := validateDocument(path, doc); err != nil {
		return nil, nil
	}
	delete(components, "dashboard")
	if len(components) == 0 {
		delete(doc, "components")
	}
	var view bytes.Buffer
	if err := toml.NewEncoder(&view).Encode(doc); err != nil {
		return nil, err
	}
	return view.Bytes(), nil
}
