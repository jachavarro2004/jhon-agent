package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/syntax"
)

// piResource is how .pi/settings.json's leaf at path names what runs: a
// resource of extensions, skills or packages names a file or a folder,
// with or without a slash; prompts and themes name nothing that runs.
func piResource(path string) (use, resource bool) {
	top, _, _ := strings.Cut(strings.TrimPrefix(path, "."), "[")
	top, _, _ = strings.Cut(top, ".")
	switch top {
	case "prompts", "themes":
		return false, false
	case "extensions", "skills", "packages":
		return true, true
	}
	return true, false
}

// A signer gathers a root's counted files. A name is a path from the root,
// or an absolute path outside it.
type signer struct {
	root  string
	home  string
	files []hookFile
	seen  map[string]bool
	refs  []hookRef
	n     int
	bytes int64
	past  hash.Hash
	pastN int
}

// A hookRef is a file or a folder a setting names.
type hookRef struct {
	name string
	dir  bool
}

func (s *signer) abs(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(s.root, filepath.FromSlash(name))
}

// count counts the file name with what (fi is its stat when the caller has
// one): a FIFO or another file that is not regular is named, never opened;
// one past hookFilesMax is folded into pastLimit; one past a byte limit is
// compared by its identity; any other is read and handed to what.
func (s *signer) count(name string, fi os.FileInfo, what func(name string, b []byte)) {
	if s.seen[name] {
		return
	}
	path := s.abs(name)
	if fi == nil {
		var err error
		if fi, err = os.Stat(path); err != nil {
			return
		}
	}
	s.seen[name] = true
	s.n++
	if s.n > hookFilesMax {
		s.pastN++
		io.WriteString(s.past, name+"\x00"+fileIdentity(fi)+"\n")
		return
	}
	if !fi.Mode().IsRegular() {
		s.add(name, []string{"(not a regular file)"}, []string{"(not a regular file)"})
		return
	}
	if fi.Size() > hookFileMax || s.bytes+fi.Size() > hookTotalMax {
		s.identity(name, fi)
		return
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		note := "(cannot be read: " + err.Error() + ")"
		s.add(name, []string{note}, []string{note})
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		s.add(name, []string{"(not a regular file)"}, []string{"(not a regular file)"})
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, hookFileMax+1))
	if err != nil {
		note := "(cannot be read: " + err.Error() + ")"
		s.add(name, []string{note}, []string{note})
		return
	}
	if len(b) > hookFileMax {
		s.identity(name, fi)
		return
	}
	s.bytes += int64(len(b))
	what(name, b)
}

// identity counts a file too big to read by its size, times and inode.
func (s *signer) identity(name string, fi os.FileInfo) {
	shown := fmt.Sprintf("(%d bytes, modified %s, not read: compared by size, times and inode)", fi.Size(), fi.ModTime().UTC().Format(time.RFC3339))
	s.add(name, []string{fileIdentity(fi)}, []string{shown})
}

func (s *signer) add(name string, real, shown []string) {
	sum := sha256.Sum256([]byte(strings.Join(real, "\n")))
	s.files = append(s.files, hookFile{Path: name, Sum: hex.EncodeToString(sum[:]), Shown: shown})
}

// whole counts every line of a file.
func (s *signer) whole(name string, b []byte) {
	if bytes.IndexByte(b, 0) >= 0 {
		sum := sha256.Sum256(b)
		s.add(name, []string{hex.EncodeToString(sum[:])}, []string{fmt.Sprintf("(binary, %d bytes)", len(b))})
		return
	}
	s.add(name, []string{string(b)}, textLines(b))
	s.files[len(s.files)-1].unmasked = true
}

// runnerKeys are the frontmatter keys of a skill, an agent or a command
// that run something.
var runnerKeys = []string{"hooks", "mcpServers"}

