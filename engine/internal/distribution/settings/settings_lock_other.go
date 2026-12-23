//go:build !unix

package settings

import "os"

// Jhon runs on Linux and macOS (on Windows, inside WSL 2). Other platforms
// have no process-owned record lock here, so they keep the behavior from
// before settings were coordinated: writers proceed without cross-process
// exclusion, and no coordination file is created.
func takeSettingsLock(string, bool) (func(), error) { return func() {}, nil }

func multiplyLinked(os.FileInfo) bool { return false }

func settingsDirectoryWritable(string) error { return nil }
