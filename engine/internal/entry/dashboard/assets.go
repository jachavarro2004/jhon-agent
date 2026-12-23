package dashboard

import (
	"os"
	"path/filepath"
)

type readAsset func(name string) ([]byte, error)

func directoryAssets(dir string) readAsset {
	return func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, name))
	}
}