// markdown counts a skill's, agent's or command's lines that run
// something: its frontmatter hooks and mcpServers, and !`…` lines.
func (s *signer) markdown(name string, b []byte) {
	var real, runs []string
	lines := textLines(b)
	body := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		end := len(lines)
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				end, body = i, i+1
				break
			}
		}
		if body == 0 {
			body = len(lines)
		}
		real, runs = frontmatterRuns(lines[1:end])
	}
	for _, l := range lines[body:] {
		if strings.Contains(l, "!`") || strings.HasPrefix(strings.TrimSpace(l), "```!") {
			runs = append(runs, l)
			real = append(real, l)
		}
	}
	if len(runs) == 0 {
		return
	}
	s.add(name, real, runs)
	s.files[len(s.files)-1].unmasked = true
}

// frontmatterRuns is what runs in a frontmatter, read as YAML reads it, so
// no spelling of a key hides it (`"hooks":`, `hooks :`, an indented root
// mapping, a merge key): the lines of its hooks and mcpServers keys (real
// also holds their values as decoded, so an anchor they name counts). A
// frontmatter that is no YAML mapping counts whole when it mentions one.
func frontmatterRuns(fm []string) (real, shown []string) {
	text := strings.Join(fm, "\n")
	whole := func() ([]string, []string) {
		l := strings.ToLower(text)
		if strings.Contains(l, "hooks") || strings.Contains(l, "mcpservers") || strings.Contains(text, `\`) {
			return fm, fm
		}
		return nil, nil
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return whole()
	}
	root := doc.Content[0]
	var decoded map[string]any
	if root.Decode(&decoded) != nil {
		return whole()
	}
	taken := map[int]bool{}
	direct := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i]
		if !slices.Contains(runnerKeys, k.Value) {
			continue
		}
		direct[k.Value] = true
		last := len(fm)
		if i+2 < len(root.Content) {
			last = max(root.Content[i+2].Line-1, k.Line)
		}
		for l := k.Line; l <= last && l <= len(fm); l++ {
			if !taken[l] {
				taken[l] = true
				shown = append(shown, fm[l-1])
			}
		}
	}
	for _, k := range runnerKeys {
		v, ok := decoded[k]
		if !ok {
			continue
		}
		if !direct[k] {
			// From a merge key: what runs is wherever its anchor is.
			return fm, fm
		}
		real = append(real, fmt.Sprintf("%s = %v", k, v))
	}
	if len(real) == 0 {
		return nil, nil
	}
	return append(real, shown...), shown
}

// tree counts each file under dir that keep takes, with what, following
// links to folders once each.
func (s *signer) tree(dir string, keep func(string) bool, what func(string, []byte)) {
	visited := map[string]bool{}
	var walk func(name string, fi os.FileInfo)
	walk = func(name string, fi os.FileInfo) {
		path := s.abs(name)
		var id string
		var err error
		if dev, ino, ok := devIno(fi); ok {
			id = fmt.Sprintf("%d:%d", dev, ino)
		} else {
			id, err = filepath.EvalSymlinks(path)
		}
		if err != nil || visited[id] {
			return
		}
		visited[id] = true
		entries, err := children(path)
		if err != nil {
			return
		}
		for _, cfi := range entries {
			child := name + "/" + cfi.Name()
			switch {
			case cfi.IsDir():
				walk(child, cfi)
			case keep(child) || !cfi.Mode().IsRegular():
				s.count(child, cfi, what)
			}
		}
	}
	if fi, err := os.Stat(s.abs(dir)); err == nil && fi.IsDir() {
		walk(dir, fi)
	}
}

// json counts a JSON file's leaves but those under the inert top-level
// keys; the files its strings name, read from base, are counted too
// (reference). filter, when set, says which leaves name something that
// runs, and which name a resource.
func (s *signer) json(name string, inert []string, base string, filter func(path string) (use, resource bool)) {
	s.count(name, nil, func(name string, b []byte) {
		var v any
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			sum := sha256.Sum256(b)
			s.add(name, []string{hex.EncodeToString(sum[:])}, []string{fmt.Sprintf("(not valid JSON, %d bytes)", len(b))})
			return
		}
		if m, ok := v.(map[string]any); ok {
			for _, k := range inert {
				delete(m, k)
			}
			if len(m) == 0 {
				return
			}
		}
		var real, shown []string
		flatten(v, "", false, &real, &shown, func(path, value string) {
			use, resource := true, false
			if filter != nil {
				use, resource = filter(path)
			}
			if use {
				s.reference(value, base, resource)
			}
		})
		if len(real) == 0 {
			return
		}
		s.add(name, real, shown)
	})
}

// reference counts what a setting's string names: each word of it as the
// shell reads a command, $CLAUDE_PROJECT_DIR and $HOME expanded (inside
// single quotes too, so no quoting hides a path), and the value whole. A
// word counts when it holds a slash (any word of a resource), names a file
// (a folder too, for a resource) and is inside the root, or, outside it,
// the owner can write it.
func (s *signer) reference(value, base string, resource bool) {
	vars := map[string]string{"CLAUDE_PROJECT_DIR": s.root, "HOME": s.home}
	words := append([]string{value}, commandWords(value, vars)...)
	for _, w := range words {
		cands := []string{w}
		if _, after, ok := strings.Cut(w, "="); ok {
			cands = append(cands, after)
		}
		for _, c := range cands {
			if resource {
				c = strings.TrimLeft(c, "+-")
				if strings.HasPrefix(c, "!") || strings.Contains(c, ":") && !strings.HasPrefix(c, "/") && !strings.HasPrefix(c, ".") {
					continue
				}
			}
			if c == "" || (!resource && !strings.Contains(c, "/")) {
				continue
			}
			if rest, ok := strings.CutPrefix(c, "~/"); ok {
				c = filepath.Join(s.home, rest)
			}
			if strings.HasPrefix(c, "~") || strings.Contains(c, "$") {
				continue
			}
			path := c
			if !filepath.IsAbs(path) {
				path = filepath.Join(base, path)
			}
			s.refer(filepath.Clean(path), resource)
		}
	}
}

// refer adds the file (or a resource's folder) at path to what counts.
func (s *signer) refer(path string, resource bool) {
	fi, err := os.Stat(path)
	if err != nil || !(fi.Mode().IsRegular() || resource && fi.IsDir()) {
		return
	}
	name := path
	if rel, err := filepath.Rel(s.root, path); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
		name = filepath.ToSlash(rel)
	} else if rel == "." || !writable(path) {
		return
	}
	r := hookRef{name, fi.IsDir()}
	if !slices.Contains(s.refs, r) {
		s.refs = append(s.refs, r)
	}
}

// commandWords are the words of cmd as the shell reads it, quotes removed:
// a word with an expansion other than vars is none.
func commandWords(cmd string, vars map[string]string) []string {
	f, err := syntax.NewParser().Parse(strings.NewReader(cmd), "")
	if err != nil {
		var out []string
		for _, w := range strings.Fields(cmd) {
			out = append(out, expandVars(strings.NewReplacer(`"`, "", `'`, "").Replace(w), vars))
		}
		return out
	}
	var out []string
	syntax.Walk(f, func(n syntax.Node) bool {
		if w, ok := n.(*syntax.Word); ok {
			if s, ok := wordText(w.Parts, vars); ok {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}

// wordText is a word's text, quotes removed and vars expanded; ok is false
// for any other expansion.
func wordText(parts []syntax.WordPart, vars map[string]string) (string, bool) {
	var b strings.Builder
	for _, p := range parts {
		switch x := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(x.Value))
		case *syntax.SglQuoted:
			b.WriteString(expandVars(x.Value, vars))
		case *syntax.DblQuoted:
			s, ok := wordText(x.Parts, vars)
			if !ok {
				return "", false
			}
			b.WriteString(s)
		case *syntax.ParamExp:
			var buf bytes.Buffer
			if syntax.NewPrinter().Print(&buf, x) != nil {
				return "", false
			}
			name := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(buf.String(), "$"), "{"), "}")
			v, ok := vars[name]
			if !ok || (buf.String() != "$"+name && buf.String() != "${"+name+"}") {
				return "", false
			}
			b.WriteString(v)
		default:
			return "", false
		}
	}
	return b.String(), true
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func expandVars(s string, vars map[string]string) string {
	for k, v := range vars {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "${"+k+"}", v), "$"+k, v)
	}
	return s
}
