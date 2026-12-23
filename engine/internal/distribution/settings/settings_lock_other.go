//go:build !unix

package settings

import (
	"errors"
	"os"
)

func takeSettingsLock(string, bool) (func(), error) {
	return nil, errors.New("settings locking is unavailable on this platform")
}

func multiplyLinked(os.FileInfo) bool { return false }

func settingsDirectoryWritable(string) error { return os.ErrPermission }
