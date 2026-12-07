package hook

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// The base of a change (T318). Jhon diffs a change against the merge base
// with the default branch's remote-tracking refs (ldd's baseOf:
// refs/remotes/origin/HEAD, then origin/main, origin/master), and the merge
// gate lets the default branch move to its own upstream's tip. So a line
// that writes or deletes one of those refs moves the base of risk, of RED
// before GREEN and of the affected run, and opens the gate: the merge gate
// judges it as it judges a move of the default branch.
//
// The refs judged are refs/remotes/<remote>/<default> and
// refs/remotes/<remote>/HEAD of the remotes the base and the gate read:
// origin, and each default branch's own remote (branch.<default>.remote).
// A line moves one when it:
//   - writes it: `update-ref` (as arguments or `--stdin` lines, update,
//     create and symref-update), `symbolic-ref`, `remote set-head <remote>
//     <branch>`, a fetch or a push to this repository whose refspec writes
//     it from anything but the remote's own branch of that name;
//   - deletes it: `update-ref -d`, `symbolic-ref -d`, `remote set-head -d`,
//     `branch -r -d`, `remote remove` or `rename` of the remote;
//   - changes where the remote fetches from: its URL set to a local path
//     (`remote set-url`, `remote add`, `config remote.<r>.url`, `-c`), an
//     `insteadOf` that rewrites a URL to a local path, its upload-pack or
//     remote helper, `--upload-pack`, or a fetch mapping (`config
//     remote.<r>.fetch`, `-c`, `--refmap`, `remote add --mirror`) that writes
//     the ref from another branch or another remote.
//
// What is ordinary, and free: the ref says what the remote says. A fetch,
// a pull or `git remote update` from the remote by its name, with its URL
// as the repository's configuration holds it and a mapping that writes
// refs/remotes/<remote>/<name> only from the remote's refs/heads/<name>
// (its default `+refs/heads/*:refs/remotes/<remote>/*`, a single-branch
// clone's, or `<remote> main:refs/remotes/<remote>/main`); `--prune`;
// `remote set-head <remote> --auto`; a URL that is a network one (http,
// https, ssh, git or scp-like, not localhost), whose default branch moves
// only by a push the gate judges; a write that leaves the ref as it is;
// and a move to a commit a ready merge check covers, as for the default
// branch. A line the guard cannot read is refused, as the merge gate
// refuses one. The owner's own git never reaches route-guard, and the
// merge gate in git (mergehook.go) judges only refs/heads/<default>: a
// fetch's own update of a remote-tracking ref looks the same there as one
// written from elsewhere.

