package project

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// PlantedFiles are the files of the repository dir is in that git and
// Jhon's guards read and that are no regular file (T301): a FIFO, a
// socket or a device, or a link to one, where git reads its HEAD, config,
// index, refs, commondir and gitdir files, and Jhon its LDD config. git
// waits forever on such a file, so every guarded call from that repository
// is refused once the guards' deadline passes; a sandboxed command can
// leave one, as the sandbox lets it write the project's `.git`. Read from
// the disk (ReadRepo), with no git process; the objects, logs and hooks
// folders are not walked (git runs no hook of Jhon's, and its objects are
// files it names by hash).
func PlantedFiles(dir string) []string {
	r := ReadRepo(dir)
	if r.Top == "" {
		return nil
	}
	var out []string
	check := func(p string) {
		fi, err := os.Stat(p)
		if err == nil && planted(fi.Mode()) {
			out = append(out, p)
		}
	}
	dot := filepath.Join(r.Top, ".git")
	check(dot)
	check(LddConfigFile(r.Top))
	gitDirs := []string{}
	if fi, err := os.Lstat(dot); err == nil && fi.IsDir() {
		gitDirs = append(gitDirs, dot)
	}
	if r.Common != "" && r.Common != dot {
		gitDirs = append(gitDirs, r.Common)
	}
	for _, g := range gitDirs {
		_ = filepath.WalkDir(g, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != g && (d.Name() == "objects" || d.Name() == "logs" || d.Name() == "hooks") {
					return filepath.SkipDir
				}
				return nil
			}
			check(p)
			return nil
		})
	}
	sort.Strings(out)
	return out
}

// planted is whether mode is a FIFO's, a socket's or a device's.
func planted(m fs.FileMode) bool {
	return m&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice) != 0
}
