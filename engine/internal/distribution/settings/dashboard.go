package settings

import (
	"errors"
	"os"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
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

// IsDashboardKey recognizes CLI spellings of the dashboard setting using
// the same key normalization as Set.
func IsDashboardKey(key string) bool {
	segs, err := splitKey(key)
	return err == nil && joinKey(segs) == Dashboard
}

// ReadRollbackOptions inspects one live document. Dashboard presence matters
// even if other keys are invalid. Runtime opt-outs are effective only if the
// document passes the same validation the renderer uses before detection.
func ReadRollbackOptions(path string) (dashboard bool, disabled map[string]string, err error) {
	data, err := boundedfile.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	doc, err := decodeSettings(path, string(data))
	if err != nil {
		return false, nil, err
	}
	if raw, present := doc["components"]; present {
		components, ok := raw.(map[string]any)
		if !ok {
			return false, nil, &FileError{path, []string{"components: expected a table"}}
		}
		_, dashboard = components["dashboard"]
	}
	values, _, _, err := validateDocument(path, doc)
	if err != nil {
		return dashboard, nil, nil // runtime settings fall back to detection
	}
	disabled = make(map[string]string)
	for runtime, key := range runtimeKeys {
		if values[key] == false {
			disabled[runtime] = key
		}
	}
	return dashboard, disabled, nil
}