// judgedRemotes are the remotes whose remote-tracking refs the base and
// the gate read at root: origin, and each default branch's own remote.
func (w *mergeWalk) judgedRemotes(root string) []string {
	if r, ok := w.remotes[root]; ok {
		return r
	}
	if w.remotes == nil {
		w.remotes = map[string][]string{}
	}
	out := []string{"origin"}
	for _, d := range w.defaultsOf(root) {
		r := w.configValue(root, "branch."+d+".remote")
		if r != "" && r != "." && !unnamed.MatchString(r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	w.remotes[root] = out
	return out
}

// judgedRemote is whether name is one of judgedRemotes, or may be one.
func (w *mergeWalk) judgedRemote(root, name string) bool {
	return unnamed.MatchString(name) || slices.Contains(w.judgedRemotes(root), name)
}

// trackingRefs are the refs judged at root: refs/remotes/<remote>/HEAD and
// refs/remotes/<remote>/<default> of each judged remote.
func (w *mergeWalk) trackingRefs(root string) []string {
	var out []string
	for _, r := range w.judgedRemotes(root) {
		out = append(out, "refs/remotes/"+r+"/HEAD")
		for _, d := range w.defaultsOf(root) {
			if ref := "refs/remotes/" + r + "/" + d; !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

// tracking is whether ref, a full ref name, is one of trackingRefs.
func (w *mergeWalk) tracking(root, ref string) bool {
	return slices.Contains(w.trackingRefs(root), ref)
}

// trackingNamed is the judged ref a destination names: a full name, or a
// short one git resolves to a ref (`remotes/origin/main` in a fetch,
// `origin/main` in a push to this repository, as git's DWIM reads them).
func (w *mergeWalk) trackingNamed(root, dst string) []string {
	cands := []string{dst}
	if !strings.HasPrefix(dst, "refs/") {
		cands = []string{"refs/" + dst, "refs/remotes/" + dst}
	}
	return slices.DeleteFunc(cands, func(c string) bool { return !w.tracking(root, c) })
}

// remoteOf is the remote a judged ref belongs to.
func (w *mergeWalk) remoteOf(root, ref string) string {
	for _, r := range w.judgedRemotes(root) {
		if strings.HasPrefix(ref, "refs/remotes/"+r+"/") {
			return r
		}
	}
	return "origin"
}

// trackingSubject is how a refusal names ref: what it is to the base. Its
// names, a remote's and a branch's the repository chose, show in words
// (typed.Shown, T317).
func (w *mergeWalk) trackingSubject(ref string) string {
	short := shortRef(ref)
	name := ref[strings.LastIndex(ref, "/")+1:]
	if name == "HEAD" {
		return short + ", the remote-tracking ref"
	}
	return short + ", the remote-tracking ref of the default branch " + typed.Shown(name)
}

// shortRef is ref without refs/remotes/, as a message's words show it.
func shortRef(ref string) string { return typed.Shown(strings.TrimPrefix(ref, "refs/remotes/")) }

// trackingFix is what updates ref the ordinary way.
func trackingFix(remote string, head bool) string {
	fix := typed.Code("git fetch "+typed.Word(remote), remote)
	if head {
		fix += " or " + typed.Code("git remote set-head "+typed.Word(remote)+" --auto", remote)
	}
	return fix
}

// trackingStop is the refusal of a line that changes ref, or what it is
// read from, in a way no merge check covers: act says what it does.
func (w *mergeWalk) trackingStop(root, form, ref, act string) string {
	head := strings.HasSuffix(ref, "/HEAD")
	subject := w.trackingSubject(ref)
	short, rest, _ := strings.Cut(subject, ", ")
	return "`" + clipForm(form) + "` " + act + ", and " + short + " is " + rest + " that Jhon reads a change's base from: update it from the remote with " +
		trackingFix(w.remoteOf(root, ref), head) + "; any other change of it is the owner's to run."
}

// trackingUnknown is the refusal of a line that may change a judged ref in
// a way the guard cannot read.
func (w *mergeWalk) trackingUnknown(root, form, why string) string {
	ref := "refs/remotes/origin/" + w.defaultOf(root)
	return "`" + clipForm(form) + "` may move " + w.trackingSubject(ref) + " that Jhon reads a change's base from, and the guard cannot read how: " + why +
		". Write the line out plainly; update it from the remote with " + trackingFix("origin", false) + "; any other change of it is the owner's to run."
}

// trackingMove is why moving ref to rev (read in dir) is refused: the
// commit it is at, and one a ready merge check covers, move nothing to
// deliver; a commit the default branch already holds does not clear it,
// since moving the ref back moves the base back.
func (w *mergeWalk) trackingMove(root, form, ref, rev, dir string) string {
	if unnamed.MatchString(rev) {
		return w.trackingUnknown(root, form, "the revision it moves "+shortRef(ref)+" to is not written out")
	}
	if dir == root {
		rev = w.inLine(root, rev)
	}
	commit, ok := project.ReadGit(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if !ok {
		return w.trackingUnknown(root, form, "`"+typed.Shown(rev)+"` names no commit in "+typed.Shown(dir))
	}
	cur, _ := project.ReadGit(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if commit == cur || ldd.MergeChecked(root, commit) {
		return ""
	}
	return "`" + clipForm(form) + "` moves " + w.trackingSubject(ref) + " that Jhon reads a change's base from, to " + commit[:min(12, len(commit))] +
		", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs): update it from the remote with " +
		trackingFix(w.remoteOf(root, ref), false) + ", or run " + deliverMergeLine(mergeChangeName(namedBranch(dir, rev))) + " on its own line, fix what it reports, then merge."
}

// trackingSymbolic is why making ref a symbolic ref to target is refused:
// free when it already is one.
func (w *mergeWalk) trackingSymbolic(root, form, ref, target string) string {
	if unnamed.MatchString(target) {
		return w.trackingUnknown(root, form, "the ref it points "+shortRef(ref)+" at is not written out")
	}
	if cur, ok := project.ReadGit(root, "symbolic-ref", "--quiet", ref); ok && cur == target {
		return ""
	}
	short := shortRef(ref)
	if strings.HasSuffix(ref, "/HEAD") {
		return w.trackingStop(root, form, ref, "points "+short+" at "+typed.Shown(target))
	}
	return w.trackingStop(root, form, ref, "makes "+short+" a symbolic ref to "+typed.Shown(target))
}

// trackingDelete is the refusal of deleting ref.
func (w *mergeWalk) trackingDelete(root, form, ref string) string {
	return w.trackingStop(root, form, ref, "deletes "+shortRef(ref))
}

// trackingSpec is why a fetch refspec, mapping from the remote named from
// ("" for a path, a URL or `.`, read in dir when local), is refused: it
// writes a judged ref from anything but that remote's own branch of the
// same name. A spec with no destination writes none.
func (w *mergeWalk) trackingSpec(root, form, spec, from, dir string) string {
	s := strings.TrimPrefix(spec, "+")
	if strings.HasPrefix(s, "^") {
		return ""
	}
	src, dst, mapped := strings.Cut(s, ":")
	if !mapped || dst == "" {
		return ""
	}
	if unnamed.MatchString(spec) {
		return w.trackingUnknown(root, form, "its refspec `"+typed.Shown(spec)+"` is not written out")
	}
	if src == "" {
		src = "HEAD"
	}
	type write struct{ ref, src string }
	var writes []write
	pattern := strings.Contains(dst, "*")
	if pattern {
		re, err := regexp.Compile("^" + strings.Replace(regexp.QuoteMeta(dst), `\*`, "(.*)", 1) + "$")
		for _, ref := range w.trackingRefs(root) {
			if err != nil {
				writes = append(writes, write{ref, src})
				continue
			}
			if m := re.FindStringSubmatch(ref); m != nil {
				writes = append(writes, write{ref, strings.Replace(src, "*", m[min(1, len(m)-1)], 1)})
			}
		}
	} else {
		for _, ref := range w.trackingNamed(root, dst) {
			writes = append(writes, write{ref, src})
		}
	}
	for _, x := range writes {
		name := x.ref[strings.LastIndex(x.ref, "/")+1:]
		if from != "" && strings.HasPrefix(x.ref, "refs/remotes/"+from+"/") && x.src == "refs/heads/"+name {
			continue // the remote's own branch, named in full: the ref says what the remote says
		}
		if dir != "" && !pattern {
			if why := w.trackingMove(root, form, x.ref, x.src, dir); why != "" {
				return why
			}
			continue
		}
		where := typed.Shown(from)
		if from == "" {
			where = "a repository that is not " + typed.Shown(w.remoteOf(root, x.ref))
		}
		act := "writes " + shortRef(x.ref) + " from `" + typed.Shown(x.src) + "` of " + where
		if own := strings.TrimPrefix(x.src, "heads/"); from != "" && strings.HasPrefix(x.ref, "refs/remotes/"+from+"/") && own == name && name != "HEAD" {
			// The remote resolves a short source as rev-parse does: a tag of
			// that name before the branch (T318 B7). The refspec to type is
			// quoted as a line's word is (T308).
			full := "refs/heads/" + name + ":" + x.ref
			act += ", a short name the remote resolves to a tag of that name before its branch (" + typed.Code(typed.Word(full), full) + " names the branch)"
		}
		return w.trackingStop(root, form, x.ref, act)
	}
	return ""
}

// remoteConfig is root's remote.*.url, remote.*.fetch and
// branch.*.remote entries, as [key, value] in git's order (key's section
// and name lowercased, as git prints them), read once a hook run (T318:
// one git process where a fetch line took nine).
func (w *mergeWalk) remoteConfig(root string) [][2]string {
	if c, ok := w.config[root]; ok {
		return c
	}
	if w.config == nil {
		w.config = map[string][][2]string{}
	}
	// NUL-separated (-z): a value holding a line end is one value.
	out, _ := project.ReadGit(root, "config", "-z", "--get-regexp", `^(remote\..*\.(url|fetch)|branch\..*\.remote)$`)
	var entries [][2]string
	for _, e := range strings.Split(out, "\x00") {
		if e = strings.TrimLeft(e, "\n"); e == "" {
			continue
		}
		key, value, _ := strings.Cut(e, "\n")
		entries = append(entries, [2]string{key, value})
	}
	w.config[root] = entries
	return entries
}

// configValue is the last value of key (as git prints it) in remoteConfig,
// as `git config --get` gives it; "" when none.
func (w *mergeWalk) configValue(root, key string) string {
	v := ""
	for _, e := range w.remoteConfig(root) {
		if e[0] == key {
			v = e[1]
		}
	}
	return v
}

// configuredMappings are the fetch mappings root's configuration holds,
// as [remote, refspec], for the remotes named (every one when only is nil).
func (w *mergeWalk) configuredMappings(root string, only []string) [][2]string {
	var maps [][2]string
	for _, e := range w.remoteConfig(root) {
		r, remote := strings.CutPrefix(e[0], "remote.")
		r, fetch := strings.CutSuffix(r, ".fetch")
		if !remote || !fetch {
			continue
		}
		if only == nil || slices.Contains(only, r) {
			maps = append(maps, [2]string{r, e[1]})
		}
	}
	return maps
}

// configuredWhy is why a fetch of the remotes named (every one when only
// is nil) is refused: a mapping the configuration holds writes a judged
// ref from another branch or another remote.
func (w *mergeWalk) configuredWhy(root, form string, only []string) string {
	for _, m := range w.configuredMappings(root, only) {
		if why := w.trackingSpec(root, form, m[1], m[0], ""); why != "" {
			return why + " (the mapping is `remote." + typed.Shown(m[0]) + ".fetch " + typed.Shown(m[1]) + "` in the repository's configuration)"
		}
	}
	return ""
}

// localHost is whether host, a URL's host as written, names this machine,
// or cannot be told (T318 B6): localhost and its subdomains, and every
// spelling of a loopback or unspecified address git and the resolver
// accept (127.1, 0, 2130706433, 0x7f.1, [::ffff:127.0.0.1], [::], a
// trailing dot), parsed once with net/netip after the legacy IPv4 forms are
// normalized. Private and link-local ranges are other machines. A host that
// is neither an address nor a DNS name fails closed; a DNS name is another
// machine, though it may resolve here (no lookup is made).
func localHost(host string) bool {
	h := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	switch {
	case h == "" || strings.ContainsAny(h, "%\\"):
		return true
	case h == "localhost" || strings.HasSuffix(h, ".localhost"):
		return true
	}
	if a, err := netip.ParseAddr(h); err == nil {
		a = a.Unmap()
		return a.IsLoopback() || a.IsUnspecified()
	}
	if a, ok, looks := legacyIPv4(h); looks {
		return !ok || a.IsLoopback() || a.IsUnspecified()
	}
	return !dnsName.MatchString(h)
}

// dnsName is a host name of letters, digits and hyphens in dotted labels.
var dnsName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*$`)

// legacyIPv4 reads h as inet_aton does: one to four parts, each decimal,
// octal (a leading 0) or hex (0x), the last filling the bytes left (127.1,
// 2130706433, 0x7f.0.0.1). looks is whether every part starts with a digit,
// as an address does; ok whether it is a valid one.
func legacyIPv4(h string) (a netip.Addr, ok, looks bool) {
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return a, false, !slices.ContainsFunc(parts, func(p string) bool { return p == "" || p[0] < '0' || p[0] > '9' })
	}
	var vals []uint64
	for _, p := range parts {
		if p == "" || p[0] < '0' || p[0] > '9' {
			return a, false, false
		}
		v, err := strconv.ParseUint(p, 0, 32)
		if err != nil {
			return a, false, true
		}
		vals = append(vals, v)
	}
	var n uint64
	for i, v := range vals {
		if i < len(vals)-1 {
			if v > 255 {
				return a, false, true
			}
			n |= v << (8 * (3 - i))
			continue
		}
		if v >= 1<<(8*(4-i)) {
			return a, false, true
		}
		n |= v
	}
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), true, true
}

// networkURL is whether u is a URL of another machine: http(s), ssh, git
// or scp-like (`[user@]host:path`), its host not this machine (localHost).
// A local path, file://, a `<transport>::` address and a word the guard
// cannot read are not.
func networkURL(u string) bool {
	if u == "" || unnamed.MatchString(u) || strings.Contains(u, "::") && !strings.Contains(u, "://") {
		return false
	}
	if scheme, _, ok := strings.Cut(u, "://"); ok {
		switch strings.ToLower(scheme) {
		case "http", "https", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return false
		}
		parsed, err := url.Parse(u)
		if err != nil {
			return false
		}
		return !localHost(parsed.Hostname())
	}
	// scp-like: [user@]host:path, the host before the first colon outside
	// brackets, no slash before it.
	rest := u
	if at := strings.Index(rest, "@"); at >= 0 && !strings.Contains(rest[:at], "/") {
		rest = rest[at+1:]
	}
	host := ""
	if strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 || !strings.HasPrefix(rest[end+1:], ":") {
			return false
		}
		host = rest[:end+1]
	} else {
		colon, slash := strings.Index(rest, ":"), strings.Index(rest, "/")
		if colon < 2 || slash >= 0 && slash < colon {
			return false
		}
		host = rest[:colon]
	}
	return !localHost(host)
}

// configKeyWhy is why setting (or, with unset, removing) key to value
// changes where a judged remote fetches from or what its mapping writes.
func (w *mergeWalk) configKeyWhy(root, form, key, value string, unset bool) string {
	if why := w.upstreamKeyWhy(root, form, key, value, unset); why != "" {
		return why
	}
	parts := strings.Split(key, ".")
	if len(parts) < 2 {
		return ""
	}
	// The ssh program decides what serves an ssh remote (T318 B3): a
	// command can serve any repository as origin. A proxy only carries the
	// fetch to the remote's own URL (the only way out behind one), as
	// https_proxy and ALL_PROXY do, and is free in every form.
	if lk := strings.ToLower(key); !unset && lk == "core.sshcommand" {
		return w.sshStop(form, key)
	}
	if len(parts) < 3 {
		return ""
	}
	section, variable, sub := strings.ToLower(parts[0]), strings.ToLower(parts[len(parts)-1]), strings.Join(parts[1:len(parts)-1], ".")
	ref := "refs/remotes/" + sub + "/" + w.defaultOf(root)
	switch {
	case section == "remote" && variable == "fetch" && !unset:
		return w.trackingSpec(root, form, value, sub, "")
	case section != "remote" || !w.judgedRemote(root, sub):
	case variable == "url" && unset:
		return w.trackingStop(root, form, ref, "removes "+typed.Shown(sub)+"'s URL, after which git fetches "+typed.Shown(sub)+" from a folder of that name")
	case variable == "url" && !networkURL(value):
		if cur, _ := project.ReadGit(root, "config", "--get", "remote."+sub+".url"); cur == value && !unnamed.MatchString(value) {
			return ""
		}
		return w.trackingStop(root, form, ref, "points "+typed.Shown(sub)+" at "+typed.Shown(value)+", a repository on this machine (or one the guard cannot read), which decides what "+fetchLine(sub)+" writes")
	case (variable == "uploadpack" || variable == "vcs") && !unset:
		return w.trackingStop(root, form, ref, "sets "+typed.Shown(key)+", which decides what "+fetchLine(sub)+" writes")
	}
	if section == "url" && variable == "insteadof" && !unset && !networkURL(sub) {
		return w.trackingStop(root, form, "refs/remotes/origin/"+w.defaultOf(root), "rewrites a URL to "+typed.Shown(sub)+", a repository on this machine (or one the guard cannot read), which decides what a fetch writes")
	}
	return ""
}

// sectionWhy is why renaming or removing a configuration section is
// refused: a judged remote's, or an insteadOf to a local path.
func (w *mergeWalk) sectionWhy(root, form, section string, removed bool) string {
	name, sub, _ := strings.Cut(section, ".")
	switch {
	case strings.EqualFold(name, "remote") && w.judgedRemote(root, sub):
		return w.trackingStop(root, form, "refs/remotes/"+sub+"/"+w.defaultOf(root), "changes the configuration of "+typed.Shown(sub)+", which decides what "+fetchLine(sub)+" writes")
	case strings.EqualFold(name, "branch") && w.isDefault(root, sub):
		return w.upstreamStop(root, form, sub, "changes the configuration of the default branch "+typed.Shown(sub)+", its upstream among it")
	case strings.EqualFold(name, "url") && !removed && !networkURL(sub):
		return w.trackingStop(root, form, "refs/remotes/origin/"+w.defaultOf(root), "rewrites a URL to "+typed.Shown(sub)+", a repository on this machine (or one the guard cannot read), which decides what a fetch writes")
	case unnamed.MatchString(section):
		return w.trackingUnknown(root, form, "the section it changes is not written out")
	}
	return ""
}

// fetchLine is `git fetch <remote>` as a message shows it: a line to type,
// its remote a word (typed.Code, T308), or the remote in words when it
// cannot be typed safely.
func fetchLine(remote string) string {
	return typed.Code("git fetch "+typed.Word(remote), remote)
}

// configTracking judges `git config` writing a key that decides what a
// judged remote's fetch writes (configKeyWhy), in the old form
// (`git config [--add|--replace-all|--unset[-all]] <key> [<value>]`,
// `--rename-section`, `--remove-section`) and the new one (`git config
// set|unset|rename-section|remove-section …`); reads pass.
func (w *mergeWalk) configTracking(g shellparse.Git, form, root string) string {
	a := parseGit(g.Rest, "f", "--file", "--blob", "--type", "--default", "--comment", "--value", "--url")
	words := a.ops
	act := ""
	if len(words) > 0 {
		switch words[0] {
		case "set", "unset", "rename-section", "remove-section":
			act, words = words[0], words[1:]
		case "get", "list", "edit":
			return ""
		}
	}
	if act == "" {
		switch {
		case a.has("--unset", "--unset-all"):
			act = "unset"
		case a.has("--rename-section"):
			act = "rename-section"
		case a.has("--remove-section"):
			act = "remove-section"
		case a.has("-l", "--list", "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--get-color", "--get-colorbool", "-e", "--edit"):
			return ""
		default:
			act = "set"
		}
	}
	switch act {
	case "rename-section":
		for i, s := range words {
			if why := w.sectionWhy(root, form, s, i == 0); why != "" {
				return why
			}
		}
	case "remove-section":
		for _, s := range words {
			if why := w.sectionWhy(root, form, s, true); why != "" {
				return why
			}
		}
	case "unset":
		if len(words) > 0 {
			return w.configKeyWhy(root, form, words[0], "", true)
		}
	case "set":
		if len(words) >= 2 {
			return w.configKeyWhy(root, form, words[0], words[1], false)
		}
	}
	return ""
}

// configOverride is why `-c <key>=<value>` on a git command that fetches
// is refused (configKeyWhy).
func (w *mergeWalk) configOverride(g shellparse.Git, form, root string) string {
	fetches := g.Sub == "fetch" || g.Sub == "pull" || g.Sub == "remote"
	for _, c := range g.Configs {
		key, value, _ := strings.Cut(c, "=")
		why := w.upstreamKeyWhy(root, form, key, value, false)
		if why == "" && fetches {
			why = w.configKeyWhy(root, form, key, value, false)
		}
		if why != "" {
			return why
		}
	}
	return ""
}

// upstream is the default branch's upstream as its configuration names it:
// the remote (origin when none is set) and the ref it merges ("" when none).
func (w *mergeWalk) upstream(root, branch string) (remote, merge string) {
	remote, merge = w.upstreamOf(root, branch)
	if remote == "" {
		remote = "origin"
	}
	return remote, merge
}

// upstreamShown is how a message names branch's upstream.
func (w *mergeWalk) upstreamShown(root, branch string) string {
	remote, merge := w.upstream(root, branch)
	if merge == "" {
		return "none set (origin/" + typed.Shown(branch) + " is read)"
	}
	if remote == "." {
		return "the local " + typed.Shown(strings.TrimPrefix(merge, "refs/heads/"))
	}
	return typed.Shown(remote + "/" + strings.TrimPrefix(merge, "refs/heads/"))
}

// upstreamStop is the refusal of a line that changes which ref the default
// branch's upstream is (T318 B2): the merge gate lets the branch move to
// that ref's tip with no merge check.
func (w *mergeWalk) upstreamStop(root, form, branch, what string) string {
	return "`" + clipForm(form) + "` " + what + ", and the merge gate lets the default branch " + typed.Shown(branch) +
		" move to its upstream's tip with no merge check: its upstream is " + w.upstreamShown(root, branch) + ", and changing it is the owner's to run."
}

// upstreamKeyWhy is why setting (or, with unset, removing) key changes the
// upstream of a default branch: branch.<default>.remote or .merge set to
// another value, or removed while set. pushRemote decides only where a
// push goes, which the gate judges by its destination: free.
func (w *mergeWalk) upstreamKeyWhy(root, form, key, value string, unset bool) string {
	parts := strings.Split(key, ".")
	if len(parts) < 3 || !strings.EqualFold(parts[0], "branch") {
		return ""
	}
	variable, branch := strings.ToLower(parts[len(parts)-1]), strings.Join(parts[1:len(parts)-1], ".")
	if variable != "remote" && variable != "merge" || !unnamed.MatchString(branch) && !w.isDefault(root, branch) {
		return ""
	}
	cur, set := project.ReadGit(root, "config", "--get", "branch."+branch+"."+variable)
	if !set {
		// None set: the gate reads origin/<branch> (upstreamTip).
		cur = map[string]string{"remote": "origin", "merge": "refs/heads/" + branch}[variable]
	}
	switch {
	case unset && !set:
		return ""
	case !unset && cur == value && !unnamed.MatchString(value):
		return ""
	}
	if unset {
		return w.upstreamStop(root, form, branch, "unsets "+typed.Shown(key))
	}
	return w.upstreamStop(root, form, branch, "sets "+typed.Shown(key)+" to "+typed.Shown(value))
}

// upstreamSet is why making start (as git reads it, by its full name) the
// upstream of branch is refused: free when it already is.
func (w *mergeWalk) upstreamSet(root, form, branch, start string) string {
	if !w.isDefault(root, branch) {
		return ""
	}
	if unnamed.MatchString(start) || strings.HasPrefix(start, "-") {
		return w.upstreamStop(root, form, branch, "sets the upstream of "+typed.Shown(branch)+" to a ref the guard cannot read")
	}
	// rev-parse prints --end-of-options back with --symbolic-full-name, and
	// takes <branch>@{upstream} by the branch's short name only.
	want, _ := project.ReadGit(root, "rev-parse", "--symbolic-full-name", start)
	cur, _ := project.ReadGit(root, "rev-parse", "--symbolic-full-name", branch+"@{upstream}")
	if r, m := w.upstreamOf(root, branch); r == "" && m == "" {
		// None set: the gate reads origin/<branch> (upstreamTip).
		cur = "refs/remotes/origin/" + branch
	}
	if want != "" && want == cur {
		return ""
	}
	return w.upstreamStop(root, form, branch, "makes "+typed.Shown(start)+" the upstream of "+typed.Shown(branch))
}

// upstreamPushed is why `git push -u <remote> …` is refused: it makes
// <remote>/<dst> the upstream of each default branch it pushes.
func (w *mergeWalk) upstreamPushed(root, form, remote string, specs []string) string {
	if len(specs) == 0 {
		if cur, known := w.current(root, false); known && cur != "" {
			specs = []string{cur}
		}
	}
	for _, spec := range specs {
		if unnamed.MatchString(spec) || unnamed.MatchString(remote) {
			return w.upstreamStop(root, form, w.defaultOf(root), "sets the upstream of the branches it pushes, which the guard cannot read")
		}
		src, dst, mapped := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !mapped {
			dst = src
		}
		if src == "HEAD" {
			src, _ = w.current(root, false)
		}
		branch := strings.TrimPrefix(src, "refs/heads/")
		if !w.isDefault(root, branch) {
			continue
		}
		merge := "refs/heads/" + strings.TrimPrefix(dst, "refs/heads/")
		r, m := w.upstream(root, branch)
		if m == "" {
			m = "refs/heads/" + branch
		}
		if r == remote && m == merge {
			continue
		}
		return w.upstreamStop(root, form, branch, "makes "+typed.Shown(remote+"/"+strings.TrimPrefix(merge, "refs/heads/"))+" the upstream of "+typed.Shown(branch))
	}
	return ""
}

// createTracks is why creating (or, forced, resetting) branch name at start
// is refused for the upstream it sets: a default branch made to track
// another ref (`--track`, or a remote-tracking start, which git tracks by
// default) than the one it tracks.
func (w *mergeWalk) createTracks(root, form, name, start string, a gitArgs, force bool) string {
	if unnamed.MatchString(name) || !w.isDefault(root, name) || !force && refExists(root, "refs/heads/"+name) || a.has("--no-track") {
		return ""
	}
	if !a.has("-t", "--track") {
		if full, _ := project.ReadGit(root, "rev-parse", "--symbolic-full-name", start); !strings.HasPrefix(full, "refs/remotes/") && !unnamed.MatchString(start) && !strings.HasPrefix(start, "-") {
			return ""
		}
	}
	return w.upstreamSet(root, form, name, start)
}

// sourceEnv names a variable that decides what serves a fetch over ssh:
// the ssh program (T318 B3). A proxy (GIT_PROXY_COMMAND, https_proxy) is
// free.
var sourceEnv = regexp.MustCompile(`\bGIT_(?:SSH|SSH_COMMAND)\b`)

// sshStop is the refusal of an ssh program set by a line for a fetch of a
// judged remote, or written into the configuration (what names it): the
// way out that works is the owner's own setting, once, after which a plain
// fetch is free (S11).
func (w *mergeWalk) sshStop(form, what string) string {
	return "`" + clipForm(form) + "` sets " + typed.Shown(what) + ", the program that serves an ssh remote: it can serve any repository as origin, and origin's " +
		"remote-tracking refs are what Jhon reads a change's base from. The owner sets it once, in their own terminal " +
		"(`git config core.sshCommand '<command>'`) or as a Host entry in their ssh config; after that a plain `git fetch origin` is free."
}

// fetchesJudged is whether a fetch, a pull or `git remote <sub>` may fetch
// a judged remote: every remote, no repository or one the guard cannot
// read, a judged remote by name, `remote update`.
func (w *mergeWalk) fetchesJudged(root string, g shellparse.Git) bool {
	if g.Sub == "remote" {
		k := slices.IndexFunc(g.Rest, func(a string) bool { return !strings.HasPrefix(a, "-") })
		if k < 0 {
			return false
		}
		switch g.Rest[k] {
		case "update":
			return true
		case "add", "set-head", "prune":
			return slices.ContainsFunc(g.Rest[k+1:], func(a string) bool { return !strings.HasPrefix(a, "-") && w.judgedRemote(root, a) })
		}
		return false
	}
	a := parseGit(g.Rest, "jos", "--depth", "--deepen", "--shallow-since", "--shallow-exclude", "--jobs", "--upload-pack",
		"--refmap", "--server-option", "--negotiation-tip", "--filter", "--recurse-submodules-default", "--submodule-prefix",
		"--strategy", "--strategy-option", "--cleanup")
	return a.has("--all", "--multiple") || len(a.ops) == 0 || w.judgedRemote(root, a.ops[0])
}

// sourceWhy is why a git program p that fetches a judged remote is refused
// for a variable that decides where the fetch comes from, set for it or
// named on the line.
func (w *mergeWalk) sourceWhy(p shellparse.Program, g shellparse.Git, form, root string) string {
	if g.Sub != "fetch" && g.Sub != "pull" && g.Sub != "remote" {
		return ""
	}
	name := sourceEnv.FindString(w.line)
	for _, e := range p.Env {
		if sourceEnv.MatchString(e) {
			name = e
		}
	}
	if name == "" || !w.fetchesJudged(root, g) {
		return ""
	}
	return w.sshStop(form, name)
}

// baseTracked is whether a remote-tracking ref of the default branch the
// base reads before the local one exists (refs/remotes/origin/HEAD, main,
// master): then a rename or a deletion of the local default leaves the base
// where it is.
func (w *mergeWalk) baseTracked(root string) bool {
	for _, d := range append([]string{"HEAD"}, w.defaultsOf(root)...) {
		if refExists(root, "refs/remotes/origin/"+d) {
			return true
		}
	}
	return false
}

// defaultGone is why renaming or deleting (act) the local default branch
// name is refused (T318 B4): with no remote-tracking ref of it, it is the
// ref the change's base is read from, and without it the change is
// measured from HEAD and reads as empty.
func (w *mergeWalk) defaultGone(root, form, name, act string) string {
	if unnamed.MatchString(name) {
		if w.baseTracked(root) {
			return ""
		}
		return w.trackingUnknown(root, form, "the branch it "+act+" is not written out")
	}
	if !w.isDefault(root, name) || w.baseTracked(root) || !refExists(root, "refs/heads/"+name) {
		return ""
	}
	shown := typed.Shown(name)
	return "`" + clipForm(form) + "` " + act + " the default branch " + shown + ", and with no remote-tracking ref of it (origin/HEAD, origin/" + shown +
		") " + shown + " is the ref Jhon reads a change's base from: without it a change is measured from HEAD and reads as empty. Renaming or deleting it is the owner's to run."
}

// remote judges `git remote`: set-head, remove, rename, set-url and add of
// a judged remote, and update, whose fetch reads the configured mappings.
func (w *mergeWalk) remote(g shellparse.Git, form, root string) string {
	k := slices.IndexFunc(g.Rest, func(a string) bool { return !strings.HasPrefix(a, "-") })
	if k < 0 {
		return ""
	}
	sub, rest := g.Rest[k], g.Rest[k+1:]
	if unnamed.MatchString(sub) {
		return w.trackingUnknown(root, form, "its subcommand is not written out")
	}
	switch sub {
	case "set-head":
		a := parseGit(rest, "")
		if len(a.ops) == 0 || a.has("-a", "--auto") {
			return ""
		}
		r := a.ops[0]
		if !w.judgedRemote(root, r) {
			return ""
		}
		if unnamed.MatchString(r) {
			return w.trackingUnknown(root, form, "the remote it names is not written out")
		}
		ref := "refs/remotes/" + r + "/HEAD"
		if a.has("-d", "--delete") {
			return w.trackingDelete(root, form, ref)
		}
		if len(a.ops) < 2 {
			return ""
		}
		if unnamed.MatchString(a.ops[1]) {
			return w.trackingUnknown(root, form, "the branch it points "+typed.Shown(r)+"/HEAD at is not written out")
		}
		return w.trackingSymbolic(root, form, ref, "refs/remotes/"+r+"/"+a.ops[1])
	case "remove", "rm":
		if len(rest) > 0 && w.judgedRemote(root, rest[0]) {
			return w.remoteGone(form, rest[0], "removes")
		}
	case "rename":
		a := parseGit(rest, "")
		for _, r := range a.ops {
			if w.judgedRemote(root, r) {
				return w.remoteGone(form, r, "renames")
			}
		}
	case "set-url":
		a := parseGit(rest, "")
		if a.has("--push") || len(a.ops) < 2 || !w.judgedRemote(root, a.ops[0]) {
			return ""
		}
		r := a.ops[0]
		if a.has("--delete") {
			return w.trackingStop(root, form, "refs/remotes/"+r+"/"+w.defaultOf(root), "removes a URL of "+typed.Shown(r)+", which decides what "+fetchLine(r)+" writes")
		}
		return w.configKeyWhy(root, form, "remote."+r+".url", a.ops[1], false)
	case "add":
		a := parseGit(rest, "tm", "--mirror")
		if len(a.ops) < 2 || !w.judgedRemote(root, a.ops[0]) {
			return ""
		}
		r, url := a.ops[0], a.ops[1]
		ref := "refs/remotes/" + r + "/" + w.defaultOf(root)
		if m, ok := a.value("--mirror"); ok && m != "push" {
			return w.trackingStop(root, form, ref, "makes "+typed.Shown(r)+" a mirror, whose fetch writes every ref, its remote-tracking refs among them, from the remote's")
		}
		if m, ok := a.value("-m"); ok {
			if why := w.trackingSymbolic(root, form, "refs/remotes/"+r+"/HEAD", "refs/remotes/"+r+"/"+m); why != "" {
				return why
			}
		}
		return w.configKeyWhy(root, form, "remote."+r+".url", url, false)
	case "update":
		return w.configuredWhy(root, form, nil)
	}
	return ""
}

// remoteGone is the refusal of renaming or removing (act) a judged remote:
// its remote-tracking refs are what the change's base is read from, so the
// way out is not a fetch but the owner's own line, or another name added
// beside it.
func (w *mergeWalk) remoteGone(form, remote, act string) string {
	shown := typed.Shown(remote)
	return "`" + clipForm(form) + "` " + act + " " + shown + ", whose remote-tracking refs (" + shown + "/HEAD, the default branch's) are what Jhon reads a change's base from: " +
		"under another name, or gone, they are no longer read, and whatever is named " + shown + " next decides the base. Renaming or removing it is the owner's to run; " +
		"to reach the same repository by another name as well, add it: `git remote add <name> <url>`."
}

// branchRemoteDelete judges `git branch -r -d <remote>/<branch>…`.
func (w *mergeWalk) branchRemoteDelete(a gitArgs, form, root string) string {
	if !a.has("-r", "--remotes") || !a.has("-d", "-D", "--delete") {
		return ""
	}
	for _, op := range a.ops {
		if unnamed.MatchString(op) {
			return w.trackingUnknown(root, form, "the remote-tracking branch it deletes is not written out")
		}
		if ref := "refs/remotes/" + op; w.tracking(root, ref) {
			return w.trackingDelete(root, form, ref)
		}
	}
	return ""
}

// trackingMention matches text, code or a line the reader cannot read,
// that names a write of a judged ref, or of where a remote fetches from.
var trackingMention = regexp.MustCompile(`refs/remotes/\S*?/(?:HEAD|main|master)\b|\bset-head\b|\bremote\s+(?:rename|remove|rm|set-url)\b|\bremote\.[^\s.=]+\.(?:url|fetch|uploadpack|vcs)\b|(?i:insteadof)`)

// mentionsTracking is whether text names git and a write of a judged ref
// (trackingMention), or of a default branch's remote-tracking ref by name.
func (w *mergeWalk) mentionsTracking(root, text string) bool {
	if !gitWord.MatchString(text) {
		return false
	}
	if trackingMention.MatchString(text) {
		return true
	}
	return slices.ContainsFunc(w.trackingRefs(root), func(ref string) bool { return strings.Contains(text, ref) })
}

// codeWhy is why text, code, input or a line the walk cannot read, is
// refused: it names a move of the default branch (mentionsMove) or of a
// judged remote-tracking ref (mentionsTracking); why says what is not read.
func (w *mergeWalk) codeWhy(root, form, text, why string) string {
	switch {
	case w.mentionsMove(root, text):
		return w.unknown(root, form, w.defaultOf(root), why, "")
	case w.mentionsTracking(root, text):
		return w.trackingUnknown(root, form, why)
	}
	return ""
}

// fetchTracking judges what a `git fetch` or `git pull` (its options a)
// writes into the judged refs: `--upload-pack`, each refspec on the line
// and in `--refmap` (trackingSpec, mapping from the remote it names when
// it is one, read in the repository when it is a local one), and the
// mappings the configuration holds for the remotes it fetches (every one
// for `--all`, `--multiple`, no repository or one the guard cannot read).
func (w *mergeWalk) fetchTracking(a gitArgs, form, root string) string {
	if a.has("--upload-pack") {
		return w.trackingStop(root, form, "refs/remotes/origin/"+w.defaultOf(root), "runs another upload-pack, which decides what the fetch writes")
	}
	repo := ""
	if len(a.ops) > 0 {
		repo = a.ops[0]
	}
	if why := w.shallowWhy(a, form, root, repo); why != "" {
		return why
	}
	if a.has("--all", "--multiple") || repo == "" || unnamed.MatchString(repo) {
		return w.configuredWhy(root, form, nil)
	}
	from, dir := "", ""
	if d, local := w.localRepo(root, repo); local {
		dir = d
	} else if w.configValue(root, "remote."+repo+".url") != "" {
		from = repo
	}
	specs := append(slices.Clone(a.ops[1:]), a.opts["--refmap"]...)
	for k := 0; k < len(specs); k++ {
		if specs[k] == "tag" {
			k++
			continue
		}
		if unnamed.MatchString(specs[k]) {
			continue // the default branch's reading refuses it (fetch), in its words
		}
		if why := w.trackingSpec(root, form, specs[k], from, dir); why != "" {
			return why
		}
	}
	if from != "" {
		return w.configuredWhy(root, form, []string{from})
	}
	return ""
}

// shallowOptions make a fetch write the repository's shallow boundary.
var shallowOptions = []string{"--depth", "--shallow-since", "--shallow-exclude", "--update-shallow"}

// shallowWhy is why a fetch that makes the repository shallow(er) is
// refused (T318 B1): the boundary hides the commits behind it, so the merge
// base of HEAD and the default branch can vanish. A shallow fetch of a
// judged remote by its name (CI's `git fetch --depth=<n> origin`) stays
// free: the base's readers then refuse, naming `git fetch --unshallow
// <remote>`, instead of reading the change as empty. One from another
// remote, a path, a URL, every remote or one the guard cannot read is the
// owner's. --deepen and --unshallow only add history: free.
func (w *mergeWalk) shallowWhy(a gitArgs, form, root, repo string) string {
	if !a.has(shallowOptions...) || a.has("--unshallow") {
		return ""
	}
	if !a.has("--all", "--multiple") && (repo == "" || !unnamed.MatchString(repo) && w.judgedRemote(root, repo)) {
		if _, local := w.localRepo(root, repo); !local {
			return ""
		}
	}
	from := typed.Shown(repo)
	if repo == "" || a.has("--all", "--multiple") {
		from = "every remote"
	}
	return "`" + clipForm(form) + "` makes the repository shallow with history from " + from + ", whose boundary can hide the commit a change shares with the default branch, " +
		"so that its base cannot be named. A shallow fetch of origin (`git fetch --depth=<n> origin`), `--deepen` and `--unshallow` are free; this one is the owner's to run."
}

// sameRepo is whether dir is root's repository: the same folder, or one
// with the same git common dir (a linked worktree).
func sameRepo(root, dir string) bool {
	if dir == "" {
		return false
	}
	if project.Realish(dir) == project.Realish(root) {
		return true
	}
	a, ok1 := project.ReadGit(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	b, ok2 := project.ReadGit(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return ok1 && ok2 && project.Realish(a) == project.Realish(b)
}

// pushTracking judges a push of src to dst in repo, `.` or a local path:
// into this repository, a destination that is a judged ref (by its full
// name, or the short one git's DWIM resolves) moves it (trackingMove); a
// pattern that can reach one is refused. A push to a repository the guard
// cannot name (somewhere) is read as one to this repository.
func (w *mergeWalk) pushTracking(root, form, repo, src, dst string, somewhere bool) string {
	if unnamed.MatchString(dst) {
		return "" // defaultDest refuses it
	}
	if !somewhere && repo != "." {
		if dir, _ := w.localRepo(root, repo); !sameRepo(root, dir) {
			return ""
		}
	}
	if strings.Contains(dst, "*") {
		re, err := regexp.Compile("^" + strings.ReplaceAll(regexp.QuoteMeta(dst), `\*`, ".*") + "$")
		if err != nil || slices.ContainsFunc(w.trackingRefs(root), re.MatchString) {
			return w.trackingUnknown(root, form, "its destination is a pattern")
		}
		return ""
	}
	for _, ref := range w.trackingNamed(root, dst) {
		if why := w.trackingMove(root, form, ref, src, root); why != "" {
			return why
		}
	}
	return ""
}

// stdinTracking judges one `git update-ref --stdin` line's fields f that
// deletes a judged ref (delete, symref-delete) or makes it a symbolic one
// (symref-update, symref-create); update and create are refWrite's.
func (w *mergeWalk) stdinTracking(form, root string, f []string) string {
	if len(f) < 2 {
		return ""
	}
	ref := f[1]
	switch f[0] {
	case "delete", "symref-delete":
		if unnamed.MatchString(ref) {
			return w.trackingUnknown(root, form, "the ref it deletes is not written out")
		}
		if w.tracking(root, ref) {
			return w.trackingDelete(root, form, ref)
		}
	case "symref-update", "symref-create":
		if unnamed.MatchString(ref) {
			return w.trackingUnknown(root, form, "the ref it writes is not written out")
		}
		if w.tracking(root, ref) && len(f) >= 3 {
			return w.trackingSymbolic(root, form, ref, f[2])
		}
	}
	return ""
}
