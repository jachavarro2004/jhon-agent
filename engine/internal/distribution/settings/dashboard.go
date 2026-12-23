package settings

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

// HasDashboardSetting reports whether the TOML document contains the key,
// regardless of its value or whether other settings pass schema validation.
// A document that cannot be decoded is not evidence that the key is absent.
func HasDashboardSetting(path string) (bool, error) {
	doc, err := readSettingsDocument(path)
	if err != nil {
		return false, err
	}
	raw, present := doc["components"]
	if !present {
		return false, nil
	}
	components, ok := raw.(map[string]any)
	if !ok {
		return false, &FileError{path, []string{"components: expected a table"}}
	}
	_, present = components["dashboard"]
	return present, nil
}
