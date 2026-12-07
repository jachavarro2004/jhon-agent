package project

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// PlantedFiles are the files of the repository dir is in that git and
// Jhon's guards read and that are no regular file (T301): a FIFO, a
// socket or a device, or a link to one. git waits forever on such a file,
// so every guarded call from that repository is refused once the guards'
// deadline passes, and a git read of a command is stopped at its own; a
// sandboxed command can leave one, as the sandbox lets it write the
// project, its `.git` included. Looked at: the `.git` entry and every file
// of the git folder and the common dir but their objects (only
// objects/info), logs and hooks (git runs no hook of Jhon's); the files the
// repository's config files include (`include.path`, `includeIf.*.path`,
// followed through includes: at most includeFiles files, includeDepth deep,
// each read with boundedfile, never by running git) and the files their
// core.excludesFile and core.attributesFile name; the LDD config; and
// the work tree's top-level .gitignore, .gitattributes, .gitmodules and
// .mailmap. Read from the disk (ReadRepo), with no git process.
func PlantedFiles(dir string) []string {
	r := ReadRepo(dir)
	if r.Top == "" {
		return nil
	}
	found := map[string]bool{}
	check := func(p string) bool {
		fi, err := os.Stat(p)
		if err == nil && planted(fi.Mode()) {
			found[p] = true
			return true
		}
		return false
	}
	dot := filepath.Join(r.Top, ".git")
	check(dot)
	check(LddConfigFile(r.Top))
	for _, name := range []string{".gitignore", ".gitattributes", ".gitmodules", ".mailmap"} {
		check(filepath.Join(r.Top, name))
	}
	var gitDirs []string
	if fi, err := os.Lstat(dot); err == nil && fi.IsDir() {
		gitDirs = append(gitDirs, dot)
	} else if admin, ok := target(dot, "gitdir:"); ok {
		gitDirs = append(gitDirs, admin)
	}
	if r.Common != "" && !strings.EqualFold(r.Common, dot) {
		gitDirs = append(gitDirs, r.Common)
	}
	var configs []string
	for _, g := range gitDirs {
		configs = append(configs, filepath.Join(g, "config"), filepath.Join(g, "config.worktree"))
		_ = filepath.WalkDir(g, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				rel, _ := filepath.Rel(g, p)
				if rel == "logs" || rel == "hooks" || rel == "objects" && p != g {
					if rel == "objects" {
						_ = filepath.WalkDir(filepath.Join(p, "info"), func(q string, e fs.DirEntry, err error) error {
							if err == nil && !e.IsDir() {
								check(q)
							}
							return nil
						})
					}
					return filepath.SkipDir
				}
				return nil
			}
			check(p)
			return nil
		})
	}
	seen := map[string]bool{}
	budget := includeFiles
	var follow func(config string, depth int)
	follow = func(config string, depth int) {
		if depth > includeDepth || seen[config] || budget <= 0 {
			return
		}
		seen[config] = true
		b, err := boundedfile.Read(config, LddConfigLimit)
		if err != nil {
			return
		}
		resolve := func(p string) string {
			switch {
			case strings.HasPrefix(p, "~/"):
				return filepath.Join(Home(), p[2:])
			case !filepath.IsAbs(p):
				return filepath.Join(filepath.Dir(config), p)
			}
			return p
		}
		// core.excludesFile and core.attributesFile, which git reads too.
		for _, p := range configValues(string(b), "core", "excludesfile", "attributesfile") {
			check(resolve(p))
		}
		for _, inc := range configValues(string(b), "include", "path") {
			if budget <= 0 {
				return
			}
			budget--
			if p := resolve(inc); !check(p) {
				follow(p, depth+1)
			}
		}
	}
	for _, c := range configs {
		follow(c, 0)
	}
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// The bounds of following a config's includes.
const (
	includeFiles = 16
	includeDepth = 4
)

// configValues are the values, as written (quotes and a trailing comment
// removed), of the keys of a git config text's section (a section
// "include" also takes "includeIf" whatever its condition: a superset of
// what git reads).
func configValues(text, section string, keys ...string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "[") {
			end := strings.IndexByte(l, ']')
			if end < 0 {
				in = false
				continue
			}
			name := strings.ToLower(strings.TrimSpace(strings.SplitN(l[1:end], " ", 2)[0]))
			in = name == section || section == "include" && name == "includeif"
			l = strings.TrimSpace(l[end+1:])
			if l == "" {
				continue
			}
		}
		if !in {
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		if !ok || !slices.Contains(keys, strings.ToLower(strings.TrimSpace(key))) {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			if end := strings.IndexByte(value[1:], '"'); end >= 0 {
				value = value[1 : 1+end]
			}
		} else if i := strings.IndexAny(value, "#;"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

// planted is whether mode is a FIFO's, a socket's or a device's.
func planted(m fs.FileMode) bool {
	return m&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice) != 0
}
