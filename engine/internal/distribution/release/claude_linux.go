package release

import (
	"os"
	"strconv"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"golang.org/x/sys/unix"
)

func openClaudeMarkdown(path string, expected os.FileInfo) (*boundedfile.File, error) {
	// Pin and verify the inode before opening for reading. O_NONBLOCK alone
	// would still open a device if it replaced the checked regular file.
	node, err := os.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer node.Close()
	fi, err := node.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(expected, fi) {
		return nil, errClaudeMarkdownChanged
	}
	f, err := boundedfile.OpenWithin("/proc/self/fd/"+strconv.FormatUint(uint64(node.Fd()), 10), boundedfile.NoSizeLimit)
	if err != nil {
		return nil, err
	}
	return verifyClaudeMarkdownFile(f, path, expected)
}
