//go:build !linux

package release

import (
	"os"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

func openClaudeMarkdown(path string, expected os.FileInfo) (*boundedfile.File, error) {
	f, err := boundedfile.OpenWithin(path, boundedfile.NoSizeLimit, boundedfile.NoFollow)
	if err != nil {
		return nil, err
	}
	return verifyClaudeMarkdownFile(f, path, expected)
}
